package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/jeansy91/fjolka/internal/cleanup"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// cleanupRoutes registers the routes of this file.
func (s *Server) cleanupRoutes(mux *http.ServeMux) {
	available := s.cleanup != nil
	mux.HandleFunc("GET /api/cleanup", s.admin(optional(available, s.cleanupStatus)))
	mux.HandleFunc("POST /api/cleanup/scan", s.admin(optional(available, s.cleanupScan)))
	mux.HandleFunc("POST /api/cleanup/scan/pause", s.admin(optional(available, s.cleanupPause)))
	mux.HandleFunc("POST /api/cleanup/scan/resume", s.admin(optional(available, s.cleanupResume)))
	mux.HandleFunc("GET /api/cleanup/items", s.admin(optional(available, s.cleanupItems)))
	mux.HandleFunc("POST /api/cleanup/ignore", s.admin(optional(available, s.cleanupIgnore)))
	mux.HandleFunc("POST /api/cleanup/apply", s.admin(optional(available, s.cleanupApply)))
	mux.HandleFunc("POST /api/cleanup/duplicates", s.admin(optional(available, s.cleanupDuplicates)))
	mux.HandleFunc("POST /api/cleanup/undo", s.admin(optional(available, s.cleanupUndo)))
	mux.HandleFunc("POST /api/cleanup/trash/empty", s.admin(optional(available, s.cleanupEmptyTrash)))
	mux.HandleFunc("GET /api/cleanup/singles", s.admin(optional(available, s.cleanupSingles)))
	mux.HandleFunc("PUT /api/cleanup/singles", s.admin(optional(available, s.cleanupSetSingles)))
	mux.HandleFunc("POST /api/cleanup/singles/{id}/restore", s.admin(optional(available, s.cleanupRestoreSingle)))
	mux.HandleFunc("GET /api/cleanup/eps", s.admin(optional(available, s.cleanupEPs)))
	mux.HandleFunc("PUT /api/cleanup/eps", s.admin(optional(available, s.cleanupSetEPs)))
	mux.HandleFunc("POST /api/cleanup/eps/{id}/restore", s.admin(optional(available, s.cleanupRestoreEP)))
	mux.HandleFunc("GET /api/albums/{id}/deletion", s.admin(optional(available, s.albumDeletion)))
	mux.HandleFunc("DELETE /api/albums/{id}", s.admin(optional(available, s.deleteAlbum)))
	mux.HandleFunc("GET /api/cleanup/albums", s.admin(optional(available, s.cleanupAlbums)))
	mux.HandleFunc("POST /api/cleanup/albums/{id}/restore", s.admin(optional(available, s.cleanupRestoreAlbum)))
}

// cleanupFail maps errors of the library cleanup to HTTP answers.
func (s *Server) cleanupFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cleanup.ErrBusy):
		writeCode(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, cleanup.ErrScanRunning):
		writeCode(w, http.StatusConflict, "scan_running", err.Error())
	case errors.Is(err, cleanup.ErrNoLibrary):
		writeCode(w, http.StatusConflict, "library_not_found", err.Error())
	case errors.Is(err, cleanup.ErrNotWritable):
		writeCode(w, http.StatusConflict, "library_not_writable", err.Error())
	case errors.Is(err, cleanup.ErrNoScan), errors.Is(err, cleanup.ErrNothingToDo):
		writeCode(w, http.StatusConflict, "nothing_to_do", err.Error())
	case errors.Is(err, cleanup.ErrNoAlbum):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, cleanup.ErrExists):
		writeCode(w, http.StatusConflict, "already_there", err.Error())
	case errors.Is(err, cleanup.ErrFileProblem):
		s.log.Warn("library cleanup: a file problem", "err", logsafe.Err(err))
		writeCode(w, http.StatusConflict, "file_problem", cleanup.ErrFileProblem.Error())
	case errors.Is(err, cleanup.ErrBadRequest):
		writeError(w, http.StatusBadRequest, "bad request")
	default:
		s.fail(w, r, err)
	}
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
	s.cleanup.Pause()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) cleanupResume(w http.ResponseWriter, r *http.Request) {
	if err := s.cleanup.Resume(s.baseCtx); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

// cleanupItems lists the findings of a category, page by page. status
// "duplicate" (category rename) lists the duplicates with both files compared.
//
//	GET /api/cleanup/items?category=rename&status=&offset=0&limit=50 → {"items": [...], "total": n}
func (s *Server) cleanupItems(w http.ResponseWriter, r *http.Request) {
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

// cleanupDuplicates keeps one file of each duplicate and moves the other to the
// trash: the items "ids", all between the folders "from" and "to" of the
// library, or with "all" every open one. Exactly one of the three is given.
// "keep" is "source", "target" or "recommended" (the better file of each pair).
// Files whose lengths differ are only settled by id with "differentLength".
//
//	POST /api/cleanup/duplicates {"ids": [1], "keep": "source", "differentLength": false}
//	POST /api/cleanup/duplicates {"from": "A/Old", "to": "A/New", "keep": "target"}
//	POST /api/cleanup/duplicates {"all": true, "keep": "recommended"}
func (s *Server) cleanupDuplicates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs             []int64 `json:"ids"`
		From            string  `json:"from"`
		To              string  `json:"to"`
		All             bool    `json:"all"`
		Keep            string  `json:"keep"`
		DifferentLength bool    `json:"differentLength"`
	}
	if !decode(w, r, &in) {
		return
	}
	req := cleanup.Resolution{IDs: in.IDs, From: in.From, To: in.To, All: in.All, Keep: in.Keep, DifferentLength: in.DifferentLength}
	if _, err := s.cleanup.Resolve(s.baseCtx, req); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

// cleanupUndo reverts the last run.
//
//	POST /api/cleanup/undo
func (s *Server) cleanupUndo(w http.ResponseWriter, r *http.Request) {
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
	if err := s.cleanup.EmptyTrash(s.baseCtx); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cleanupSingles says whether singles are removed after imports, and lists the
// removed ones that can be restored.
//
//	GET /api/cleanup/singles → {"auto": true, "removed": [{"id": 1, "title": "", "artist": "", "album": "", "albumId": 0, "tracks": 1, "removedAt": ""}]}
func (s *Server) cleanupSingles(w http.ResponseWriter, r *http.Request) {
	s.cleanupRemoved(w, r, s.cleanup.Singles)
}

// cleanupEPs is cleanupSingles for EPs.
//
//	GET /api/cleanup/eps → as /api/cleanup/singles
func (s *Server) cleanupEPs(w http.ResponseWriter, r *http.Request) {
	s.cleanupRemoved(w, r, s.cleanup.EPs)
}

func (s *Server) cleanupRemoved(w http.ResponseWriter, r *http.Request, list func(context.Context) (cleanup.Singles, error)) {
	out, err := list(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, out)
}

// cleanupSetSingles switches the removal after imports on or off.
//
//	PUT /api/cleanup/singles {"auto": false}
func (s *Server) cleanupSetSingles(w http.ResponseWriter, r *http.Request) {
	s.cleanupSetAuto(w, r, s.cleanup.SetAutoSingles, s.cleanup.Singles)
}

// cleanupSetEPs is cleanupSetSingles for EPs.
//
//	PUT /api/cleanup/eps {"auto": true}
func (s *Server) cleanupSetEPs(w http.ResponseWriter, r *http.Request) {
	s.cleanupSetAuto(w, r, s.cleanup.SetAutoEPs, s.cleanup.EPs)
}

func (s *Server) cleanupSetAuto(w http.ResponseWriter, r *http.Request, set func(context.Context, bool) error, list func(context.Context) (cleanup.Singles, error)) {
	var in struct {
		Auto *bool `json:"auto"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Auto == nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return
	}
	if err := set(r.Context(), *in.Auto); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	s.cleanupRemoved(w, r, list)
}

// cleanupRestoreSingle brings back one automatically removed single.
//
//	POST /api/cleanup/singles/{id}/restore
func (s *Server) cleanupRestoreSingle(w http.ResponseWriter, r *http.Request) {
	s.cleanupRestoreRun(w, r, s.cleanup.RestoreSingle)
}

// cleanupRestoreEP brings back one automatically removed EP.
//
//	POST /api/cleanup/eps/{id}/restore
func (s *Server) cleanupRestoreEP(w http.ResponseWriter, r *http.Request) {
	s.cleanupRestoreRun(w, r, s.cleanup.RestoreEP)
}

func (s *Server) cleanupRestoreRun(w http.ResponseWriter, r *http.Request, restore func(context.Context, int64) error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.cleanupFail(w, r, cleanup.ErrNothingToDo)
		return
	}
	if err := restore(s.baseCtx, id); err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	started(w)
}

// albumDeletion says what deleting an album would take away (admin).
//
//	GET /api/albums/{id}/deletion → {"tracks": 12, "bytes": 123456, "playlists": 3, "likes": 5}
func (s *Server) albumDeletion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.cleanupFail(w, r, cleanup.ErrNoAlbum)
		return
	}
	p, err := s.cleanup.AlbumDeletionPreview(r.Context(), id)
	if err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, p)
}

// deleteAlbum moves an album to the trash and takes it out of the library
// (admin). It can be restored until the trash is emptied.
//
//	DELETE /api/albums/{id} → {"id": 1, "artistGone": false}
func (s *Server) deleteAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.cleanupFail(w, r, cleanup.ErrNoAlbum)
		return
	}
	out, err := s.cleanup.DeleteAlbum(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	writeJSON(w, r, out)
}

// cleanupAlbums lists the deleted albums that can be restored.
//
//	GET /api/cleanup/albums → {"removed": [{"id": 1, "title": "", "artist": "", "tracks": 12, "bytes": 1, "removedBy": "", "removedAt": ""}]}
func (s *Server) cleanupAlbums(w http.ResponseWriter, r *http.Request) {
	list, err := s.cleanup.DeletedAlbums(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"removed": list})
}

// cleanupRestoreAlbum brings back a deleted album.
//
//	POST /api/cleanup/albums/{id}/restore → {"albumId": 7}
func (s *Server) cleanupRestoreAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.cleanupFail(w, r, cleanup.ErrNothingToDo)
		return
	}
	albumID, err := s.cleanup.RestoreAlbum(r.Context(), id)
	if err != nil {
		s.cleanupFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"albumId": albumID})
}
