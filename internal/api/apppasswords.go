package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/jeansy91/fjolka/internal/auth"
)

// App passwords belong to one person; nobody (not even an admin) can list or
// revoke those of others, and a secret is only ever shown once, on creation.

// appPasswordRoutes registers the routes of this file.
func (s *Server) appPasswordRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me/app-passwords", s.authed(s.listAppPasswords))
	mux.HandleFunc("POST /api/me/app-passwords", s.authed(s.createAppPassword))
	mux.HandleFunc("DELETE /api/me/app-passwords/{id}", s.authed(s.deleteAppPassword))
}

func (s *Server) listAppPasswords(w http.ResponseWriter, r *http.Request) {
	if s.apps == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	items, err := s.apps.List(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "max": auth.MaxAppPasswords})
}

func (s *Server) createAppPassword(w http.ResponseWriter, r *http.Request) {
	if s.apps == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	p, secret, err := s.apps.Create(r.Context(), currentUser(r).ID, body.Name)
	switch {
	case errors.Is(err, auth.ErrInvalidAppName):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, auth.ErrTooManyAppPasswords):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.log.Info("created app password", "username", currentUser(r).Username, "name", p.Name)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{
		"id": p.ID, "name": p.Name, "createdAt": p.CreatedAt, "lastUsedAt": p.LastUsedAt,
		// Shown once: only a hash and an encrypted copy are kept.
		"secret": secret,
	})
}

func (s *Server) deleteAppPassword(w http.ResponseWriter, r *http.Request) {
	if s.apps == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.apps.Revoke(r.Context(), currentUser(r).ID, id); err != nil {
		s.authError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
