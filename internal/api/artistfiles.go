package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/artistfiles"
)

func (s *Server) artistFilesStatus(w http.ResponseWriter, r *http.Request) {
	if s.files == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	st, err := s.files.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, st)
}

// setArtistFilesSettings stores the settings; switching writing on starts the job.
func (s *Server) setArtistFilesSettings(w http.ResponseWriter, r *http.Request) {
	if s.files == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Write    *bool  `json:"write"`
		Language string `json:"language"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "body must be {write, language}")
		return
	}
	if err := s.files.SetSettings(r.Context(), body.Write, body.Language); err != nil {
		if errors.Is(err, artistfiles.ErrBadLanguage) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	if body.Write != nil && *body.Write {
		// A running job makes another pass with the new setting.
		if err := s.files.Start(s.baseCtx); err != nil && !errors.Is(err, artistfiles.ErrRunning) {
			s.fail(w, r, err)
			return
		}
	}
	s.artistFilesStatus(w, r)
}

func (s *Server) runArtistFiles(w http.ResponseWriter, r *http.Request) {
	if s.files == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err := s.files.Start(s.baseCtx); err != nil {
		if errors.Is(err, artistfiles.ErrRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"started":true}` + "\n"))
}
