package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/playlists"
)

// maxPlaylistBody bounds the body of a request that sends song ids: 10,000
// ids with separators, or as many entries to remove (position and id, up to
// about 50 bytes each).
const maxPlaylistBody = 512 << 10

// maxSearchQuery is the longest search text for playlists, in characters.
const maxSearchQuery = 200

// playlistRoutes registers the routes of this file.
func (s *Server) playlistRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/playlists", s.authed(s.playlistRoute(s.listPlaylists)))
	mux.HandleFunc("GET /api/playlists/shared", s.authed(s.playlistRoute(s.sharedPlaylists)))
	mux.HandleFunc("GET /api/playlists/search", s.authed(s.playlistRoute(s.searchPlaylists)))
	mux.HandleFunc("POST /api/playlists", s.authed(s.playlistRoute(s.createPlaylist)))
	mux.HandleFunc("GET /api/playlists/{id}", s.authed(s.playlistRoute(s.playlist)))
	mux.HandleFunc("PATCH /api/playlists/{id}", s.authed(s.playlistRoute(s.updatePlaylist)))
	mux.HandleFunc("DELETE /api/playlists/{id}", s.authed(s.playlistRoute(s.deletePlaylist)))
	mux.HandleFunc("POST /api/playlists/{id}/tracks", s.authed(s.playlistRoute(s.addPlaylistTracks)))
	mux.HandleFunc("DELETE /api/playlists/{id}/tracks/{position}", s.authed(s.playlistRoute(s.removePlaylistTrack)))
	mux.HandleFunc("GET /api/playlists/{id}/duplicates", s.authed(s.playlistRoute(s.playlistDuplicates)))
	mux.HandleFunc("POST /api/playlists/{id}/tracks/remove", s.authed(s.playlistRoute(s.removePlaylistTracks)))
	mux.HandleFunc("GET /api/playlists/{id}/suggestions", s.authed(s.playlistRoute(s.playlistSuggestions)))
}

// playlistFail maps playlist errors to HTTP responses.
func (s *Server) playlistFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, playlists.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, playlists.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, playlists.ErrUnknownSong):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.fail(w, r, err)
	}
}

// playlistRoute answers 404 when the server has no playlist store.
func (s *Server) playlistRoute(next http.HandlerFunc) http.HandlerFunc {
	return optional(s.playlists != nil, next)
}

// listPlaylists returns the playlists of the signed-in person.
//
//	GET /api/playlists → {"items": [...]}
func (s *Server) listPlaylists(w http.ResponseWriter, r *http.Request) {
	items, err := s.playlists.List(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// sharedPlaylists returns the public playlists of the other people.
//
//	GET /api/playlists/shared → {"items": [...]}
func (s *Server) sharedPlaylists(w http.ResponseWriter, r *http.Request) {
	items, err := s.playlists.Shared(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// searchPlaylists finds the own and the public playlists by name.
//
//	GET /api/playlists/search?q=...&limit=50 → {"items": [...], "total": n}
func (s *Server) searchPlaylists(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if utf8.RuneCountInString(q) > maxSearchQuery {
		writeError(w, http.StatusBadRequest, "query too long")
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = min(n, 200)
	}
	items, total, err := s.playlists.Search(r.Context(), currentUser(r).ID, q, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "total": total})
}

// createPlaylist makes a playlist, optionally with songs.
//
//	POST /api/playlists {"name": "...", "trackIds": [1, 2]} → the playlist
func (s *Server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string  `json:"name"`
		TrackIDs []int64 `json:"trackIds"`
	}
	if !readPlaylistJSON(w, r, &body) {
		return
	}
	u := currentUser(r)
	id, err := s.playlists.Create(r.Context(), u.ID, strings.TrimSpace(body.Name), body.TrackIDs)
	if err != nil {
		s.playlistFail(w, r, err)
		return
	}
	p, err := s.playlists.Get(r.Context(), u.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(p)
}

// playlistDetail is a playlist with its songs.
type playlistDetail struct {
	playlists.Playlist
	Tracks []library.Track `json:"tracks"`
	// Import is set for the owner of a playlist that was imported from another service.
	Import *playlistimport.Import `json:"import,omitempty"`
}

// playlist returns one playlist with its songs: the person's own or a public one.
func (s *Server) playlist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	p, tracks, err := s.playlists.Songs(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := playlistDetail{Playlist: p, Tracks: tracks}
	if s.pimport != nil && p.Own {
		if imp, err := s.pimport.ForPlaylist(r.Context(), currentUser(r).ID, id); err == nil {
			d.Import = &imp
		} else if !errors.Is(err, library.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, d)
}

// updatePlaylist changes name, comment, visibility or the suggestions switch.
//
//	PATCH /api/playlists/{id} {"name"?, "comment"?, "public"?, "blend"?}
func (s *Server) updatePlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Name    *string `json:"name"`
		Comment *string `json:"comment"`
		Public  *bool   `json:"public"`
		Blend   *bool   `json:"blend"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	patch := playlists.Patch{Public: body.Public, Blend: body.Blend}
	if body.Name != nil {
		n := strings.TrimSpace(*body.Name)
		patch.Name = &n
	}
	if body.Comment != nil {
		c := strings.TrimSpace(*body.Comment)
		patch.Comment = &c
	}
	u := currentUser(r)
	if err := s.playlists.Update(r.Context(), u.ID, id, patch); err != nil {
		s.playlistFail(w, r, err)
		return
	}
	p, err := s.playlists.Get(r.Context(), u.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, p)
}

// deletePlaylist removes a playlist of the signed-in person.
func (s *Server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.playlists.Delete(r.Context(), currentUser(r).ID, id); err != nil {
		s.playlistFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addPlaylistTracks adds songs at the end or in front of a position (0-based).
//
//	POST /api/playlists/{id}/tracks {"trackIds": [1, 2], "position": 3, "checkDuplicates": true} → the playlist
//
// With checkDuplicates nothing is added if a song is in the playlist already,
// also from another album; the answer is then 409 {"error", "code":
// "duplicates", "duplicates": [{"trackId", "existing": track}]}.
func (s *Server) addPlaylistTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		TrackIDs        []int64 `json:"trackIds"`
		Position        *int    `json:"position"`
		CheckDuplicates bool    `json:"checkDuplicates"`
	}
	if !readPlaylistJSON(w, r, &body) {
		return
	}
	if len(body.TrackIDs) == 0 {
		writeError(w, http.StatusBadRequest, "trackIds is required")
		return
	}
	u := currentUser(r)
	if err := s.playlists.AddSongs(r.Context(), u.ID, id, body.TrackIDs, body.Position, body.CheckDuplicates); err != nil {
		var dup *playlists.DuplicatesError
		if errors.As(err, &dup) {
			s.writeDuplicates(w, r, dup)
			return
		}
		s.playlistFail(w, r, err)
		return
	}
	p, err := s.playlists.Get(r.Context(), u.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, p)
}

// duplicateSong is a song that was not added because the playlist has it.
type duplicateSong struct {
	TrackID  int64         `json:"trackId"`
	Existing library.Track `json:"existing"`
}

// writeDuplicates answers 409 with the entries of the playlist that the songs
// match, so the client can show them and ask.
func (s *Server) writeDuplicates(w http.ResponseWriter, r *http.Request, dup *playlists.DuplicatesError) {
	ids := make([]int64, len(dup.Duplicates))
	for i, d := range dup.Duplicates {
		ids[i] = d.Existing
	}
	tracks, err := s.lib.TracksByIDs(r.Context(), currentUser(r).ID, ids)
	if err != nil {
		s.fail(w, r, fmt.Errorf("load duplicate songs: %w", err))
		return
	}
	byID := make(map[int64]library.Track, len(tracks))
	for _, t := range tracks {
		byID[t.ID] = t
	}
	items := make([]duplicateSong, 0, len(dup.Duplicates))
	for _, d := range dup.Duplicates {
		// A song can leave the library between the check and this read.
		if t, ok := byID[d.Existing]; ok {
			items = append(items, duplicateSong{TrackID: d.TrackID, Existing: t})
		}
	}
	writeCodeExtra(w, http.StatusConflict, "duplicates", dup.Error(), map[string]any{"duplicates": items})
}

// removePlaylistTrack removes the entry at a position (0-based, as listed).
// With ?trackId= the entry must be that song, or the answer is 409.
//
//	DELETE /api/playlists/{id}/tracks/{position}[?trackId=5]
func (s *Server) removePlaylistTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	pos, err := strconv.Atoi(r.PathValue("position"))
	if !ok || err != nil || pos < 0 {
		writeError(w, http.StatusBadRequest, "invalid id or position")
		return
	}
	var song int64
	if v := r.URL.Query().Get("trackId"); v != "" {
		if song, err = strconv.ParseInt(v, 10, 64); err != nil || song <= 0 {
			writeError(w, http.StatusBadRequest, "invalid trackId")
			return
		}
	}
	if err := s.playlists.RemoveSong(r.Context(), currentUser(r).ID, id, pos, song); err != nil {
		s.playlistFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// playlistDuplicates returns the songs the playlist has more than once, also
// from other albums, with the position suggested to keep. Owner only.
//
//	GET /api/playlists/{id}/duplicates → {"items": [{"keep": 0, "entries": [{"position": 0, "track": {...}}]}]}
func (s *Server) playlistDuplicates(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	items, err := s.playlists.Duplicates(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.playlistFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// removePlaylistTracks removes several entries at once. If one of them no
// longer holds its song, nothing is removed and the answer is 409.
//
//	POST /api/playlists/{id}/tracks/remove {"entries": [{"position": 3, "trackId": 5}]} → the playlist
func (s *Server) removePlaylistTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Entries []playlists.Entry `json:"entries"`
	}
	if !readPlaylistJSON(w, r, &body) {
		return
	}
	u := currentUser(r)
	if err := s.playlists.RemoveSongs(r.Context(), u.ID, id, body.Entries); err != nil {
		s.playlistFail(w, r, err)
		return
	}
	p, err := s.playlists.Get(r.Context(), u.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, p)
}

// playlistSuggestions returns songs that fit a playlist and are not in it,
// each with the reason. The client decides whether to show them (the
// playlist's switch and the person's setting).
//
//	GET /api/playlists/{id}/suggestions?count=10&exclude=1,2,3 → {"items": [{"track", "reason"}]}
func (s *Server) playlistSuggestions(w http.ResponseWriter, r *http.Request) {
	if s.disc == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	q := r.URL.Query()
	count := 10
	if v := q.Get("count"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid count")
			return
		}
		count = min(n, 100)
	}
	var exclude []int64
	if v := q.Get("exclude"); v != "" {
		parts := strings.Split(v, ",")
		if len(parts) > 2000 {
			writeError(w, http.StatusBadRequest, "too many excluded tracks")
			return
		}
		for _, p := range parts {
			n, err := strconv.ParseInt(p, 10, 64)
			if err != nil || n <= 0 {
				writeError(w, http.StatusBadRequest, "invalid exclude list")
				return
			}
			exclude = append(exclude, n)
		}
	}
	u := currentUser(r)
	if _, err := s.playlists.Get(r.Context(), u.ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	ids, err := s.playlists.SongIDs(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	picks, err := s.disc.PlaylistSuggestions(r.Context(), u.ID, ids, exclude, count, u.DiscoveryRange)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]radioItem, len(picks))
	for i, p := range picks {
		items[i] = radioItem{Track: p.Track, Reason: p.Reason}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}
