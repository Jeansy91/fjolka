package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/library"
)

// Playback on Chromecasts that the server finds and controls itself (see
// internal/cast and docs/casting.md). Everybody sees and controls only their
// own session.

const (
	maxCastTracks = 5000
	maxCastBody   = 1 << 20
	maxCastKey    = 64
)

// castPlayerRoutes registers the routes of this file.
func (s *Server) castPlayerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cast/devices", s.authed(s.castRoute(s.castDevices)))
	mux.HandleFunc("POST /api/cast/devices", s.admin(s.castRoute(s.castAddDevice)))
	mux.HandleFunc("DELETE /api/cast/devices/{id}", s.admin(s.castRoute(s.castDeleteDevice)))
	mux.HandleFunc("GET /api/cast/player", s.authed(s.castRoute(s.castPlayer)))
	mux.HandleFunc("PUT /api/cast/player", s.authed(s.castRoute(s.castPlay)))
	mux.HandleFunc("PUT /api/cast/player/queue", s.authed(s.castRoute(s.castSetQueue)))
	mux.HandleFunc("POST /api/cast/player/command", s.authed(s.castRoute(s.castCommand)))
}

// newCastManager needs the settings, the library and the keys for Cast tokens.
func (s *Server) newCastManager(ctx context.Context, d Deps) *cast.Manager {
	if d.Pool == nil || d.Keys == nil || d.Library == nil {
		return nil
	}
	o := cast.Options{
		Store:  s.settings,
		Record: d.Library.RecordPlay,
		Token: func(userID int64) string {
			return d.Keys.NewCastToken(userID, time.Now().Add(auth.CastTokenTTL))
		},
		AlbumArtist:  d.Library.AlbumArtist,
		AppID:        cast.FjolkaAppID,
		CanTranscode: s.tc.Available,
		Log:          d.Log,
		Tracks:       d.Library.TracksByIDs,
	}
	if s.ma != nil {
		o.Hub = s.ma.Hub
	}
	if d.CastTune != nil {
		d.CastTune(&o)
	}
	return cast.New(ctx, o)
}

// Close ends the Cast sessions and records their plays; call it before the
// database pool is closed.
func (s *Server) Close() {
	if s.cast != nil {
		s.cast.Close()
	}
}

func (s *Server) castRoute(next http.HandlerFunc) http.HandlerFunc {
	return optional(s.cast != nil, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	})
}

func (s *Server) castError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cast.ErrNoDevice):
		writeCode(w, http.StatusNotFound, "device_unreachable", err.Error())
	case errors.Is(err, cast.ErrNoSession):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, cast.ErrStale):
		writeCode(w, http.StatusConflict, "stale", err.Error())
	case errors.Is(err, cast.ErrTooMany):
		writeCode(w, http.StatusConflict, "too_many_devices", err.Error())
	case errors.Is(err, cast.ErrUnreachable):
		writeCode(w, http.StatusBadRequest, "device_unreachable", err.Error())
	case errors.Is(err, cast.ErrAddress):
		writeCode(w, http.StatusBadRequest, "address_not_allowed", err.Error())
	case errors.Is(err, cast.ErrBadCommand):
		writeCode(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) castDevices(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh")
	items, discovery, err := s.cast.Devices(r.Context(), refresh == "1" || refresh == "true", currentUser(r).IsAdmin())
	if err != nil {
		s.castError(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": items, "discovery": discovery})
}

func (s *Server) castAddDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host  string `json:"host"`
		Name  string `json:"name"`
		Model string `json:"model"`
		Kind  string `json:"kind"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	d, err := s.cast.AddManual(r.Context(), body.Host, cast.DeviceHint{Name: body.Name, Model: body.Model, Kind: body.Kind})
	if err != nil {
		s.castError(w, r, err)
		return
	}
	writeJSON(w, r, d)
}

func (s *Server) castDeleteDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.cast.RemoveManual(r.Context(), r.PathValue("id")); err != nil {
		s.castError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// castHandover reads the play a client hands over; invalid values are ignored.
func castHandover(startedAt, listenedMs json.RawMessage, durationMs int, now time.Time) (string, time.Duration) {
	var at string
	if json.Unmarshal(startedAt, &at) != nil {
		at = ""
	}
	if t, err := time.Parse(time.RFC3339Nano, at); err != nil || t.After(now) || t.Before(now.Add(-24*time.Hour)) {
		at = ""
	}
	var ms float64
	if json.Unmarshal(listenedMs, &ms) != nil || ms < 0 {
		ms = 0
	}
	return at, time.Duration(min(ms, float64(durationMs))) * time.Millisecond
}

// castPlayerJSON is {"session": ...}. With a queue the tracks are read again,
// so they look like everywhere else.
func (s *Server) castPlayerJSON(w http.ResponseWriter, r *http.Request, st *cast.State) {
	type session struct {
		*cast.State
		Tracks []library.Track   `json:"tracks,omitempty"`
		Keys   []json.RawMessage `json:"keys,omitempty"`
	}
	out := struct {
		Session *session `json:"session"`
	}{}
	if st != nil {
		out.Session = &session{State: st}
	}
	if st != nil && len(st.Items) > 0 {
		ids := make([]int64, len(st.Items))
		for i, it := range st.Items {
			ids[i] = it.Track.ID
		}
		fresh, err := s.lib.TracksByIDs(r.Context(), currentUser(r).ID, ids)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		byID := make(map[int64]library.Track, len(fresh))
		for _, t := range fresh {
			byID[t.ID] = t
		}
		for _, it := range st.Items {
			t, ok := byID[it.Track.ID]
			if !ok { // removed from the library meanwhile
				t = it.Track
			}
			out.Session.Tracks = append(out.Session.Tracks, t)
			out.Session.Keys = append(out.Session.Keys, it.Key)
		}
	}
	writeJSON(w, r, out)
}

func (s *Server) castPlayer(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("queue")
	s.castPlayerJSON(w, r, s.cast.State(currentUser(r).ID, q == "1" || q == "true"))
}

type castQueue struct {
	TrackIDs []int64           `json:"trackIds"`
	Keys     []json.RawMessage `json:"keys"`
	Index    int               `json:"index"`
}

func readCastBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxCastBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeCode(w, http.StatusBadRequest, "too_many", "request too large")
		} else {
			writeCode(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		}
		return false
	}
	return true
}

// castItems checks a queue and looks its tracks up.
func (s *Server) castItems(w http.ResponseWriter, r *http.Request, q castQueue) ([]cast.Item, bool) {
	n := len(q.TrackIDs)
	if n > maxCastTracks {
		writeCode(w, http.StatusBadRequest, "too_many", "at most 5000 tracks")
		return nil, false
	}
	if n == 0 || (len(q.Keys) != 0 && len(q.Keys) != n) || q.Index < 0 || q.Index >= n {
		writeCode(w, http.StatusBadRequest, "invalid_queue", "invalid queue")
		return nil, false
	}
	keys := make([]json.RawMessage, n)
	for i := range q.Keys {
		// Keys are the client's own: numbers or short strings.
		var b bytes.Buffer
		if json.Compact(&b, q.Keys[i]) != nil || b.Len() == 0 || b.Len() > maxCastKey || strings.ContainsRune("{[ntf", rune(b.Bytes()[0])) {
			writeCode(w, http.StatusBadRequest, "invalid_key", "invalid key")
			return nil, false
		}
		keys[i] = b.Bytes()
	}
	tracks, err := s.lib.TracksByIDs(r.Context(), currentUser(r).ID, q.TrackIDs)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if len(tracks) != n {
		writeCode(w, http.StatusBadRequest, "unknown_track", "unknown track")
		return nil, false
	}
	items := make([]cast.Item, n)
	for i := range tracks {
		items[i] = cast.Item{Track: tracks[i], Key: keys[i]}
		if keys[i] == nil {
			items[i].Key, _ = json.Marshal(i + 1)
		}
	}
	return items, true
}

// castBase is the address the receiver fetches music from: FJOLKA_CAST_URL, or
// the address of this request. ok is false for one only this computer reaches.
func (s *Server) castBase(r *http.Request) (string, bool) {
	base := s.castURL
	if base == "" {
		scheme := "http"
		if s.isHTTPS(r) {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || (s.castURL == "" && u.Host != r.Host) {
		return "", false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", false
	}
	if ip, err := netip.ParseAddr(host); err == nil && (ip.Unmap().IsLoopback() || ip.IsUnspecified()) {
		return "", false
	}
	return strings.TrimSuffix(base, "/"), true
}

func (s *Server) castPlay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		castQueue
		DeviceID string  `json:"deviceId"`
		Position float64 `json:"position"`
		Play     *bool   `json:"play"`
		Quality  string  `json:"quality"`
		Context  string  `json:"context"`
		// A play of the song at index that began in the browser.
		StartedAt  json.RawMessage `json:"startedAt"`
		ListenedMS json.RawMessage `json:"listenedMs"`
	}
	if !readCastBody(w, r, &body) {
		return
	}
	if body.Quality == "" {
		body.Quality = "original"
	}
	if _, ok := cast.Qualities[body.Quality]; !ok || body.DeviceID == "" || len(body.Context) > 200 || body.Position < 0 {
		writeCode(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	// A hub fetches from the address it was connected with.
	base, ok := s.castBase(r)
	if !ok && !cast.IsHubDevice(body.DeviceID) {
		writeCode(w, http.StatusConflict, "local_address", "the Chromecast cannot reach this address; open Fjolka by its network name or set FJOLKA_CAST_URL")
		return
	}
	items, ok := s.castItems(w, r, body.castQueue)
	if !ok {
		return
	}
	startedAt, listened := castHandover(body.StartedAt, body.ListenedMS, items[body.Index].Track.DurationMS, time.Now())
	st, err := s.cast.Play(r.Context(), currentUser(r).ID, cast.PlayRequest{
		StartedAt: startedAt, Listened: listened,
		DeviceID: body.DeviceID, Items: items, Index: body.Index, Position: body.Position,
		Play: body.Play == nil || *body.Play, Quality: body.Quality, Context: body.Context, Base: base,
	})
	if err != nil {
		s.castError(w, r, err)
		return
	}
	s.castPlayerJSON(w, r, st)
}

func (s *Server) castSetQueue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		castQueue
		Version int64 `json:"version"`
	}
	if !readCastBody(w, r, &body) {
		return
	}
	items, ok := s.castItems(w, r, body.castQueue)
	if !ok {
		return
	}
	st, err := s.cast.ReplaceQueue(currentUser(r).ID, items, body.Index, body.Version)
	if err != nil {
		s.castError(w, r, err)
		return
	}
	s.castPlayerJSON(w, r, st)
}

func (s *Server) castCommand(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string   `json:"action"`
		Value  *float64 `json:"value"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	var value float64
	switch {
	case body.Value != nil:
		value = *body.Value
	case body.Action == "seek" || body.Action == "volume" || body.Action == "jump":
		writeError(w, http.StatusBadRequest, "value required")
		return
	}
	st, last, err := s.cast.Command(currentUser(r).ID, body.Action, value)
	if err != nil {
		s.castError(w, r, err)
		return
	}
	if last != nil {
		writeJSON(w, r, map[string]any{"session": nil, "last": last})
		return
	}
	s.castPlayerJSON(w, r, st)
}
