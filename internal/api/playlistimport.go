package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeansy91/fjolka/internal/httppace"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/playlists"
)

// playlistImportRoutes registers the routes of this file.
func (s *Server) playlistImportRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/playlists/{id}/import", s.authed(s.pimportRoute(s.playlistImportOf)))
	mux.HandleFunc("GET /api/playlist-import/providers", s.authed(s.pimportRoute(s.importProviders)))
	mux.HandleFunc("POST /api/playlist-import/preview", s.authed(s.pimportRoute(s.importPreview)))
	mux.HandleFunc("GET /api/playlist-import/search/{provider}", s.authed(s.pimportRoute(s.searchImport)))
	mux.HandleFunc("GET /api/playlist-import/library/{provider}", s.authed(s.pimportRoute(s.importLibrary)))
	mux.HandleFunc("PUT /api/playlist-import/library/{provider}", s.authed(s.pimportRoute(s.setImportProfile)))
	mux.HandleFunc("DELETE /api/playlist-import/library/{provider}", s.authed(s.pimportRoute(s.forgetImportLibrary)))
	mux.HandleFunc("POST /api/playlist-import/library/{provider}/upload", s.authed(s.pimportRoute(s.uploadImportLibrary)))
	mux.HandleFunc("GET /api/playlist-import", s.authed(s.pimportRoute(s.listImports)))
	mux.HandleFunc("POST /api/playlist-import", s.authed(s.pimportRoute(s.createImport)))
	mux.HandleFunc("GET /api/playlist-import/{id}", s.authed(s.pimportRoute(s.getImport)))
	mux.HandleFunc("GET /api/playlist-import/gaps/{id}", s.authed(s.pimportRoute(s.importGaps)))
	mux.HandleFunc("GET /api/playlist-import/gaps/{id}/{position}/candidates", s.authed(s.pimportRoute(s.gapCandidates)))
	mux.HandleFunc("PUT /api/playlist-import/gaps/{id}/{position}", s.authed(s.pimportRoute(s.chooseGap)))
	mux.HandleFunc("PATCH /api/playlist-import/{id}", s.authed(s.pimportRoute(s.updateImport)))
	mux.HandleFunc("DELETE /api/playlist-import/{id}", s.authed(s.pimportRoute(s.detachImport)))
	mux.HandleFunc("POST /api/playlist-import/{id}/sync", s.authed(s.pimportRoute(s.syncImport)))
	mux.HandleFunc("POST /api/playlist-import/{id}/search", s.authed(s.pimportRoute(s.searchImportAgain)))
}

// pimportRoute answers 404 when the server has no playlist import.
func (s *Server) pimportRoute(next http.HandlerFunc) http.HandlerFunc {
	return optional(s.pimport != nil && s.playlists != nil, next)
}

// importFail maps the errors of the playlist import to HTTP responses. The
// codes are stable and meant for the UI to pick a message.
//
//	unsupported_url      400  the text is no link of a known service
//	invalid_file         400  the upload is no playlist export
//	empty_playlist       422  the playlist has no songs
//	playlist_not_found   404  the playlist doesn't exist or is not public
//	rate_limited         429  the service turns us away for the moment
//	provider_unreachable 502  the service doesn't answer or answers nonsense
//	account_required     409  the source (Liked Songs) needs the person's connected account
//	sync_unsupported     400  the import has no source that can be read again (a file)
//	file_too_large       413  the upload is larger than the limit (2 MB for a CSV, 200 MB for an export)
//	profile_private      403  the Deezer profile shows nothing to others
//	profile_not_found    404  there is no such profile
//	search_unsupported   404  there is no such service or it can't be searched
func (s *Server) importFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, playlistimport.ErrUnsupported):
		writeCode(w, http.StatusBadRequest, "unsupported_url", "this is not a link to a playlist of a supported service")
	case errors.Is(err, playlistimport.ErrBadFile):
		writeCode(w, http.StatusBadRequest, "invalid_file", err.Error())
	case errors.Is(err, playlistimport.ErrEmpty):
		writeCode(w, http.StatusUnprocessableEntity, "empty_playlist", "the playlist has no songs")
	case errors.Is(err, playlistimport.ErrNotFound):
		writeCode(w, http.StatusNotFound, "playlist_not_found", "the playlist was not found or is not public")
	case errors.Is(err, playlistimport.ErrRateLimited):
		w.Header().Set("Retry-After", "60")
		writeCode(w, http.StatusTooManyRequests, "rate_limited", "the service is rate limiting us, try again later")
	case errors.Is(err, playlistimport.ErrUnreachable):
		s.log.Warn("playlist import: service not reachable", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeCode(w, http.StatusBadGateway, "provider_unreachable", "the service could not be reached")
	case errors.Is(err, playlistimport.ErrNeedsAccount):
		writeCode(w, http.StatusConflict, "account_required", "this needs your connected account (Settings, Spotify)")
	case errors.Is(err, playlistimport.ErrProfilePrivate):
		writeCode(w, http.StatusForbidden, "profile_private", "the profile shows no playlists or favorites: it is probably private")
	case errors.Is(err, playlistimport.ErrProfileNotFound):
		writeCode(w, http.StatusNotFound, "profile_not_found", "there is no such profile")
	case errors.Is(err, playlistimport.ErrTooLarge):
		writeCode(w, http.StatusRequestEntityTooLarge, "file_too_large", err.Error())
	case errors.Is(err, playlistimport.ErrNoSearch):
		writeCode(w, http.StatusNotFound, "search_unsupported", "this service can't be searched")
	case errors.Is(err, playlistimport.ErrNoSync):
		writeCode(w, http.StatusBadRequest, "sync_unsupported", "this import has no source that can be read again")
	case errors.Is(err, playlistimport.ErrOffline):
		writeCode(w, http.StatusServiceUnavailable, "offline", "online lookups are switched off")
	case errors.Is(err, playlistimport.ErrMBBusy):
		writeCode(w, http.StatusServiceUnavailable, "musicbrainz_busy", "musicbrainz is busy, try again later")
	case errors.Is(err, playlistimport.ErrLookupFailed):
		writeCode(w, http.StatusBadGateway, "lookup_failed", "the lookup at musicbrainz failed")
	case errors.Is(err, playlistimport.ErrNotEditable):
		writeCode(w, http.StatusConflict, "not_editable", err.Error())
	case errors.Is(err, playlistimport.ErrRecordingNotFound):
		writeCode(w, http.StatusNotFound, "recording_not_found", err.Error())
	case errors.Is(err, playlistimport.ErrGroupMismatch):
		writeCode(w, http.StatusUnprocessableEntity, "release_group_mismatch", err.Error())
	case errors.Is(err, playlists.ErrTooLong), errors.Is(err, playlists.ErrTooMany), errors.Is(err, playlists.ErrNameTooLong), errors.Is(err, playlists.ErrNameMissing):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.fail(w, r, err)
	}
}

// importProviders lists the services playlists can be imported from.
//
//	GET /api/playlist-import/providers →
//	  {"items": [{"id": "spotify", "name": "Spotify", "example": "https://open.spotify.com/playlist/...", "file": false,
//	              "library": "account", "search": "account"}, ...],
//	   "canFetch": true, "online": true}
//
// canFetch: albums of missing songs are loaded automatically for this person (no
// request limits and downloads set up). online: MusicBrainz lookups are on;
// without them songs that are not in the library can't be traced to an album.
// search: "ready" (playlists can be searched there), "account" (only with a
// connected account, which this person has not) or "" (no search).
func (s *Server) importProviders(w http.ResponseWriter, r *http.Request) {
	type item struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Example string `json:"example"`
		File    bool   `json:"file"`
		// Library: the provider can list the person's own favorites and playlists, how: account, profile or archive.
		Library string `json:"library"`
		Search  string `json:"search"`
	}
	items := []item{}
	for _, p := range s.pimport.Registry().All() {
		it := item{ID: p.ID(), Name: p.Name(), Example: p.Example(), File: p.ID() == "file"}
		if l, ok := p.(playlistimport.LibraryLister); ok {
			it.Library = l.LibraryMode()
		}
		it.Search = s.pimport.SearchState(r.Context(), currentUser(r).ID, p)
		items = append(items, it)
	}
	can := false
	if s.acq != nil {
		var err error
		if can, err = s.acq.CanFetch(r.Context(), currentUser(r).ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items, "canFetch": can, "online": s.pimport.Online()})
}

// searchImport searches the playlists of one service. Each service is asked
// by its own request, so that a slow one holds up nothing.
//
//	GET /api/playlist-import/search/{provider}?q=... →
//	  {"items": [{"provider", "providerName", "ref", "name", "owner", "imageUrl", "url", "trackCount", "playlistId"}]}
//
// trackCount 0 and owner "" mean unknown; playlistId is the person's playlist
// of an earlier import of the list, else 0; url is what preview and import take.
func (s *Server) searchImport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if utf8.RuneCountInString(q) > maxSearchQuery {
		writeError(w, http.StatusBadRequest, "query too long")
		return
	}
	items, err := s.pimport.Search(r.Context(), currentUser(r).ID, r.PathValue("provider"), q)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// importPreview reads a link without importing it.
//
//	POST /api/playlist-import/preview {"url": "..."} →
//	  {"provider": "deezer", "providerName": "Deezer", "name": "...", "description": "...", "imageUrl": "...",
//	   "url": "...", "trackCount": 42, "truncated": false}
func (s *Server) importPreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	pv, err := s.pimport.Preview(r.Context(), currentUser(r).ID, body.URL)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, pv)
}

// listImports returns the person's imports, newest first.
//
//	GET /api/playlist-import → {"items": [import, ...]}
func (s *Server) listImports(w http.ResponseWriter, r *http.Request) {
	items, err := s.pimport.List(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// maxImportFile is the largest CSV upload, with room for the form around it.
const maxImportFile = playlistimport.MaxFileSize + 64<<10

// importOptions reads the switches from a JSON body; both spellings (camelCase
// and snake_case) are accepted.
type importBody struct {
	URL               string `json:"url"`
	Provider          string `json:"provider"`
	Ref               string `json:"ref"`
	Name              string `json:"name"`
	Sync              bool   `json:"sync"`
	FetchMissing      *bool  `json:"fetchMissing"`
	FetchMissingSnake *bool  `json:"fetch_missing"`
	// LikeSongs likes the matched songs; AlsoPlaylist (default true) makes a playlist as well, false with LikeSongs only likes.
	LikeSongs    bool  `json:"likeSongs"`
	AlsoPlaylist *bool `json:"alsoPlaylist"`
	// Favorites corrects whether the list counts as the person's favorites.
	Favorites *bool `json:"favorites"`
}

func (b importBody) options() playlistimport.CreateOptions {
	fetch := true // default on
	if b.FetchMissing != nil {
		fetch = *b.FetchMissing
	} else if b.FetchMissingSnake != nil {
		fetch = *b.FetchMissingSnake
	}
	return playlistimport.CreateOptions{
		Name: strings.TrimSpace(b.Name), Sync: b.Sync, FetchMissing: fetch,
		LikeSongs: b.LikeSongs, NoPlaylist: b.LikeSongs && b.AlsoPlaylist != nil && !*b.AlsoPlaylist, Favorites: b.Favorites,
	}
}

// createImport imports a playlist: from a link (JSON) or an uploaded CSV
// (multipart/form-data with the part "file" and the optional fields "name",
// "sync", "fetchMissing"). The playlist exists when it answers; songs the
// library lacks are looked up in the background.
//
//	POST /api/playlist-import {"provider": "spotify", "ref": "<playlist id or me:liked>", ...} imports by reference
//	  (the lists of GET /api/spotify/playlists), else
//	POST /api/playlist-import {"url": "...", "name": "optional", "sync": false, "fetchMissing": true}
//	→ 201 {"import": {...}, "playlistId": 12}
//
// "likeSongs": true likes the matched songs for the person (also those that arrive later; never unliked
// again), "alsoPlaylist": false then makes no playlist (playlistId is 0). "favorites" corrects whether the
// list counts as the person's favorites. A list of an uploaded export that was imported before gets only the new songs.
func (s *Server) createImport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var imp playlistimport.Import
	var err error
	if mt == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, maxImportFile)
		mr, merr := r.MultipartReader()
		if merr != nil {
			writeCode(w, http.StatusBadRequest, "invalid_file", "invalid upload")
			return
		}
		b := importBody{}
		var data []byte
		var filename string
		for {
			part, perr := mr.NextPart()
			if errors.Is(perr, io.EOF) {
				break
			}
			if perr != nil {
				s.uploadFail(w, perr)
				return
			}
			switch part.FormName() {
			case "file":
				filename = part.FileName()
				if data, perr = io.ReadAll(io.LimitReader(part, playlistimport.MaxFileSize+1)); perr != nil {
					s.uploadFail(w, perr)
					return
				}
			case "name":
				v, _ := io.ReadAll(io.LimitReader(part, 1024))
				b.Name = string(v)
			case "sync":
				v, _ := io.ReadAll(io.LimitReader(part, 16))
				b.Sync, _ = strconv.ParseBool(strings.TrimSpace(string(v)))
			case "fetchMissing", "fetch_missing":
				v, _ := io.ReadAll(io.LimitReader(part, 16))
				f, perr := strconv.ParseBool(strings.TrimSpace(string(v)))
				if perr == nil {
					b.FetchMissing = &f
				}
			}
		}
		if data == nil {
			writeCode(w, http.StatusBadRequest, "invalid_file", "the part \"file\" is missing")
			return
		}
		if len(data) > playlistimport.MaxFileSize {
			writeCode(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than 2 MB")
			return
		}
		imp, err = s.pimport.CreateFromFile(r.Context(), u.ID, bytes.NewReader(data), filename, b.options())
	} else {
		var b importBody
		if !readJSON(w, r, &b) {
			return
		}
		if b.Ref != "" {
			imp, err = s.pimport.CreateFromRef(r.Context(), u.ID, b.Provider, b.Ref, b.options())
		} else {
			imp, err = s.pimport.Create(r.Context(), u.ID, b.URL, b.options())
		}
	}
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"import": imp, "playlistId": imp.PlaylistID})
}

func (s *Server) uploadFail(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeCode(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than 2 MB")
		return
	}
	writeCode(w, http.StatusBadRequest, "invalid_file", "invalid upload")
}

// getImport returns an import with a page of its source list.
//
//	GET /api/playlist-import/{id}?status=&limit=200&offset=0 →
//	  {"import": {...}, "tracks": {"items": [track, ...], "total": 120}}
//
// status filters the tracks: pending, matched, missing, queued, not_found,
// removed; several can be joined with commas. limit is at most 1000.
func (s *Server) getImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	u := currentUser(r)
	imp, err := s.pimport.Get(r.Context(), u.ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	page, err := s.pimport.Tracks(r.Context(), u.ID, id, r.URL.Query().Get("status"), queryInt(r, "limit"), queryInt(r, "offset"))
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"import": imp, "tracks": page})
}

// importGaps lists the songs of the source list that are not in the playlist
// (yet), in source order, with their state and the songs they sit between.
//
//	GET /api/playlist-import/gaps/{id} → {"items": [gap, ...], "total": 12}
//
// A gap: position, title, artists, album, durationMs, explicit, status (of the
// row), state (matching, missing, requested, wanted, searching, downloading,
// importing, failed, not_found), progress (downloading only), releaseGroup,
// afterSong and beforeSong (ids of the neighbours in the playlist, or null).
func (s *Server) importGaps(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	page, err := s.pimport.Gaps(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// gapPosition reads the id and the position of a gap from the path.
func gapPosition(w http.ResponseWriter, r *http.Request) (int64, int, bool) {
	id, ok := pathID(r)
	pos, err := strconv.Atoi(r.PathValue("position"))
	if !ok || err != nil || pos < 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return 0, 0, false
	}
	return id, pos, true
}

// gapCandidates searches for what a song of the source list may be, for
// the manual search at a gap: songs of the library and MusicBrainz recordings
// with the albums they are on. q empty takes the first artist and the title.
//
//	GET /api/playlist-import/gaps/{id}/{position}/candidates?q=... →
//	  {"query": "...", "current": {mbid, title, artist, type, year, status} | null,
//	   "library": [{songId, title, artist, album, albumId, durationMs, hasCover, coverRev}],
//	   "musicbrainz": [{mbid, title, artist, lengthMs, groups: [{mbid, title, artist, primaryType,
//	      secondaryTypes, year, explicit, clean, status (none|library|wanted|requested), albumId, current}]}]}
//
// Errors: 404 (not the person's import), 503 "offline" or "musicbrainz_busy", 502 "lookup_failed".
func (s *Server) gapCandidates(w http.ResponseWriter, r *http.Request) {
	id, pos, ok := gapPosition(w, r)
	if !ok {
		return
	}
	res, err := s.pimport.Candidates(httppace.Interactive(r.Context()), currentUser(r).ID, id, pos, r.URL.Query().Get("q"))
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, res)
}

// chooseGap assigns a song of the source list to a song of the library, or to
// a MusicBrainz recording and one of its albums. The album data come from
// MusicBrainz, not from the client.
//
//	PUT /api/playlist-import/gaps/{id}/{position}  {"songId": 12}
//	                                         or    {"recordingMbid": "...", "releaseGroupMbid": "..."}
//	→ 204; 409 "not_editable" for a song that is in the playlist, 422 "release_group_mismatch"
func (s *Server) chooseGap(w http.ResponseWriter, r *http.Request) {
	id, pos, ok := gapPosition(w, r)
	if !ok {
		return
	}
	var body struct {
		SongID           int64  `json:"songId"`
		RecordingMBID    string `json:"recordingMbid"`
		ReleaseGroupMBID string `json:"releaseGroupMbid"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	c := playlistimport.Choice{SongID: body.SongID, RecordingMBID: body.RecordingMBID, ReleaseGroupMBID: body.ReleaseGroupMBID}
	if (c.SongID > 0) == (c.RecordingMBID != "" || c.ReleaseGroupMBID != "") || c.SongID < 0 {
		writeError(w, http.StatusBadRequest, "give either songId or recordingMbid and releaseGroupMbid")
		return
	}
	if err := s.pimport.Choose(r.Context(), currentUser(r).ID, id, pos, c); err != nil {
		s.importFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// playlistImportOf returns the import of a playlist of the person, 404 if the playlist wasn't imported.
//
//	GET /api/playlists/{id}/import → the import (same shape as "import" above)
func (s *Server) playlistImportOf(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	imp, err := s.pimport.ForPlaylist(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, imp)
}

// updateImport changes the switches.
//
//	PATCH /api/playlist-import/{id} {"sync"?: bool, "fetchMissing"?: bool} → the import
func (s *Server) updateImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body struct {
		Sync              *bool `json:"sync"`
		FetchMissing      *bool `json:"fetchMissing"`
		FetchMissingSnake *bool `json:"fetch_missing"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	fetch := body.FetchMissing
	if fetch == nil {
		fetch = body.FetchMissingSnake
	}
	u := currentUser(r)
	if err := s.pimport.Update(r.Context(), u.ID, id, body.Sync, fetch); err != nil {
		s.importFail(w, r, err)
		return
	}
	imp, err := s.pimport.Get(r.Context(), u.ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, imp)
}

// syncImport reads the source again now ("Jetzt abgleichen"): new songs are
// appended. It answers at once (202); the work is in the background, the
// import's "working" is true until it is done.
//
//	POST /api/playlist-import/{id}/sync → 202 the import
func (s *Server) syncImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	u := currentUser(r)
	if err := s.pimport.RequestSync(r.Context(), u.ID, id); err != nil {
		s.importFail(w, r, err)
		return
	}
	imp, err := s.pimport.Get(r.Context(), u.ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(imp)
}

// searchImportAgain searches once more for every song that isn't there yet:
// songs not found are looked up again and, for people who may, missing albums
// are loaded and failed ones tried again. It answers at once (202); the work is
// in the background.
//
//	POST /api/playlist-import/{id}/search → 202 the import
func (s *Server) searchImportAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	u := currentUser(r)
	if err := s.pimport.SearchAgain(r.Context(), u.ID, id); err != nil {
		s.importFail(w, r, err)
		return
	}
	imp, err := s.pimport.Get(r.Context(), u.ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(imp)
}

// detachImport forgets the source of a playlist; the playlist and its songs stay.
//
//	DELETE /api/playlist-import/{id} → 204
func (s *Server) detachImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.pimport.Detach(r.Context(), currentUser(r).ID, id); err != nil {
		if errors.Is(err, library.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// libraryProvider reads the provider id of the route.
func libraryProvider(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("provider")
	if id == "" || len(id) > 32 {
		writeError(w, http.StatusNotFound, "not found")
		return "", false
	}
	return id, true
}

// importLibrary lists a person's own favorites and playlists at a service.
//
//	GET /api/playlist-import/library/{provider} →
//	  {"provider", "mode": "account"|"profile"|"archive", "connected": bool, "account": "name", "imageUrl", "uploadedAt",
//	   "sources": [{"ref", "kind": "favorites"|"playlist"|"library", "name", "imageUrl", "url", "trackCount",
//	                "importable", "updatable", "imported", "importId", "playlistId"}],
//	   "skipped": ["file names that were not recognised"], "skippedCount", "truncated"}
//
// Not connected (no account, no profile, nothing uploaded): connected false and no sources. Errors:
// profile_private, profile_not_found, rate_limited, provider_unreachable.
func (s *Server) importLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryProvider(w, r)
	if !ok {
		return
	}
	lib, err := s.pimport.Library(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, lib)
}

// setImportProfile remembers the public profile of the person at a service (Deezer) by its link.
//
//	PUT /api/playlist-import/library/{provider} {"link": "https://www.deezer.com/en/profile/123"} → the library (like GET)
func (s *Server) setImportProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryProvider(w, r)
	if !ok {
		return
	}
	var body struct {
		Link string `json:"link"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	lib, err := s.pimport.SetProfile(r.Context(), currentUser(r).ID, id, strings.TrimSpace(body.Link))
	if err != nil {
		s.importFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, lib)
}

// forgetImportLibrary removes the remembered profile or the uploaded export; imports made from it stay.
//
//	DELETE /api/playlist-import/library/{provider} → 204
func (s *Server) forgetImportLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryProvider(w, r)
	if !ok {
		return
	}
	if err := s.pimport.ForgetLibrary(r.Context(), currentUser(r).ID, id); err != nil {
		s.importFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// uploadImportLibrary reads an export of a service (YouTube Music: a Google Takeout ZIP, or single CSV
// files) and lists what it holds. The upload is streamed to a temporary file (limit: the server's
// archive size, 200 MB by default), read in memory entry by entry with caps, and deleted.
//
//	POST /api/playlist-import/library/{provider}/upload multipart/form-data with "file" → the library (like GET)
func (s *Server) uploadImportLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryProvider(w, r)
	if !ok {
		return
	}
	limit := s.pimport.MaxArchive()
	r.Body = http.MaxBytesReader(w, r.Body, limit+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		writeCode(w, http.StatusBadRequest, "invalid_file", "invalid upload")
		return
	}
	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			writeCode(w, http.StatusBadRequest, "invalid_file", "the part \"file\" is missing")
			return
		}
		if perr != nil {
			s.uploadFail(w, perr)
			return
		}
		if part.FormName() != "file" {
			continue
		}
		tmp, terr := os.CreateTemp("", "fjolka-upload-*")
		if terr != nil {
			s.fail(w, r, terr)
			return
		}
		defer os.Remove(tmp.Name()) //nolint:errcheck // a temporary file
		defer tmp.Close()
		n, cerr := io.Copy(tmp, io.LimitReader(part, limit+1))
		if cerr != nil {
			s.uploadFail(w, cerr)
			return
		}
		if n > limit {
			writeCode(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than the limit")
			return
		}
		lib, err := s.pimport.Upload(r.Context(), currentUser(r).ID, id, tmp, n, part.FileName())
		if err != nil {
			s.importFail(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, lib)
		return
	}
}
