package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/httppace"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// acquisitionRoutes registers the routes of this file.
func (s *Server) acquisitionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/artists/{id}/missing", s.authed(s.acqRoute(s.missingAlbums)))
	mux.HandleFunc("GET /api/acquisition/info", s.authed(s.acqRoute(s.acquisitionInfo)))
	mux.HandleFunc("GET /api/acquisition/search", s.authed(s.acqRoute(s.acquisitionSearch)))
	mux.HandleFunc("GET /api/acquisition/resolve", s.authed(s.acqRoute(s.acquisitionResolve)))
	mux.HandleFunc("GET /api/acquisition/artists/{mbid}", s.authed(s.acqRoute(s.acquisitionArtist)))
	mux.HandleFunc("GET /api/acquisition/counts", s.authed(s.acqRoute(s.acquisitionCounts)))
	mux.HandleFunc("GET /api/acquisition/skipped-eps", s.admin(s.acqRoute(s.skippedEPs)))
	mux.HandleFunc("POST /api/acquisition/skipped-eps/{mbid}/load", s.admin(s.acqRoute(s.loadSkippedEP)))
	mux.HandleFunc("GET /api/requests", s.authed(s.acqRoute(s.listRequests)))
	mux.HandleFunc("POST /api/requests", s.authed(s.acqRoute(s.createRequest)))
	mux.HandleFunc("DELETE /api/requests", s.authed(s.acqRoute(s.removeDoneRequests)))
	mux.HandleFunc("DELETE /api/requests/{id}", s.authed(s.acqRoute(s.removeRequest)))
	mux.HandleFunc("GET /api/monitored", s.authed(s.acqRoute(s.monitoredArtists)))
	mux.HandleFunc("GET /api/wanted", s.authed(s.acqRoute(s.wantedAlbums)))
	mux.HandleFunc("POST /api/requests/{id}/approve", s.admin(s.acqRoute(s.decideRequest(true))))
	mux.HandleFunc("POST /api/requests/{id}/reject", s.admin(s.acqRoute(s.decideRequest(false))))
	mux.HandleFunc("PATCH /api/monitored/{mbid}", s.admin(s.acqRoute(s.setMonitored)))
	mux.HandleFunc("DELETE /api/monitored/{mbid}", s.admin(s.acqRoute(s.removeMonitored)))
	mux.HandleFunc("DELETE /api/wanted/{mbid}", s.admin(s.acqRoute(s.removeWanted)))
	mux.HandleFunc("GET /api/settings/requests", s.admin(s.acqRoute(s.requestSettings)))
	mux.HandleFunc("PUT /api/settings/requests", s.admin(s.acqRoute(s.setRequestSettings)))
	mux.HandleFunc("GET /api/settings/requests/users", s.admin(s.acqRoute(s.requestUserOverrides)))
	mux.HandleFunc("PUT /api/settings/requests/users/{id}", s.admin(s.acqRoute(s.setRequestUserOverride)))
}

// acquisitionCounts are the numbers for the badges and tabs of the wishes page.
//
//	GET /api/acquisition/counts → {"pending", "blocked", "wanted", "failed", "downloads", "active", "monitored", "releases", "arrivals"}
func (s *Server) acquisitionCounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	c, err := s.acq.Counts(r.Context(), u.ID, u.IsAdmin())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, c)
}

// acqFail maps errors of the acquisition service to HTTP answers.
func (s *Server) acqFail(w http.ResponseWriter, r *http.Request, err error) {
	var qe *acquisition.QuotaError
	switch {
	case errors.As(err, &qe):
		writeCodeExtra(w, http.StatusTooManyRequests, "quota_exceeded", err.Error(),
			map[string]any{"limit": qe.Limit, "used": qe.Used, "resetsAt": qe.ResetsAt})
	case errors.Is(err, acquisition.ErrOffline):
		writeCode(w, http.StatusServiceUnavailable, "offline", err.Error())
	case errors.Is(err, acquisition.ErrDeezerOff):
		writeCode(w, http.StatusServiceUnavailable, "deezer_off", err.Error())
	case errors.Is(err, acquisition.ErrUnavailable), errors.Is(err, acquisition.ErrDeezerUnavailable):
		writeCode(w, http.StatusBadGateway, "unavailable", err.Error())
	case errors.Is(err, acquisition.ErrNotFound):
		writeCode(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, acquisition.ErrBadID), errors.Is(err, acquisition.ErrBadKind), errors.Is(err, acquisition.ErrBadSettings),
		errors.Is(err, acquisition.ErrBadCursor), errors.Is(err, acquisition.ErrBadFilter):
		writeCode(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, acquisition.ErrInLibrary):
		writeCode(w, http.StatusConflict, "already_in_library", err.Error())
	case errors.Is(err, acquisition.ErrWanted):
		writeCode(w, http.StatusConflict, "already_wanted", err.Error())
	case errors.Is(err, acquisition.ErrRequested):
		writeCode(w, http.StatusConflict, "already_requested", err.Error())
	case errors.Is(err, acquisition.ErrMonitored):
		writeCode(w, http.StatusConflict, "already_monitored", err.Error())
	case errors.Is(err, acquisition.ErrNotPending):
		writeCode(w, http.StatusConflict, "not_pending", err.Error())
	case errors.Is(err, acquisition.ErrNotConfigured):
		writeCode(w, http.StatusConflict, "not_configured", err.Error())
	case errors.Is(err, acquisition.ErrNoClient):
		writeCode(w, http.StatusConflict, "no_client", err.Error())
	case errors.Is(err, acquisition.ErrExpired):
		writeCode(w, http.StatusConflict, "expired", err.Error())
	case errors.Is(err, acquisition.ErrActiveDownload):
		writeCode(w, http.StatusConflict, "download_active", err.Error())
	case errors.Is(err, acquisition.ErrNotBlocked):
		writeCode(w, http.StatusConflict, "not_blocked", err.Error())
	case errors.Is(err, acquisition.ErrNotBelowCutoff):
		writeCode(w, http.StatusConflict, "not_below_cutoff", err.Error())
	case errors.Is(err, acquisition.ErrUnknownQuality):
		writeCode(w, http.StatusConflict, "unknown_quality", err.Error())
	case errors.Is(err, acquisition.ErrNoMBID):
		writeCode(w, http.StatusConflict, "no_mbid", err.Error())
	case errors.Is(err, acquisition.ErrNotCancellable):
		writeCode(w, http.StatusConflict, "not_cancellable", err.Error())
	case errors.Is(err, acquisition.ErrDuplicateName):
		writeCode(w, http.StatusConflict, "name_taken", err.Error())
	case errors.Is(err, acquisition.ErrDefaultProfile):
		writeCode(w, http.StatusConflict, "default_profile", err.Error())
	case errors.As(err, new(acquisition.ErrOutsideDownloads)):
		var od acquisition.ErrOutsideDownloads
		errors.As(err, &od)
		writeCodeExtra(w, http.StatusBadRequest, "outside_downloads", err.Error(), map[string]any{"dirs": od.Dirs})
	case errors.Is(err, acquisition.ErrSecretRequired):
		writeCode(w, http.StatusBadRequest, "secret_required", err.Error())
	case errors.Is(err, acquisition.ErrNoKey):
		writeCode(w, http.StatusServiceUnavailable, "no_secret_key", err.Error())
	default:
		var bi acquisition.ErrBadImportSettings
		var bp acquisition.ErrBadProfile
		var bc acquisition.ErrBadConfig
		var up *acquisition.UpstreamError
		switch {
		case errors.As(err, &bi):
			writeCode(w, http.StatusBadRequest, "bad_request", bi.Error())
			return
		case errors.As(err, &bp):
			writeCode(w, http.StatusBadRequest, "bad_request", bp.Error())
			return
		case errors.As(err, &bc):
			writeCode(w, http.StatusBadRequest, "bad_request", bc.Error())
			return
		case errors.As(err, &up):
			// The message comes from the clients, which keep URLs and keys out of it.
			s.log.Warn("indexer or download client failed", "err", logsafe.Err(err))
			writeCode(w, http.StatusBadGateway, "upstream", up.Error())
			return
		}
		s.fail(w, r, err)
	}
}

func actor(r *http.Request) acquisition.Actor {
	u := currentUser(r)
	return acquisition.Actor{ID: u.ID, Admin: u.IsAdmin()}
}

// acqRoute wraps a handler so it answers 404 when there is no acquisition service.
func (s *Server) acqRoute(next http.HandlerFunc) http.HandlerFunc {
	return optional(s.acq != nil, next)
}

// acquisitionInfo tells what request buttons may do for the person.
//
//	GET /api/acquisition/info
func (s *Server) acquisitionInfo(w http.ResponseWriter, r *http.Request) {
	in, err := s.acq.Info(r.Context(), actor(r))
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, in)
}

// acquisitionSearch searches MusicBrainz (or with source=deezer Deezer) for
// artists and albums, and with songs=1 for songs too. With type (artists,
// albums, tracks) only that kind is searched, albums and songs by their title
// only unless broad=1.
//
//	GET /api/acquisition/search?q=&limit=&songs=1&type=&broad=1&source=
func (s *Server) acquisitionSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		writeError(w, http.StatusBadRequest, "query too long")
		return
	}
	limit := queryInt(r, "limit")
	if limit == 0 {
		limit = 8
	}
	kind := r.URL.Query().Get("type")
	switch kind {
	case "", library.SearchArtists, library.SearchAlbums, library.SearchTracks:
	default:
		writeError(w, http.StatusBadRequest, "unknown type")
		return
	}
	source := r.URL.Query().Get("source")
	switch source {
	case "", acquisition.SourceMusicBrainz, acquisition.SourceDeezer:
	default:
		writeError(w, http.StatusBadRequest, "unknown source")
		return
	}
	res, err := s.acq.Search(httppace.Interactive(r.Context()), q, acquisition.SearchOptions{
		Limit: limit, Songs: r.URL.Query().Get("songs") == "1", Kind: kind, Broad: r.URL.Query().Get("broad") == "1", Source: source,
	})
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, res)
}

// acquisitionResolve finds the MusicBrainz entry of a hit of another source.
//
//	GET /api/acquisition/resolve?kind=artist|album&artist=&title= → {"artist": {...}} or {"album": {...}}
func (s *Server) acquisitionResolve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, artist, title := q.Get("kind"), strings.TrimSpace(q.Get("artist")), strings.TrimSpace(q.Get("title"))
	if artist == "" || (kind == acquisition.KindAlbum && title == "") || len(artist) > 200 || len(title) > 200 {
		writeError(w, http.StatusBadRequest, "artist (and for albums title) required, at most 200 bytes each")
		return
	}
	res, err := s.acq.Resolve(httppace.Interactive(r.Context()), kind, artist, title)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, res)
}

// acquisitionArtist is the discography of a MusicBrainz artist. Admins can
// force a refresh with ?refresh=1.
//
//	GET /api/acquisition/artists/{mbid}
func (s *Server) acquisitionArtist(w http.ResponseWriter, r *http.Request) {
	d, err := s.acq.Discography(httppace.Interactive(r.Context()), r.PathValue("mbid"), acquisition.DiscographyOptions{
		Refresh: r.URL.Query().Get("refresh") == "1" && currentUser(r).IsAdmin(),
	})
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, d)
}

// missingAlbums lists what a library artist has released that the library
// lacks. It is a separate request, because MusicBrainz can be slow.
//
//	GET /api/artists/{id}/missing → {"available": false} without an MBID, else a discography
func (s *Server) missingAlbums(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	d, err := s.acq.Missing(httppace.Interactive(r.Context()), id)
	w.Header().Set("Cache-Control", "no-store")
	if errors.Is(err, acquisition.ErrNoMBID) {
		writeJSON(w, r, map[string]any{"available": false, "reason": "no_mbid"})
		return
	}
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, struct {
		Available bool `json:"available"`
		acquisition.Discography
	}{true, d})
}

// acquisitionCover serves the front cover of a release group from the Cover
// Art Archive, so browsers never contact it.
//
//	GET /api/acquisition/cover/{mbid}?size=250|500
func (s *Server) acquisitionCover(w http.ResponseWriter, r *http.Request) {
	data, typ, err := s.acq.Cover(r.Context(), r.PathValue("mbid"), queryInt(r, "size"))
	switch {
	case errors.Is(err, acquisition.ErrNoCover), errors.Is(err, acquisition.ErrOffline):
		w.Header().Set("Cache-Control", "private, max-age=600")
		writeError(w, http.StatusNotFound, "no cover")
		return
	case err != nil && errors.Is(err, acquisition.ErrBadID):
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	case err != nil:
		if r.Context().Err() == nil {
			s.log.Warn("cover lookup failed", "err", err)
			writeError(w, http.StatusBadGateway, "cover lookup failed")
		}
		return
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400, stale-while-revalidate=2592000")
	h.Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

// listRequests lists the person's own requests; admins can list everybody's
// with scope=all and filter by status.
//
//	GET /api/requests?scope=all&status=pending&limit=&cursor= → {"items": [...], "next": "<cursor>", "total": 0}
func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	q := r.URL.Query()
	o := acquisition.ListOptions{UserID: u.ID, Status: q.Get("status"), Limit: queryInt(r, "limit"), Cursor: q.Get("cursor")}
	if q.Get("scope") == "all" {
		if !u.IsAdmin() {
			writeError(w, http.StatusForbidden, "admin only")
			return
		}
		o.UserID = 0
	}
	switch o.Status {
	case "", acquisition.RequestPending, acquisition.RequestApproved, acquisition.RequestRejected, acquisition.RequestCancelled:
	default:
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	page, err := s.acq.RequestsPage(r.Context(), o)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// createRequest asks for an album or an artist.
//
//	POST /api/requests {"kind": "album"|"artist", "mbid": "<release group or artist MBID>", "past": bool}
//
// past is optional and only counts for artists: their older albums are wanted too.
func (s *Server) createRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind string `json:"kind"`
		MBID string `json:"mbid"`
		Past bool   `json:"past"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	req, err := s.acq.CreateRequest(httppace.Interactive(r.Context()), actor(r), strings.TrimSpace(body.Kind), strings.TrimSpace(body.MBID), body.Past)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(req)
}

// removeRequest takes a wish off the list: pending ones are withdrawn, decided
// ones are removed (see acquisition.Service.Remove). Members can remove their
// own wishes, admins anybody's.
//
//	DELETE /api/requests/{id}
func (s *Server) removeRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.Remove(r.Context(), actor(r), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeDoneRequests removes the person's finished wishes.
//
//	DELETE /api/requests?done=1  ->  {"removed": n}
func (s *Server) removeDoneRequests(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("done") != "1" {
		writeError(w, http.StatusBadRequest, "done=1 is required")
		return
	}
	n, err := s.acq.RemoveDone(r.Context(), currentUser(r).ID)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]int{"removed": n})
}

// decideRequest approves or rejects a pending request (admin).
//
//	POST /api/requests/{id}/approve|reject {"note": "..."}
func (s *Server) decideRequest(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		var body struct {
			Note string `json:"note"`
		}
		if r.ContentLength != 0 {
			if !readBody(w, r, &body, bodyRule{limit: 4 << 10, invalid: "invalid request body"}) {
				return
			}
		}
		req, err := s.acq.Decide(r.Context(), currentUser(r).ID, id, approve, body.Note)
		if err != nil {
			s.acqFail(w, r, err)
			return
		}
		writeJSON(w, r, req)
	}
}

// monitoredArtists lists the monitored artists.
//
//	GET /api/monitored?limit=&cursor= → {"items": [...], "next": "<cursor>", "total": 0}
//
// Without a limit all of them are listed.
func (s *Server) monitoredArtists(w http.ResponseWriter, r *http.Request) {
	page, err := s.acq.MonitoredPage(r.Context(), queryInt(r, "limit"), r.URL.Query().Get("cursor"))
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// setMonitored switches the watching for new releases and the loading of older
// albums (admin). Both fields are optional, at least one is required.
//
//	PATCH /api/monitored/{mbid} {"monitorNew": bool, "monitorPast": bool}
func (s *Server) setMonitored(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MonitorNew  *bool `json:"monitorNew"`
		MonitorPast *bool `json:"monitorPast"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || (body.MonitorNew == nil && body.MonitorPast == nil) {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.MonitorNew != nil {
		if err := s.acq.SetMonitorNew(r.Context(), r.PathValue("mbid"), *body.MonitorNew); err != nil {
			s.acqFail(w, r, err)
			return
		}
	}
	if body.MonitorPast != nil {
		if err := s.acq.SetMonitorPast(r.Context(), r.PathValue("mbid"), *body.MonitorPast); err != nil {
			s.acqFail(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeMonitored stops monitoring an artist (admin); older albums that are
// still waiting leave the wanted list.
//
//	DELETE /api/monitored/{mbid}
func (s *Server) removeMonitored(w http.ResponseWriter, r *http.Request) {
	if err := s.acq.RemoveMonitored(r.Context(), r.PathValue("mbid")); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// wantedAlbums lists the wanted albums.
//
//	GET /api/wanted?filter=active|loading|searching|failed|done&mbids=a,b&limit=&cursor= → {"items": [...], "next": "<cursor>", "total": 0}
//
// Without a limit all of them are listed. "loading" and "searching" split
// "active" (see acquisition.WantedOptions); for admins albums with a blocked
// import are in neither. Only admins get the release title, indexer, client,
// size and error of a download.
func (s *Server) wantedAlbums(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o := acquisition.WantedOptions{Limit: queryInt(r, "limit"), Cursor: q.Get("cursor"), Filter: q.Get("filter"), Admin: currentUser(r).IsAdmin()}
	if ids := q.Get("mbids"); ids != "" {
		o.MBIDs = strings.Split(ids, ",")
		if len(o.MBIDs) > 200 {
			writeError(w, http.StatusBadRequest, "too many mbids")
			return
		}
	}
	page, err := s.acq.WantedPage(r.Context(), o)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// removeWanted drops an album from the wanted list (admin).
//
//	DELETE /api/wanted/{mbid}
func (s *Server) removeWanted(w http.ResponseWriter, r *http.Request) {
	if err := s.acq.RemoveWanted(r.Context(), r.PathValue("mbid")); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// skippedEPs lists the EPs that were not downloaded because their songs are on
// albums of the library (admin), newest first. An album's id is 0 when it is no
// longer in the library.
//
//	GET /api/acquisition/skipped-eps → {"items": [{"mbid", "title", "artist", "albums": [{"id", "title"}], "skippedAt"}]}
func (s *Server) skippedEPs(w http.ResponseWriter, r *http.Request) {
	items, err := s.acq.SkippedEPs(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// loadSkippedEP downloads a skipped EP after all (admin).
//
//	POST /api/acquisition/skipped-eps/{mbid}/load
func (s *Server) loadSkippedEP(w http.ResponseWriter, r *http.Request) {
	if err := s.acq.LoadSkippedEP(r.Context(), currentUser(r).ID, r.PathValue("mbid")); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// requestSettings are the rules for requests (admin).
//
//	GET /api/settings/requests → {"approval": "always"|"never", "weeklyQuota": 0}
func (s *Server) requestSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.acq.Settings(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

// setRequestSettings changes the rules; fields that are missing stay as they are.
//
//	PUT /api/settings/requests {"approval": "never", "weeklyQuota": 5}
func (s *Server) setRequestSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Approval    *string `json:"approval"`
		WeeklyQuota *int    `json:"weeklyQuota"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	if err := s.acq.SetSettings(r.Context(), body.Approval, body.WeeklyQuota); err != nil {
		s.acqFail(w, r, err)
		return
	}
	s.requestSettings(w, r)
}

// requestUserOverrides lists the people who have their own request rules (admin).
//
//	GET /api/settings/requests/users → {"items": [{"id": 3, "approval": "never"|"always"|null, "weeklyQuota": null|0|N}]}
func (s *Server) requestUserOverrides(w http.ResponseWriter, r *http.Request) {
	items, err := s.acq.UserOverrides(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// setRequestUserOverride sets a person's own request rules (admin); null
// (or a missing field) means the server default.
//
//	PUT /api/settings/requests/users/{id} {"approval": "always", "weeklyQuota": 5}
func (s *Server) setRequestUserOverride(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body acquisition.Override
	if !decodeSmall(w, r, &body) {
		return
	}
	if err := s.acq.SetUserOverride(r.Context(), id, body); err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, acquisition.UserOverride{ID: id, Override: body})
}
