package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/playlists"
)

// pimportRoute answers 404 when the server has no playlist import.
func (s *Server) pimportRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.pimport == nil || s.playlists == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		next(w, r)
	}
}

// writeImportError answers with {"error": message, "code": code}. The codes are
// stable and meant for the UI to pick a message.
func writeImportError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code})
}

// importFail maps the errors of the playlist import to HTTP responses.
//
//	unsupported_url      400  the text is no link of a known service
//	invalid_file         400  the upload is no playlist export
//	empty_playlist       422  the playlist has no songs
//	playlist_not_found   404  the playlist doesn't exist or is not public
//	rate_limited         429  the service turns us away for the moment
//	provider_unreachable 502  the service doesn't answer or answers nonsense
//	account_required     409  the source (Liked Songs) needs the person's connected account
//	sync_unsupported     400  the import has no source that can be read again (a file)
//	file_too_large       413  the upload is larger than 2 MB
func (s *Server) importFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, playlistimport.ErrUnsupported):
		writeImportError(w, http.StatusBadRequest, "unsupported_url", "this is not a link to a playlist of a supported service")
	case errors.Is(err, playlistimport.ErrBadFile):
		writeImportError(w, http.StatusBadRequest, "invalid_file", err.Error())
	case errors.Is(err, playlistimport.ErrEmpty):
		writeImportError(w, http.StatusUnprocessableEntity, "empty_playlist", "the playlist has no songs")
	case errors.Is(err, playlistimport.ErrNotFound):
		writeImportError(w, http.StatusNotFound, "playlist_not_found", "the playlist was not found or is not public")
	case errors.Is(err, playlistimport.ErrRateLimited):
		w.Header().Set("Retry-After", "60")
		writeImportError(w, http.StatusTooManyRequests, "rate_limited", "the service is rate limiting us, try again later")
	case errors.Is(err, playlistimport.ErrUnreachable):
		s.log.Warn("playlist import: service not reachable", "path", logsafe.Clean(r.URL.Path), "err", logsafe.Err(err))
		writeImportError(w, http.StatusBadGateway, "provider_unreachable", "the service could not be reached")
	case errors.Is(err, playlistimport.ErrNeedsAccount):
		writeImportError(w, http.StatusConflict, "account_required", "this needs your connected account (Settings, Spotify)")
	case errors.Is(err, playlistimport.ErrNoSync):
		writeImportError(w, http.StatusBadRequest, "sync_unsupported", "this import has no source that can be read again")
	case errors.Is(err, playlists.ErrTooLong), errors.Is(err, playlists.ErrTooMany), errors.Is(err, playlists.ErrNameTooLong), errors.Is(err, playlists.ErrNameMissing):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.fail(w, r, err)
	}
}

// importProviders lists the services playlists can be imported from.
//
//	GET /api/playlist-import/providers →
//	  {"items": [{"id": "spotify", "name": "Spotify", "example": "https://open.spotify.com/playlist/...", "file": false}, ...],
//	   "canFetch": true, "online": true}
//
// canFetch: albums of missing songs are loaded automatically for this person (no
// request limits and downloads set up). online: MusicBrainz lookups are on;
// without them songs that are not in the library can't be traced to an album.
func (s *Server) importProviders(w http.ResponseWriter, r *http.Request) {
	type item struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Example string `json:"example"`
		File    bool   `json:"file"`
	}
	items := []item{}
	for _, p := range s.pimport.Registry().All() {
		items = append(items, item{ID: p.ID(), Name: p.Name(), Example: p.Example(), File: p.ID() == "file"})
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
}

func (b importBody) options() playlistimport.CreateOptions {
	fetch := true // default on
	if b.FetchMissing != nil {
		fetch = *b.FetchMissing
	} else if b.FetchMissingSnake != nil {
		fetch = *b.FetchMissingSnake
	}
	return playlistimport.CreateOptions{Name: strings.TrimSpace(b.Name), Sync: b.Sync, FetchMissing: fetch}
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
func (s *Server) createImport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var imp playlistimport.Import
	var err error
	if mt == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, maxImportFile)
		mr, merr := r.MultipartReader()
		if merr != nil {
			writeImportError(w, http.StatusBadRequest, "invalid_file", "invalid upload")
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
			writeImportError(w, http.StatusBadRequest, "invalid_file", "the part \"file\" is missing")
			return
		}
		if len(data) > playlistimport.MaxFileSize {
			writeImportError(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than 2 MB")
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
		writeImportError(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than 2 MB")
		return
	}
	writeImportError(w, http.StatusBadRequest, "invalid_file", "invalid upload")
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
