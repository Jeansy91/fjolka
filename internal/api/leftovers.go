package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/httppace"
)

// leftoverFail maps errors of the leftovers to HTTP answers.
func (s *Server) leftoverFail(w http.ResponseWriter, r *http.Request, err error) {
	var le acquisition.LeftoverError
	switch {
	case errors.As(err, &le):
		writeCode(w, http.StatusConflict, string(le), le.Error())
	case errors.Is(err, acquisition.ErrNotFound):
		writeCode(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, acquisition.ErrUnavailable):
		writeCode(w, http.StatusBadGateway, "musicbrainz_unavailable", err.Error())
	case errors.Is(err, acquisition.ErrBadID):
		writeCode(w, http.StatusBadRequest, "bad_id", err.Error())
	case errors.Is(err, acquisition.ErrBadFilter):
		writeCode(w, http.StatusBadRequest, "bad_request", "bad request")
	default:
		s.fail(w, r, err)
	}
}

// leftoverRoutes are the endpoints for old music in the downloads folders; admins only.
func (s *Server) leftoverRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/leftovers", s.admin(s.acqRoute(s.leftovers)))
	mux.HandleFunc("POST /api/leftovers/scan", s.admin(s.acqRoute(s.leftoverScan)))
	mux.HandleFunc("POST /api/leftovers/scan/stop", s.admin(s.acqRoute(s.leftoverStop)))
	mux.HandleFunc("GET /api/leftovers/items", s.admin(s.acqRoute(s.leftoverItems)))
	mux.HandleFunc("GET /api/leftovers/items/{id}", s.admin(s.acqRoute(s.leftoverItem)))
	mux.HandleFunc("GET /api/leftovers/items/{id}/search", s.admin(s.acqRoute(s.leftoverSearch)))
	mux.HandleFunc("POST /api/leftovers/items/{id}/match", s.admin(s.acqRoute(s.leftoverMatch)))
	mux.HandleFunc("POST /api/leftovers/import", s.admin(s.acqRoute(s.leftoverImport)))
	mux.HandleFunc("POST /api/leftovers/trash", s.admin(s.acqRoute(s.leftoverTrash)))
	mux.HandleFunc("POST /api/leftovers/restore", s.admin(s.acqRoute(s.leftoverRestore)))
	mux.HandleFunc("POST /api/leftovers/trash/empty", s.admin(s.acqRoute(s.leftoverEmptyTrash)))
	mux.HandleFunc("POST /api/leftovers/ignore", s.admin(s.acqRoute(s.leftoverIgnore)))
}

func (s *Server) leftovers(w http.ResponseWriter, r *http.Request) {
	o, err := s.acq.Leftovers(r.Context())
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, o)
}

func (s *Server) leftoverScan(w http.ResponseWriter, r *http.Request) {
	if err := s.acq.StartLeftoverScan(r.Context(), s.baseCtx); err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	started(w)
}

func (s *Server) leftoverStop(w http.ResponseWriter, _ *http.Request) {
	s.acq.StopLeftoverScan()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) leftoverItems(w http.ResponseWriter, r *http.Request) {
	items, total, err := s.acq.LeftoverItems(r.Context(), r.URL.Query().Get("view"), queryInt(r, "offset"), queryInt(r, "limit"))
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "total": total})
}

func (s *Server) leftoverItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.leftoverFail(w, r, acquisition.ErrNotFound)
		return
	}
	d, err := s.acq.LeftoverDetailOf(r.Context(), id)
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, d)
}

func (s *Server) leftoverSearch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.leftoverFail(w, r, acquisition.ErrNotFound)
		return
	}
	q := r.URL.Query().Get("q")
	if len(q) > 300 {
		s.leftoverFail(w, r, acquisition.ErrBadFilter)
		return
	}
	releases, err := s.acq.SearchLeftover(httppace.Interactive(r.Context()), id, q)
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"releases": releases})
}

func (s *Server) leftoverMatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.leftoverFail(w, r, acquisition.ErrNotFound)
		return
	}
	var in struct {
		Release string `json:"release"`
	}
	if !decode(w, r, &in) {
		return
	}
	d, err := s.acq.MatchLeftover(httppace.Interactive(r.Context()), id, in.Release)
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	writeJSON(w, r, d)
}

// leftoverSelection is what the bulk endpoints take: items, or a whole view.
type leftoverSelection struct {
	IDs     []int64 `json:"ids"`
	View    string  `json:"view"`
	Release string  `json:"release"`
}

func (s *Server) leftoverImport(w http.ResponseWriter, r *http.Request) {
	var in leftoverSelection
	if !decode(w, r, &in) {
		return
	}
	n, err := s.acq.ImportLeftovers(httppace.Interactive(r.Context()), in.IDs, in.View, in.Release)
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]int{"queued": n})
}

func (s *Server) leftoverTrash(w http.ResponseWriter, r *http.Request) {
	var in leftoverSelection
	if !decode(w, r, &in) {
		return
	}
	moved, failed, err := s.acq.TrashLeftovers(r.Context(), in.IDs, in.View)
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]int{"moved": moved, "failed": failed})
}

func (s *Server) leftoverRestore(w http.ResponseWriter, r *http.Request) {
	var in leftoverSelection
	if !decode(w, r, &in) {
		return
	}
	restored, failed, err := s.acq.RestoreLeftovers(r.Context(), in.IDs)
	if err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]int{"restored": restored, "failed": failed})
}

func (s *Server) leftoverEmptyTrash(w http.ResponseWriter, r *http.Request) {
	if err := s.acq.EmptyLeftoverTrash(r.Context()); err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) leftoverIgnore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs    []int64 `json:"ids"`
		Ignore bool    `json:"ignore"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.acq.IgnoreLeftovers(r.Context(), in.IDs, in.Ignore); err != nil {
		s.leftoverFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
