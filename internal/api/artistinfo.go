package api

import (
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/artistinfo"
)

// artistInfoRoutes registers the routes of this file.
func (s *Server) artistInfoRoutes(mux *http.ServeMux) {
	available := s.info != nil
	mux.HandleFunc("POST /api/artistinfo/run", s.admin(optional(available, s.runArtistInfo)))
}

// runArtistInfo starts the biography and photo job now.
func (s *Server) runArtistInfo(w http.ResponseWriter, r *http.Request) {
	switch err := s.info.Start(s.baseCtx); {
	case errors.Is(err, artistinfo.ErrRunning), errors.Is(err, artistinfo.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}
