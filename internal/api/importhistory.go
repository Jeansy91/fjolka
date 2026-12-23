package api

import (
	"net/http"
	"strconv"

	"github.com/jeansy91/fjolka/internal/covercheck"
)

const (
	// maxReviewItems bounds one review call, maxReviewBody its body.
	maxReviewItems = 500
	maxReviewBody  = 64 << 10
	// maxHistoryDays is far beyond any library and keeps the date arithmetic valid.
	maxHistoryDays = 36500
)

// importHistory lists the albums by their latest import, to review the covers.
func (s *Server) importHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := covercheck.HistoryFilter{State: q.Get("state"), Days: 30, Limit: queryInt(r, "limit"), Cursor: q.Get("cursor")}
	switch f.State {
	case "", covercheck.HistoryOpen, covercheck.HistoryDone, covercheck.HistoryAll:
	default:
		writeError(w, http.StatusBadRequest, "unknown state")
		return
	}
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxHistoryDays {
			writeError(w, http.StatusBadRequest, "days must be between 0 and 36500")
			return
		}
		f.Days = n
	}
	switch q.Get("added") {
	case "", "false":
	case "true":
		f.Added = true
	default:
		writeError(w, http.StatusBadRequest, "added must be true or false")
		return
	}
	page, err := s.covercheck.History(r.Context(), f)
	if err != nil {
		s.coverCheckFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// reviewImports ticks covers of the import history off, or opens them again.
func (s *Server) reviewImports(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items    []covercheck.Review `json:"items"`
		Reviewed *bool               `json:"reviewed"`
	}
	const invalid = "body must be {items: [{albumId, rev}], reviewed}"
	if !readBody(w, r, &body, bodyRule{limit: maxReviewBody, invalid: invalid, strict: true}) {
		return
	}
	if len(body.Items) == 0 || len(body.Items) > maxReviewItems || body.Reviewed == nil {
		writeError(w, http.StatusBadRequest, invalid)
		return
	}
	applied, err := s.covercheck.SetReviewed(r.Context(), currentUser(r).ID, body.Items, *body.Reviewed)
	if err != nil {
		s.coverCheckFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"applied": applied})
}
