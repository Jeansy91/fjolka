package api

import (
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/metadata"
)

// metadataRoutes registers the routes of this file.
func (s *Server) metadataRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/metadata/status", s.authed(s.metadataStatus))
	mux.HandleFunc("POST /api/metadata/match", s.admin(s.startMatching))
}

func (s *Server) metadataStatus(w http.ResponseWriter, r *http.Request) {
	if s.meta == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	st, err := s.meta.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := struct {
		metadata.Status
		// Artwork is the cover art job, which runs after matching.
		Artwork *artwork.Status `json:"artwork,omitempty"`
		// ArtistInfo is the biography and photo job, which runs after artwork.
		ArtistInfo *artistinfo.Status `json:"artistInfo,omitempty"`
	}{Status: st}
	if s.art != nil {
		as, err := s.art.Status(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Artwork = &as
	}
	if s.info != nil {
		is, err := s.info.Status(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.ArtistInfo = &is
	}
	writeJSON(w, r, out)
}

// startMatching starts a MusicBrainz matching run. The optional JSON body
// {"retryUnmatched": true} also retries albums and artists that were
// recently marked unmatched.
func (s *Server) startMatching(w http.ResponseWriter, r *http.Request) {
	if s.meta == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		RetryUnmatched bool `json:"retryUnmatched"`
	}
	if r.ContentLength != 0 {
		if !decodeSmallOptional(w, r, &body) {
			return
		}
	}
	err := s.meta.Start(s.baseCtx, metadata.Options{RetryUnmatched: body.RetryUnmatched})
	switch {
	case errors.Is(err, metadata.ErrRunning), errors.Is(err, metadata.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}
