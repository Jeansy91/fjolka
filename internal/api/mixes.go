package api

import (
	"net/http"
	"strconv"
)

// mixRoutes registers the routes of this file.
func (s *Server) mixRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mixes", s.authed(s.listMixes))
	mux.HandleFunc("POST /api/mixes/refresh", s.authed(s.refreshMixes))
	mux.HandleFunc("GET /api/mixes/{id}", s.authed(s.mix))
	mux.HandleFunc("GET /api/discover/fresh", s.authed(s.freshAlbums))
	mux.HandleFunc("GET /api/discover/rediscover", s.authed(s.rediscoverAlbums))
}

// listMixes returns the mixes of the signed-in person, regenerating them
// first when they are from another day or another discovery range.
//
//	GET /api/mixes → {"items": [...]}
func (s *Server) listMixes(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	u := currentUser(r)
	mixes, err := s.disc.Mixes(r.Context(), u.ID, u.DiscoveryRange)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": mixes})
}

// refreshMixes regenerates the mixes now.
func (s *Server) refreshMixes(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	u := currentUser(r)
	mixes, err := s.disc.RefreshMixes(r.Context(), u.ID, u.DiscoveryRange)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": mixes})
}

// mix returns one mix with its tracks and reasons. Mixes of other people
// are not found.
func (s *Server) mix(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	m, err := s.disc.Mix(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, m)
}

// freshAlbums returns albums by artists the person never played that fit
// their taste, each with the reason.
//
//	GET /api/discover/fresh?limit=7
func (s *Server) freshAlbums(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	limit := 7
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = min(n, 20)
	}
	items, err := s.disc.Fresh(r.Context(), currentUser(r).ID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// rediscoverAlbums returns albums the person used to like but has not played
// for a long time.
//
//	GET /api/discover/rediscover?limit=5
func (s *Server) rediscoverAlbums(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	limit := 5
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = min(n, 20)
	}
	items, err := s.disc.Rediscover(r.Context(), currentUser(r).ID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}
