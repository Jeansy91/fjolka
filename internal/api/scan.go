package api

import (
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/scanner"
)

// scanRoutes registers the routes of this file.
func (s *Server) scanRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/scan", s.authed(s.scanStatus))
	mux.HandleFunc("POST /api/scan", s.admin(s.startScan))
}

func (s *Server) scanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, s.scanner.Status())
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	full := r.URL.Query().Get("full") == "true" || r.URL.Query().Get("full") == "1"
	if err := s.scanner.Start(s.baseCtx, full); err != nil {
		if errors.Is(err, scanner.ErrRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
