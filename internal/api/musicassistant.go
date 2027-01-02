package api

import (
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/musicassistant"
)

// Music Assistant's players are used like Chromecasts (see internal/cast);
// these routes are where an admin connects it.

// musicAssistantRoutes registers the routes of this file.
func (s *Server) musicAssistantRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/music-assistant", s.admin(s.musicAssistantRoute(s.musicAssistant)))
	mux.HandleFunc("PUT /api/music-assistant", s.admin(s.musicAssistantRoute(s.musicAssistantConnect)))
	mux.HandleFunc("DELETE /api/music-assistant", s.admin(s.musicAssistantRoute(s.musicAssistantDisconnect)))
}

func (s *Server) musicAssistantRoute(next http.HandlerFunc) http.HandlerFunc {
	return optional(s.ma != nil, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	})
}

func (s *Server) musicAssistant(w http.ResponseWriter, r *http.Request) {
	st, err := s.ma.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	suggested, ok := s.castBase(r)
	if !ok {
		suggested = ""
	}
	writeJSON(w, r, struct {
		musicassistant.Status
		Suggested string `json:"suggestedFjolkaUrl"`
	}{st, suggested})
}

func (s *Server) musicAssistantConnect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL       string `json:"url"`
		Token     string `json:"token"`
		FjolkaURL string `json:"fjolkaUrl"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	in := musicassistant.Input{URL: body.URL, Token: body.Token, FjolkaURL: body.FjolkaURL}
	err := s.ma.Connect(r.Context(), currentUser(r).ID, in, s.cast.EndHub)
	var p *musicassistant.Error
	if errors.As(err, &p) {
		var extra map[string]any
		if p.Detail != "" {
			extra = map[string]any{"detail": p.Detail}
		}
		writeCodeExtra(w, http.StatusBadRequest, p.Code, p.Message, extra)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.musicAssistant(w, r)
}

func (s *Server) musicAssistantDisconnect(w http.ResponseWriter, r *http.Request) {
	if err := s.ma.Disconnect(r.Context(), s.cast.EndHub); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
