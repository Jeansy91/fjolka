package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/jeansy91/fjolka/internal/cleanup"
)

// cleanupFail maps errors of the library cleanup to HTTP answers.
func (s *Server) cleanupFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cleanup.ErrBusy):
		writeCode(w, http.StatusConflict, "busy", err.Error(), nil)
	case errors.Is(err, cleanup.ErrScanRunning):
		writeCode(w, http.StatusConflict, "scan_running", err.Error(), nil)
	case errors.Is(err, cleanup.ErrNoLibrary):
		writeCode(w, http.StatusConflict, "library_not_found", err.Error(), nil)
	case errors.Is(err, cleanup.ErrNotWritable):
		writeCode(w, http.StatusConflict, "library_not_writable", err.Error(), nil)
	case errors.Is(err, cleanup.ErrNoScan), errors.Is(err, cleanup.ErrNothingToDo):
		writeCode(w, http.StatusConflict, "nothing_to_do", err.Error(), nil)
	case errors.Is(err, cleanup.ErrBadRequest):
		writeError(w, http.StatusBadRequest, "bad request")
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) cleanupRoute(w http.ResponseWriter) bool {
	if s.cleanup == nil {
		writeError(w, http.StatusNotFound, "not found")
		return false
	}
	return true
}

func started(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"started":true}` + "\n"))
}

// cleanupStatus returns the plan with counts per category, the progress of the
// scan and the last run (admin).
//
//	GET /api/cleanup
func (s *Server) cleanupStatus(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	st, err := s.cleanup.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, st)
}

// cleanupScan starts a scan that builds a new plan. It never changes a file.
//
//	POST /api/cleanup/scan {"checkCover": false}
func (s *Server) cleanupScan(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	var in struct {
		CheckCover bool `json:"checkCover"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.cleanup.StartScan(s.baseCtx, in.CheckCover); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

func (s *Server) cleanupPause(w http.ResponseWriter, _ *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	s.cleanup.Pause()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) cleanupResume(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	if err := s.cleanup.Resume(s.baseCtx); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

// cleanupItems lists the findings of a category, page by page.
//
//	GET /api/cleanup/items?category=rename&status=&offset=0&limit=50 → {"items": [...], "total": n}
func (s *Server) cleanupItems(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit == 0 {
		limit = 50
	}
	items, total, err := s.cleanup.Items(r.Context(), q.Get("category"), q.Get("status"), offset, limit)
	if err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "total": total})
}

// cleanupIgnore marks items as ignored, or puts them back.
//
//	POST /api/cleanup/ignore {"ids": [1, 2], "ignore": true}
func (s *Server) cleanupIgnore(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	var in struct {
		IDs    []int64 `json:"ids"`
		Ignore bool    `json:"ignore"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.cleanup.Ignore(r.Context(), in.IDs, in.Ignore); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cleanupApply applies the given items of a category, or all pending ones when
// "ids" is empty. Nothing happens without this call.
//
//	POST /api/cleanup/apply {"category": "rename", "ids": []}
func (s *Server) cleanupApply(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	var in struct {
		Category string  `json:"category"`
		IDs      []int64 `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	if _, err := s.cleanup.Apply(s.baseCtx, in.Category, in.IDs); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

// cleanupUndo reverts the last run.
//
//	POST /api/cleanup/undo
func (s *Server) cleanupUndo(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	if err := s.cleanup.Undo(s.baseCtx); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

// cleanupEmptyTrash deletes what the cleanup moved to the trash folder.
//
//	POST /api/cleanup/trash/empty
func (s *Server) cleanupEmptyTrash(w http.ResponseWriter, r *http.Request) {
	if !s.cleanupRoute(w) {
		return
	}
	if err := s.cleanup.EmptyTrash(s.baseCtx); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
