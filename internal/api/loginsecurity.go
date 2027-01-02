package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// Two-factor sign-in and passkeys belong to one person. An admin can only
// remove those of somebody else, never read or add any.
//
// The signed-in endpoints answer a wrong password or code with 403, not 401,
// which the web app takes for a lost session.

// loginSecurityRoutes registers the routes of this file.
func (s *Server) loginSecurityRoutes(mux *http.ServeMux) {
	available := s.security != nil
	mux.HandleFunc("POST /api/auth/passkey/begin", optional(available, s.beginPasskeyLogin))
	mux.HandleFunc("POST /api/auth/passkey/finish", optional(available, s.finishPasskeyLogin))
	mux.HandleFunc("GET /api/me/login-security", s.authed(optional(available, s.loginSecurity)))
	mux.HandleFunc("POST /api/me/two-factor/setup", s.authed(optional(available, s.setupTwoFactor)))
	mux.HandleFunc("POST /api/me/two-factor/enable", s.authed(optional(available, s.enableTwoFactor)))
	mux.HandleFunc("POST /api/me/two-factor/disable", s.authed(optional(available, s.disableTwoFactor)))
	mux.HandleFunc("POST /api/me/two-factor/recovery-codes", s.authed(optional(available, s.newRecoveryCodes)))
	mux.HandleFunc("POST /api/me/passkeys/begin", s.authed(optional(available, s.beginPasskey)))
	mux.HandleFunc("POST /api/me/passkeys/finish", s.authed(optional(available, s.finishPasskey)))
	mux.HandleFunc("PATCH /api/me/passkeys/{id}", s.authed(optional(available, s.renamePasskey)))
	mux.HandleFunc("DELETE /api/me/passkeys/{id}", s.authed(optional(available, s.deletePasskey)))
	mux.HandleFunc("POST /api/users/{id}/reset-login-security", s.admin(s.resetLoginSecurity))
}

// securityError maps the errors of the signed-in endpoints.
func (s *Server) securityError(w http.ResponseWriter, r *http.Request, err error) {
	for _, m := range []struct {
		err    error
		status int
		code   string
	}{
		{auth.ErrInvalidCredentials, http.StatusForbidden, "wrong_password"},
		{auth.ErrTwoFactorRequired, http.StatusForbidden, "two_factor_required"},
		{auth.ErrTwoFactorInvalid, http.StatusForbidden, "two_factor_invalid"},
		{auth.ErrTwoFactorEnabled, http.StatusConflict, "two_factor_enabled"},
		{auth.ErrTwoFactorNotEnabled, http.StatusConflict, "two_factor_disabled"},
		{auth.ErrTwoFactorNoSetup, http.StatusConflict, "two_factor_not_set_up"},
		{auth.ErrPasskeysUnavailable, http.StatusBadRequest, "passkeys_unavailable"},
		{auth.ErrPasskeyInvalid, http.StatusForbidden, "passkey_invalid"},
		{auth.ErrPasskeyExists, http.StatusConflict, "passkey_exists"},
		{auth.ErrTooManyPasskeys, http.StatusConflict, "too_many_passkeys"},
		{auth.ErrInvalidPasskeyName, http.StatusBadRequest, "invalid_name"},
	} {
		if errors.Is(err, m.err) {
			message := m.err.Error()
			if errors.Is(err, auth.ErrInvalidCredentials) {
				message = "wrong password" // there is no user name to be wrong
			}
			writeCode(w, m.status, m.code, message)
			return
		}
	}
	if errors.Is(err, auth.ErrPasskeyNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.authError(w, r, err)
}

// relyingParty reads the address the browser is on, or answers 400.
func (s *Server) relyingParty(w http.ResponseWriter, r *http.Request) (auth.RelyingParty, bool) {
	rp, err := auth.ParseRelyingParty(r.Header.Get("Origin"), r.Host)
	if err != nil {
		s.securityError(w, r, err)
		return rp, false
	}
	return rp, true
}

// sessionToken is the token of a request that passed authed.
func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func writeNoStore(w http.ResponseWriter, r *http.Request, v any) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, v)
}

func (s *Server) beginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	rp, ok := s.relyingParty(w, r)
	if !ok {
		return
	}
	id, options, err := s.security.BeginPasskeyLogin(s.clientIP(r), rp)
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	writeNoStore(w, r, map[string]any{"ceremony": id, "options": options})
}

func (s *Server) finishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ceremony   string          `json:"ceremony"`
		Credential json.RawMessage `json:"credential"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	rp, ok := s.relyingParty(w, r)
	if !ok {
		return
	}
	token, u, err := s.security.FinishPasskeyLogin(r.Context(), body.Ceremony, body.Credential, s.clientIP(r), r.UserAgent(), rp)
	if err != nil {
		if errors.Is(err, auth.ErrPasskeyInvalid) || errors.Is(err, auth.ErrTooManyAttempts) {
			s.log.Warn("failed passkey login", "ip", logsafe.Clean(s.clientIP(r)))
		}
		if errors.Is(err, auth.ErrPasskeyInvalid) {
			writeCode(w, http.StatusUnauthorized, "passkey_invalid", err.Error())
			return
		}
		s.securityError(w, r, err)
		return
	}
	s.setCookie(w, r, token)
	writeNoStore(w, r, u)
}

func (s *Server) loginSecurity(w http.ResponseWriter, r *http.Request) {
	id := currentUser(r).ID
	twoFactor, err := s.security.TwoFactor(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	passkeys, err := s.security.Passkeys(r.Context(), id, r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeNoStore(w, r, map[string]any{"twoFactor": twoFactor, "passkeys": passkeys, "maxPasskeys": auth.MaxPasskeys})
}

// proof is what a person sends to show it is really them.
type proof struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (s *Server) setupTwoFactor(w http.ResponseWriter, r *http.Request) {
	var body proof
	if !readJSON(w, r, &body) {
		return
	}
	setup, err := s.security.SetupTwoFactor(r.Context(), currentUser(r), body.Password, s.clientIP(r))
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	writeNoStore(w, r, setup)
}

func (s *Server) enableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var body proof
	if !readJSON(w, r, &body) {
		return
	}
	codes, err := s.security.EnableTwoFactor(r.Context(), currentUser(r).ID, body.Code, s.clientIP(r))
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	s.log.Info("switched two-factor sign-in on", "username", currentUser(r).Username)
	writeNoStore(w, r, map[string]any{"recoveryCodes": codes})
}

func (s *Server) disableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var body proof
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.security.DisableTwoFactor(r.Context(), currentUser(r).ID, body.Password, body.Code, s.clientIP(r)); err != nil {
		s.securityError(w, r, err)
		return
	}
	s.log.Info("switched two-factor sign-in off", "username", currentUser(r).Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) newRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var body proof
	if !readJSON(w, r, &body) {
		return
	}
	codes, err := s.security.RegenerateRecoveryCodes(r.Context(), currentUser(r).ID, body.Password, body.Code, s.clientIP(r))
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	s.log.Info("made new recovery codes", "username", currentUser(r).Username)
	writeNoStore(w, r, map[string]any{"recoveryCodes": codes})
}

func (s *Server) beginPasskey(w http.ResponseWriter, r *http.Request) {
	var body proof
	if !readJSON(w, r, &body) {
		return
	}
	rp, ok := s.relyingParty(w, r)
	if !ok {
		return
	}
	id, options, err := s.security.BeginPasskeyRegistration(r.Context(), currentUser(r).ID, sessionToken(r), body.Password, body.Code, s.clientIP(r), rp)
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	writeNoStore(w, r, map[string]any{"ceremony": id, "options": options})
}

func (s *Server) finishPasskey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ceremony   string          `json:"ceremony"`
		Name       string          `json:"name"`
		Credential json.RawMessage `json:"credential"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	rp, ok := s.relyingParty(w, r)
	if !ok {
		return
	}
	p, err := s.security.FinishPasskeyRegistration(r.Context(), currentUser(r).ID, sessionToken(r), body.Ceremony, body.Name, body.Credential, rp)
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	s.log.Info("added passkey", "username", currentUser(r).Username, "name", logsafe.Clean(p.Name), "host", logsafe.Clean(p.RPID))
	writeNoStore(w, r, p)
}

func (s *Server) renamePasskey(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	p, err := s.security.RenamePasskey(r.Context(), currentUser(r).ID, id, body.Name, r.Host)
	if err != nil {
		s.securityError(w, r, err)
		return
	}
	writeNoStore(w, r, p)
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.security.DeletePasskey(r.Context(), currentUser(r).ID, id); err != nil {
		s.securityError(w, r, err)
		return
	}
	s.log.Info("removed passkey", "username", currentUser(r).Username, "id", id)
	w.WriteHeader(http.StatusNoContent)
}

// resetLoginSecurity is for somebody who lost their second factor. Admins
// can't use it on themselves: a stolen admin session must not switch off its
// own account's second factor.
func (s *Server) resetLoginSecurity(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if id == currentUser(r).ID {
		writeCode(w, http.StatusConflict, "own_account", "use the settings to change your own login security")
		return
	}
	u, err := s.auth.ResetLoginSecurity(r.Context(), id)
	if err != nil {
		s.authError(w, r, err)
		return
	}
	if s.cast != nil {
		s.cast.EndUser(id)
	}
	s.log.Info("reset login security", "username", u.Username, "by", currentUser(r).Username)
	w.WriteHeader(http.StatusNoContent)
}
