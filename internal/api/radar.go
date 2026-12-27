package api

import (
	"net/http"

	"github.com/jeansy91/fjolka/internal/acquisition"
)

// radarRoutes registers the routes of this file.
func (s *Server) radarRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/releases", s.authed(s.acqRoute(s.releaseList)))
	mux.HandleFunc("GET /api/discover/radar", s.authed(s.acqRoute(s.radar)))
	mux.HandleFunc("GET /api/discover/weekly", s.authed(s.acqRoute(s.weekly)))
	mux.HandleFunc("GET /api/arrivals", s.authed(s.acqRoute(s.arrivals)))
	mux.HandleFunc("GET /api/settings/releases", s.admin(s.acqRoute(s.releaseSettings)))
	mux.HandleFunc("PUT /api/settings/releases", s.admin(s.acqRoute(s.setReleaseSettings)))
	mux.HandleFunc("GET /api/albums/{id}/upgrade", s.admin(s.acqRoute(s.albumUpgrade)))
	mux.HandleFunc("POST /api/albums/{id}/upgrade", s.admin(s.acqRoute(s.requestUpgrade)))
}

// releaseList shows upcoming and recent releases of the monitored artists.
//
//	GET /api/releases → {"upcoming": [...], "recent": [...]}
//	GET /api/releases?kind=upcoming|recent&limit=&cursor= → {"items": [...], "next": "<cursor>", "total": 0}
func (s *Server) releaseList(w http.ResponseWriter, r *http.Request) {
	if kind := r.URL.Query().Get("kind"); kind != "" {
		page, err := s.acq.ReleasesPage(r.Context(), kind, queryInt(r, "limit"), r.URL.Query().Get("cursor"))
		if err != nil {
			s.acqFail(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, page)
		return
	}
	l, err := s.acq.Releases(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, l)
}

// radar is the person's release radar.
//
//	GET /api/discover/radar → {"items": [...]}
func (s *Server) radar(w http.ResponseWriter, r *http.Request) {
	items, err := s.acq.Radar(r.Context(), currentUser(r).ID)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "online": s.acq.Online()})
}

// weekly is the person's list of albums outside the library for this week.
// When it isn't made yet, "pending" is true and the job makes it.
//
//	GET /api/discover/weekly → {"items": [...], "week", "pending"}
func (s *Server) weekly(w http.ResponseWriter, r *http.Request) {
	l, err := s.acq.Weekly(r.Context(), currentUser(r).ID)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, l)
}

// arrivals lists the person's wishes that reached the library lately.
//
//	GET /api/arrivals?limit=&cursor= → {"items": [...], "next": "<cursor>", "total": 0}
func (s *Server) arrivals(w http.ResponseWriter, r *http.Request) {
	page, err := s.acq.ArrivalsPage(r.Context(), currentUser(r).ID, queryInt(r, "limit"), r.URL.Query().Get("cursor"))
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// releaseSettings are the settings for the release check and upgrades (admin).
//
//	GET /api/settings/releases → {"checkHours", "autoEps", "upgradeLibrary", "parallelSearches", "skipCoveredEps"}
func (s *Server) releaseSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.acq.ReleaseSettings(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, cfg)
}

// setReleaseSettings changes them; fields that are missing stay as they are.
//
//	PUT /api/settings/releases {"checkHours", "autoEps", "upgradeLibrary", "parallelSearches", "skipCoveredEps"}
func (s *Server) setReleaseSettings(w http.ResponseWriter, r *http.Request) {
	var in acquisition.ReleaseInput
	if !decode(w, r, &in) {
		return
	}
	cfg, err := s.acq.SetReleaseSettings(r.Context(), in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, cfg)
}

// albumUpgrade tells an admin whether an album could be upgraded.
//
//	GET /api/albums/{id}/upgrade → {"format", "formatLabel", "cutoff", "possible", "searching"}
func (s *Server) albumUpgrade(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	st, err := s.acq.AlbumUpgrade(r.Context(), id)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, st)
}

// requestUpgrade searches a better copy of an album of the library (admin).
//
//	POST /api/albums/{id}/upgrade
func (s *Server) requestUpgrade(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.RequestUpgrade(r.Context(), actor(r), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
