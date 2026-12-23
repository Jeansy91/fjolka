package api

import (
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/covercheck"
)

// coverCheckRoutes registers the routes of this file.
func (s *Server) coverCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/covercheck/status", s.admin(s.coverCheckStatus))
	mux.HandleFunc("POST /api/covercheck/run", s.admin(s.runCoverCheck))
	mux.HandleFunc("PUT /api/covercheck/settings", s.admin(s.setCoverCheckSettings))
	mux.HandleFunc("GET /api/covercheck/albums", s.admin(s.coverCheckAlbums))
	mux.HandleFunc("GET /api/albums/{id}/covercheck", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Flag(r.Context(), id)
	})))
	mux.HandleFunc("POST /api/albums/{id}/covercheck", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Check(r.Context(), id)
	})))
	mux.HandleFunc("POST /api/albums/{id}/covercheck/ignore", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Ignore(r.Context(), id)
	})))
	mux.HandleFunc("POST /api/albums/{id}/covercheck/unignore", s.admin(s.albumCoverCheck(func(c *covercheck.Service, r *http.Request, id int64) (covercheck.Flag, error) {
		return c.Unignore(r.Context(), id)
	})))
}

// coverCheckFail maps errors of the cover check to HTTP answers.
func (s *Server) coverCheckFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, covercheck.ErrNoAlbum), errors.Is(err, covercheck.ErrNoCover), errors.Is(err, covercheck.ErrNotChecked):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, covercheck.ErrRunning), errors.Is(err, covercheck.ErrNothingToIgnore):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, covercheck.ErrBadMinSize):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) coverCheckStatus(w http.ResponseWriter, r *http.Request) {
	if s.covercheck == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	st, err := s.covercheck.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, st)
}

// runCoverCheck starts the check of all covers that changed. It never changes a cover.
func (s *Server) runCoverCheck(w http.ResponseWriter, r *http.Request) {
	if s.covercheck == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err := s.covercheck.Start(s.baseCtx); err != nil {
		s.coverCheckFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"started":true}` + "\n"))
}

func (s *Server) setCoverCheckSettings(w http.ResponseWriter, r *http.Request) {
	if s.covercheck == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		MinSize int `json:"minSize"`
	}
	if !decodeStrict(w, r, &body, "body must be {minSize}") {
		return
	}
	if err := s.covercheck.SetMinSize(r.Context(), body.MinSize); err != nil {
		s.coverCheckFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, covercheck.Settings{MinSize: body.MinSize})
}

func (s *Server) coverCheckAlbums(w http.ResponseWriter, r *http.Request) {
	if s.covercheck == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	q := r.URL.Query()
	f := covercheck.ListFilter{Status: q.Get("status"), Severity: q.Get("severity"), Issue: q.Get("issue"), Limit: queryInt(r, "limit"), Offset: queryInt(r, "offset")}
	switch f.Status {
	case "", covercheck.StatusFlagged, covercheck.StatusIgnored, covercheck.StatusFailed:
	default:
		writeError(w, http.StatusBadRequest, "unknown status")
		return
	}
	switch f.Severity {
	case "", covercheck.SeverityProblem, covercheck.SeverityHint:
	default:
		writeError(w, http.StatusBadRequest, "unknown severity")
		return
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	items, total, err := s.covercheck.List(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "total": total})
}

// albumCoverCheck runs one of the per-album operations and answers with the flag.
func (s *Server) albumCoverCheck(do func(*covercheck.Service, *http.Request, int64) (covercheck.Flag, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok || s.covercheck == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		f, err := do(s.covercheck, r, id)
		if err != nil {
			s.coverCheckFail(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, f)
	}
}
