package api

import (
	"net/http"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/lyrics"
)

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.lib.Stats(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

func (s *Server) artists(w http.ResponseWriter, r *http.Request) {
	page, err := s.lib.Artists(r.Context(), r.URL.Query().Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) artist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	a, err := s.lib.Artist(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, a)
}

func (s *Server) albums(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, err := s.lib.Albums(r.Context(), library.AlbumSort(q.Get("sort")), q.Get("cursor"), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, page)
}

func (s *Server) randomAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.lib.RandomAlbums(r.Context(), queryInt(r, "limit"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": albums})
}

func (s *Server) album(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	a, err := s.lib.Album(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, a)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		writeError(w, http.StatusBadRequest, "query too long")
		return
	}
	limit := queryInt(r, "limit")
	if limit == 0 {
		limit = 10
	}
	// Without "type" all three kinds are searched (the search box); with
	// "type" (artists, albums, tracks) one kind is paged with "offset".
	kind := r.URL.Query().Get("type")
	switch kind {
	case "", library.SearchArtists, library.SearchAlbums, library.SearchTracks:
	default:
		writeError(w, http.StatusBadRequest, "unknown type")
		return
	}
	res, err := s.lib.SearchPage(r.Context(), q, kind, limit, queryInt(r, "offset"), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, res)
}

// artistTracks returns all songs by an artist, for play all and shuffle.
func (s *Server) artistTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	tracks, err := s.lib.AllArtistTracks(r.Context(), id, currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": tracks})
}

// trackLyrics returns synced lines or plain text, or an empty source.
func (s *Server) trackLyrics(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	t, err := s.lib.TrackSummary(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	path, ok := s.libraryPath(t.Path)
	if !ok {
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	var l lyrics.Lyrics
	if s.lyrics != nil {
		l, err = s.lyrics.Get(r.Context(), lyrics.Track{
			ID: id, Path: path, Title: t.Title, Artist: t.Artist, Album: t.Album, DurationMS: t.DurationMS,
		})
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, r, l)
}
