package api

import (
	"context"
	"net/http"

	"github.com/jeansy91/fjolka/internal/library"
)

// activityRoutes registers the routes of this file.
func (s *Server) activityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/tracks/lookup", s.authed(s.lookupTracks))
	mux.HandleFunc("POST /api/plays", s.authed(s.recordPlay))
	mux.HandleFunc("GET /api/plays", s.authed(s.history))
	mux.HandleFunc("GET /api/plays/albums", s.authed(s.recentAlbums))
	mux.HandleFunc("GET /api/likes", s.authed(s.likedTracks))
	mux.HandleFunc("PUT /api/likes/{id}", s.authed(s.like))
	mux.HandleFunc("DELETE /api/likes/{id}", s.authed(s.unlike))
	mux.HandleFunc("GET /api/dislikes", s.authed(s.dislikedTracks))
	mux.HandleFunc("PUT /api/dislikes/{id}", s.authed(s.dislike))
	mux.HandleFunc("DELETE /api/dislikes/{id}", s.authed(s.undislike))
}

func (s *Server) recordPlay(w http.ResponseWriter, r *http.Request) {
	var p library.Play
	if !readJSON(w, r, &p) {
		return
	}
	if p.TrackID <= 0 {
		writeError(w, http.StatusBadRequest, "trackId required")
		return
	}
	if err := s.lib.RecordPlay(r.Context(), currentUser(r).ID, p); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxLookupIDs bounds one lookup; that many IDs fit into readJSON's body limit.
const maxLookupIDs = 5000

// lookupTracks answers the tracks of the given IDs, so the web player can
// restore its queue. They come in the order asked for, once per occurrence;
// unknown and deleted IDs are left out.
func (s *Server) lookupTracks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if len(body.IDs) > maxLookupIDs {
		writeError(w, http.StatusBadRequest, "too many ids")
		return
	}
	tracks, err := s.lib.TracksByIDs(r.Context(), currentUser(r).ID, body.IDs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": tracks})
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	page, err := s.lib.History(r.Context(), currentUser(r).ID, r.URL.Query().Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) recentAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.lib.RecentAlbums(r.Context(), currentUser(r).ID, queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": albums})
}

func (s *Server) likedTracks(w http.ResponseWriter, r *http.Request) {
	page, err := s.lib.LikedTracks(r.Context(), currentUser(r).ID, r.URL.Query().Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) dislikedTracks(w http.ResponseWriter, r *http.Request) {
	page, err := s.lib.DislikedTracks(r.Context(), currentUser(r).ID, r.URL.Query().Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

// setRating runs set (SetLike or SetDislike) for the track in the path.
func (s *Server) setRating(w http.ResponseWriter, r *http.Request, set func(ctx context.Context, userID, trackID int64, on bool) error, on bool) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := set(r.Context(), currentUser(r).ID, id, on); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) like(w http.ResponseWriter, r *http.Request) {
	s.setRating(w, r, s.lib.SetLike, true)
}

func (s *Server) unlike(w http.ResponseWriter, r *http.Request) {
	s.setRating(w, r, s.lib.SetLike, false)
}

func (s *Server) dislike(w http.ResponseWriter, r *http.Request) {
	s.setRating(w, r, s.lib.SetDislike, true)
}

func (s *Server) undislike(w http.ResponseWriter, r *http.Request) {
	s.setRating(w, r, s.lib.SetDislike, false)
}
