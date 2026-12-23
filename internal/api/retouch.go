package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/retouch"
)

// retouchRoutes registers the routes of this file.
func (s *Server) retouchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/retouch/status", s.admin(s.retouchStatus))
	mux.HandleFunc("POST /api/retouch/run", s.admin(s.runRetouch))
	mux.HandleFunc("GET /api/retouch/proposals", s.admin(s.retouchProposals))
	mux.HandleFunc("GET /api/albums/{id}/retouch", s.admin(s.albumRetouch()))
	mux.HandleFunc("POST /api/albums/{id}/retouch/detect", s.admin(s.retouchAction(s.retouch.Detect)))
	mux.HandleFunc("POST /api/albums/{id}/retouch/render", s.admin(s.retouchRender))
	mux.HandleFunc("POST /api/albums/{id}/retouch/accept", s.admin(s.retouchAction(s.retouch.Accept)))
	mux.HandleFunc("POST /api/albums/{id}/retouch/reject", s.admin(s.retouchAction(s.retouch.Reject)))
	mux.HandleFunc("POST /api/albums/{id}/retouch/restore", s.admin(s.retouchActionIf(s.retouch.Restore, func() bool { return s.retouch != nil })))
}

// retouchFail maps errors of the retouch service to HTTP answers.
func (s *Server) retouchFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, retouch.ErrDisabled), errors.Is(err, retouch.ErrNoAlbum):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, retouch.ErrBadBox):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, retouch.ErrNoCover), errors.Is(err, retouch.ErrRetouched), errors.Is(err, retouch.ErrNotRetouched),
		errors.Is(err, retouch.ErrNoProposal), errors.Is(err, retouch.ErrChanged), errors.Is(err, retouch.ErrRunning),
		errors.Is(err, retouch.ErrBaseMissing):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, retouch.ErrNotReady):
		writeError(w, http.StatusServiceUnavailable, "the retouch service is not ready yet")
	case errors.Is(err, context.Canceled), r.Context().Err() != nil:
		// client went away
	case errors.Is(err, retouch.ErrUnavailable):
		s.log.Warn("retouch service unavailable", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "the retouch service is unavailable")
	case errors.Is(err, retouch.ErrNoCache):
		s.log.Warn("retouch failed", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "the retouched cover could not be stored")
	default:
		s.log.Warn("retouch failed", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "retouching failed")
	}
}

type proposalJSON struct {
	retouch.Proposal
	// ImageURL is the retouched preview, served by this server.
	ImageURL string `json:"imageUrl,omitempty"`
}

func newProposalJSON(p retouch.Proposal) proposalJSON {
	out := proposalJSON{Proposal: p}
	if p.Image != "" && p.UpdatedAt != nil {
		out.ImageURL = "/api/albums/" + strconv.FormatInt(p.AlbumID, 10) + "/retouch/image?v=" + strconv.FormatInt(p.UpdatedAt.UnixMicro(), 36)
	}
	return out
}

func (s *Server) retouchStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.retouch.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, st)
}

// runRetouch starts the scan that makes proposals. It never applies one.
func (s *Server) runRetouch(w http.ResponseWriter, r *http.Request) {
	if err := s.retouch.Start(s.baseCtx); err != nil {
		s.retouchFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) retouchProposals(w http.ResponseWriter, r *http.Request) {
	if !s.retouch.Enabled() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	status := r.URL.Query().Get("status")
	if status == "" {
		status = retouch.StatusReady
	}
	switch status {
	case retouch.StatusNone, retouch.StatusFound, retouch.StatusReady, retouch.StatusAccepted, retouch.StatusRejected, retouch.StatusFailed:
	default:
		writeError(w, http.StatusBadRequest, "unknown status")
		return
	}
	limit := queryInt(r, "limit")
	if limit <= 0 {
		limit = 24
	}
	items, total, err := s.retouch.List(r.Context(), status, limit, queryInt(r, "offset"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]proposalJSON, len(items))
	for i, p := range items {
		out[i] = newProposalJSON(p)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": out, "total": total})
}

// retouchAction runs one of the per-album operations and answers with the new state.
func (s *Server) retouchAction(do func(context.Context, int64) (retouch.Proposal, error)) http.HandlerFunc {
	return s.retouchActionIf(do, s.retouch.Enabled)
}

// retouchActionIf is retouchAction with its own test for "the endpoint exists".
func (s *Server) retouchActionIf(do func(context.Context, int64) (retouch.Proposal, error), exists func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok || !exists() {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		p, err := do(r.Context(), id)
		if err != nil {
			s.retouchFail(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, newProposalJSON(p))
	}
}

func (s *Server) albumRetouch() http.HandlerFunc {
	return s.retouchAction(s.retouch.Proposal)
}

func (s *Server) retouchRender(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.retouch.Enabled() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var box retouch.Box
	if !decodeStrict(w, r, &box, "body must be {x, y, w, h}") {
		return
	}
	box.Score = 0
	p, err := s.retouch.Render(r.Context(), id, box)
	if err != nil {
		s.retouchFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, newProposalJSON(p))
}

// retouchImage serves the retouched preview of a proposal (or its thumbnail
// with ?size=). The "v" parameter only busts caches.
func (s *Server) retouchImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.retouch.Enabled() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	p, err := s.retouch.Proposal(r.Context(), id)
	if err != nil {
		s.retouchFail(w, r, err)
		return
	}
	path := s.retouch.File(p.Image)
	if path == "" {
		writeError(w, http.StatusNotFound, "no retouched image")
		return
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "no retouched image")
		return
	}
	s.serveImage(w, r, imaging.Source{Path: path, ModTime: fi.ModTime(), Size: fi.Size()}, r.URL.Query().Get("v") != "")
}
