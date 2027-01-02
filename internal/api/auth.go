package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

const sessionCookie = "fjolka_session"

type userKey struct{}

// authRoutes registers the routes of this file.
func (s *Server) authRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/status", s.authStatus)
	mux.HandleFunc("POST /api/auth/setup", s.setup)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.authed(s.me))
	mux.HandleFunc("PATCH /api/me", s.authed(s.updateMe))
	mux.HandleFunc("POST /api/me/password", s.authed(s.changePassword))
	mux.HandleFunc("GET /api/users", s.admin(s.listUsers))
	mux.HandleFunc("POST /api/users", s.admin(s.createUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.admin(s.updateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.admin(s.deleteUser))
}

// currentUser returns the user set by authed.
func currentUser(r *http.Request) auth.User {
	u, _ := r.Context().Value(userKey{}).(auth.User)
	return u
}

// authed rejects requests without a valid session.
func (s *Server) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, auth.ErrNoSession.Error())
			return
		}
		u, refreshed, err := s.auth.Authenticate(r.Context(), c.Value)
		if errors.Is(err, auth.ErrNoSession) {
			s.clearCookie(w, r)
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if refreshed {
			s.setCookie(w, r, c.Value)
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}
}

// admin rejects requests from users without the admin role.
func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).IsAdmin() {
			writeError(w, http.StatusForbidden, "admin only")
			return
		}
		next(w, r)
	})
}

// isHTTPS reports whether the client connected over TLS, directly or via a
// trusted reverse proxy that says so.
func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.trustedProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// ProxyTrust says which peers may set X-Forwarded-For and X-Forwarded-Proto.
// The zero value trusts loopback and private addresses.
type ProxyTrust struct {
	// None trusts nobody; Nets is then ignored.
	None bool
	// Nets are the trusted addresses; empty means loopback and private ranges.
	Nets []netip.Prefix
}

// ParseProxyTrust reads FJOLKA_TRUSTED_PROXIES: a comma-separated list of IPs
// and CIDRs, "none", or empty for the default.
func ParseProxyTrust(v string) (ProxyTrust, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return ProxyTrust{}, nil
	}
	if strings.EqualFold(v, "none") {
		return ProxyTrust{None: true}, nil
	}
	var t ProxyTrust
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			t.Nets = append(t.Nets, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(part)
		if err != nil {
			return ProxyTrust{}, fmt.Errorf("%q is not an IP address or CIDR", part)
		}
		ip = ip.Unmap()
		t.Nets = append(t.Nets, netip.PrefixFrom(ip, ip.BitLen()))
	}
	return t, nil
}

func (t ProxyTrust) trusts(ip netip.Addr) bool {
	ip = ip.Unmap()
	switch {
	case t.None:
		return false
	case len(t.Nets) == 0:
		return ip.IsLoopback() || ip.IsPrivate()
	}
	for _, p := range t.Nets {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// trustedProxy reports whether the request comes from a trusted proxy.
func (s *Server) trustedProxy(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && s.proxies.trusts(ip)
}

// clientIP is used to rate-limit logins. X-Forwarded-For is only trusted
// when the request comes from a trusted proxy. IPv6 addresses are grouped by
// their /64 network, because one subscriber usually holds a whole /64 and
// could otherwise pick a fresh address for every guess.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if s.trustedProxy(r) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
				return limiterAddr(ip)
			}
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return limiterAddr(ip)
	}
	return host
}

// limiterAddr is the limiter key of an address: IPv4 as is, IPv6 as its /64.
func limiterAddr(ip netip.Addr) string {
	ip = ip.Unmap()
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.String()
}

// secure decides the Secure flag of the session cookie: set whenever the
// client uses HTTPS (or always, with FJOLKA_SECURE_COOKIES=true). Plain HTTP
// must keep working by default, because many self-hosted setups (a Pi on the
// home network) don't use TLS.
func (s *Server) secure(r *http.Request) bool {
	return s.secureCookies || s.isHTTPS(r)
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure depends on the connection, see above
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(auth.SessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure depends on the connection, see setCookie
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure(r), SameSite: http.SameSiteLaxMode,
	})
}

// authError maps account errors to HTTP responses.
func (s *Server) authError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, auth.ErrSetupToken):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, auth.ErrTooManyAttempts):
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, auth.ErrUsernameTaken), errors.Is(err, auth.ErrSetupDone), errors.Is(err, auth.ErrLastAdmin):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, auth.ErrInvalidUsername), errors.Is(err, auth.ErrWeakPassword), errors.Is(err, auth.ErrInvalidRange), errors.Is(err, auth.ErrInvalidBlend):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, auth.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		s.fail(w, r, err)
	}
}

type authStatus struct {
	SetupRequired bool       `json:"setupRequired"`
	User          *auth.User `json:"user"`
	// Transcode tells the client whether ?format= works on streams.
	Transcode bool `json:"transcode"`
	// Passkeys says that the login page can offer a passkey at this address.
	Passkeys bool `json:"passkeys"`
	// ServerID stays the same when the server gets a new address.
	ServerID string `json:"serverId,omitempty"`
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	setup, err := s.auth.SetupRequired(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st := authStatus{SetupRequired: setup, Transcode: s.tc.Available()}
	if s.security != nil {
		if st.Passkeys, err = s.auth.HasPasskeys(r.Context(), r.Host); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		if u, _, err := s.auth.Authenticate(r.Context(), c.Value); err == nil {
			st.User = &u
			// Only for signed-in people, so the server can't be fingerprinted.
			st.ServerID = s.serverIDFor(r.Context())
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, st)
}

type credentials struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
	// SetupToken is only used by first-run setup.
	SetupToken string `json:"setupToken"`
	// Code is the second factor, only used by login.
	Code string `json:"code"`
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	required, err := s.auth.SetupRequired(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !required {
		s.authError(w, r, auth.ErrSetupDone)
		return
	}
	ip := s.clientIP(r)
	if err := s.setupToken.Check(ip, c.SetupToken); err != nil {
		s.log.Warn("failed setup attempt: wrong setup token", "ip", ip)
		s.authError(w, r, err)
		return
	}
	if _, err := s.auth.Setup(r.Context(), c.Username, c.DisplayName, c.Password); err != nil {
		s.authError(w, r, err)
		return
	}
	s.setupToken.Invalidate()
	s.log.Info("created first admin account", "username", logsafe.Clean(auth.TruncateForLog(c.Username)))
	s.login(w, r.WithContext(context.WithValue(r.Context(), credentialsKey{}, c)))
}

type credentialsKey struct{}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	c, ok := r.Context().Value(credentialsKey{}).(credentials)
	if !ok && !readJSON(w, r, &c) {
		return
	}
	token, u, err := s.auth.LoginWithCode(r.Context(), c.Username, c.Password, c.Code, s.clientIP(r), r.UserAgent())
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrTooManyAttempts) || errors.Is(err, auth.ErrTwoFactorInvalid) {
			s.log.Warn("failed login", "username", logsafe.Clean(auth.TruncateForLog(c.Username)), "ip", logsafe.Clean(s.clientIP(r)))
		}
		switch {
		case errors.Is(err, auth.ErrTwoFactorRequired):
			writeCode(w, http.StatusUnauthorized, "two_factor_required", err.Error())
		case errors.Is(err, auth.ErrTwoFactorInvalid):
			writeCode(w, http.StatusUnauthorized, "two_factor_invalid", err.Error())
		default:
			s.authError(w, r, err)
		}
		return
	}
	s.setCookie(w, r, token)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.auth.Logout(r.Context(), c.Value); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.clearCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, currentUser(r))
}

func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DisplayName    *string `json:"displayName"`
		DiscoveryRange *int    `json:"discoveryRange"`
		DiscoveryFetch *bool   `json:"discoveryFetch"`
		PlaylistBlend  *int    `json:"playlistBlend"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	u, err := s.auth.UpdateUser(r.Context(), currentUser(r).ID, auth.UserUpdate{DisplayName: body.DisplayName, DiscoveryRange: body.DiscoveryRange, DiscoveryFetch: body.DiscoveryFetch, PlaylistBlend: body.PlaylistBlend})
	if err != nil {
		s.authError(w, r, err)
		return
	}
	writeJSON(w, r, u)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	c, _ := r.Cookie(sessionCookie)
	token := ""
	if c != nil {
		token = c.Value
	}
	if err := s.auth.ChangePassword(r.Context(), currentUser(r).ID, body.Current, body.New, token, s.clientIP(r)); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			// Wrong current password: 403, so the app doesn't treat it as a lost session.
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		s.authError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.auth.Users(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	protections, err := s.auth.LoginProtections(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		auth.User
		auth.LoginProtection
	}
	items := make([]item, len(users))
	for i, u := range users {
		items[i] = item{u, protections[u.ID]}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		credentials
		Role auth.Role `json:"role"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Role == "" {
		body.Role = auth.RoleUser
	}
	if body.Role != auth.RoleUser && body.Role != auth.RoleAdmin {
		writeError(w, http.StatusBadRequest, "role must be admin or user")
		return
	}
	u, err := s.auth.CreateUser(r.Context(), body.Username, body.DisplayName, body.Password, body.Role)
	if err != nil {
		s.authError(w, r, err)
		return
	}
	s.log.Info("created account", "username", u.Username, "role", u.Role, "by", currentUser(r).Username)
	writeJSON(w, r, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var upd auth.UserUpdate
	if !readJSON(w, r, &upd) {
		return
	}
	if upd.Role != nil && *upd.Role != auth.RoleUser && *upd.Role != auth.RoleAdmin {
		writeError(w, http.StatusBadRequest, "role must be admin or user")
		return
	}
	// /api/me/password asks for the current password; this way around it must
	// not work for a stolen admin session.
	if upd.Password != nil && id == currentUser(r).ID {
		writeCode(w, http.StatusConflict, "own_account", "change your own password in the settings")
		return
	}
	u, err := s.auth.UpdateUser(r.Context(), id, upd)
	if err != nil {
		s.authError(w, r, err)
		return
	}
	writeJSON(w, r, u)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.auth.DeleteUser(r.Context(), id); err != nil {
		s.authError(w, r, err)
		return
	}
	if s.cast != nil {
		s.cast.EndUser(id)
	}
	w.WriteHeader(http.StatusNoContent)
}
