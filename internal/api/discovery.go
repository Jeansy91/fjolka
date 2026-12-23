package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jeansy91/fjolka/internal/similarity"
)

// discoveryRoutes registers the routes of this file.
func (s *Server) discoveryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/discovery/status", s.authed(s.discoveryStatus))
	mux.HandleFunc("POST /api/discovery/sync", s.admin(s.syncDiscovery))
	mux.HandleFunc("GET /api/settings/discovery", s.admin(s.discoverySettings))
	mux.HandleFunc("PUT /api/settings/discovery", s.admin(s.setDiscoverySettings))
}

// discoveryStatus reports the similarity job and the size of the graph.
func (s *Server) discoveryStatus(w http.ResponseWriter, r *http.Request) {
	if s.sim == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	st, err := s.sim.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

// syncDiscovery starts the similarity job now.
func (s *Server) syncDiscovery(w http.ResponseWriter, r *http.Request) {
	if s.sim == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch err := s.sim.Start(s.baseCtx); {
	case errors.Is(err, similarity.ErrRunning):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

type discoverySettings struct {
	// Lastfm is true when a Last.fm API key is configured. The key itself
	// is never sent to the browser.
	Lastfm bool `json:"lastfm"`
	// Online is false when online lookups are switched off.
	Online bool `json:"online"`
}

func (s *Server) currentDiscoverySettings(w http.ResponseWriter, r *http.Request) {
	lf, err := s.sim.LastfmConfigured(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, discoverySettings{Lastfm: lf, Online: s.sim.Online()})
}

func (s *Server) discoverySettings(w http.ResponseWriter, r *http.Request) {
	if s.sim == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.currentDiscoverySettings(w, r)
}

// setDiscoverySettings stores or removes the Last.fm API key. The body is
// {"lastfmKey": "<key>"}; an empty string removes the stored key, and a
// missing field changes nothing.
func (s *Server) setDiscoverySettings(w http.ResponseWriter, r *http.Request) {
	if s.sim == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		LastfmKey *string `json:"lastfmKey"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	if body.LastfmKey != nil {
		key := strings.TrimSpace(*body.LastfmKey)
		if len(key) > 128 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
			writeError(w, http.StatusBadRequest, "invalid API key")
			return
		}
		if err := s.sim.SetLastfmKey(r.Context(), key); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.currentDiscoverySettings(w, r)
}
