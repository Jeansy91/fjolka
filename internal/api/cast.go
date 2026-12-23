package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// Chromecast and other receivers fetch audio and covers themselves, without
// the session cookie. The web app asks for a Cast token (POST
// /api/cast/session) and puts it into the path of two read-only routes:
//
//	GET /api/cast/{token}/tracks/{id}/stream
//	GET /api/cast/{token}/albums/{id}/cover
//
// The token is only accepted there, never as a cookie or on other routes.
// It is in the path (not the query) so that proxies and the receiver treat it
// like any other part of the address; logs replace it (see logPath).

const castPrefix = "/api/cast/"

// castAppKey is the setting with the ID of the server owner's own Cast
// receiver; empty means Google's Default Media Receiver.
const castAppKey = "cast_app_id"

var castAppID = regexp.MustCompile(`^[0-9A-F]{8}$`)

type castConfig struct {
	AppID string `json:"appId"`
}

// castRoutes registers the routes of this file.
func (s *Server) castRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cast/session", s.authed(s.castSession))
	mux.HandleFunc("GET /api/cast/config", s.authed(s.castConfig))
	mux.HandleFunc("PUT /api/settings/cast", s.admin(s.setCastSettings))
}

// castConfig tells the web app which receiver to start (GET /api/cast/config).
func (s *Server) castConfig(w http.ResponseWriter, r *http.Request) {
	var c castConfig
	if s.settings != nil {
		var err error
		if c.AppID, err = s.settings.Get(r.Context(), castAppKey, ""); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, r, c)
}

// setCastSettings stores the receiver ID (PUT /api/settings/cast,
// {"appId": "..."}); an empty one goes back to the default receiver.
func (s *Server) setCastSettings(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		AppID *string `json:"appId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.AppID == nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id := strings.ToUpper(strings.TrimSpace(*body.AppID))
	if id != "" && !castAppID.MatchString(id) {
		writeError(w, http.StatusBadRequest, "appId must be empty or 8 hex characters")
		return
	}
	if err := s.settings.Set(r.Context(), castAppKey, id); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, castConfig{AppID: id})
}

// castSession hands out a token for the signed-in person.
func (s *Server) castSession(w http.ResponseWriter, r *http.Request) {
	if s.keys == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	expires := time.Now().Add(auth.CastTokenTTL)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{
		"token":     s.keys.NewCastToken(currentUser(r).ID, expires),
		"expiresAt": expires.UTC().Format(time.RFC3339),
	})
}

// castAuthed accepts requests with a valid Cast token in the path and sends
// the headers a receiver on another origin needs.
func (s *Server) castAuthed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
		h.Set("Referrer-Policy", "no-referrer")
		if s.keys == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		id, err := s.keys.ParseCastToken(r.PathValue("token"), time.Now())
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		u, err := s.auth.UserByID(r.Context(), id)
		if errors.Is(err, auth.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}
}

// castPreflight answers CORS preflight requests of receivers.
func castPreflight(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Range, If-Range, If-None-Match, If-Modified-Since")
	h.Set("Access-Control-Max-Age", "86400")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCast(root *http.ServeMux) {
	root.HandleFunc("GET /api/cast/{token}/tracks/{id}/stream", s.castAuthed(s.stream))
	root.HandleFunc("GET /api/cast/{token}/albums/{id}/cover", s.castAuthed(s.cover))
	root.HandleFunc("OPTIONS /api/cast/{token}/tracks/{id}/stream", castPreflight)
	root.HandleFunc("OPTIONS /api/cast/{token}/albums/{id}/cover", castPreflight)
}

// logPath is the request path for logs: control characters are removed and the
// Cast token is left out.
func logPath(r *http.Request) string {
	p := r.URL.Path
	if rest, ok := strings.CutPrefix(p, castPrefix); ok {
		// These are ordinary routes; everything else is a token.
		switch first, after, _ := strings.Cut(rest, "/"); first {
		case "session", "config", "devices", "player":
		default:
			p = castPrefix + "-/" + after
		}
	}
	return logsafe.Clean(p)
}
