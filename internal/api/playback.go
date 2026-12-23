package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jeansy91/fjolka/internal/playback"
)

const (
	// maxPlaybackBody limits a state report, which carries the whole queue.
	maxPlaybackBody = 2 << 20
	// eventWriteTimeout ends a stream whose client stopped reading.
	eventWriteTimeout = 10 * time.Second
	playbackEvents    = "/api/playback/events"
)

// playbackRoutes registers the routes of this file.
func (s *Server) playbackRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/playback/devices", s.authed(s.playbackRoute(s.playbackDevices)))
	mux.HandleFunc("PUT /api/playback/devices/{id}", s.authed(s.playbackRoute(s.putPlaybackDevice)))
	mux.HandleFunc("PATCH /api/playback/devices/{id}", s.authed(s.playbackRoute(s.renamePlaybackDevice)))
	mux.HandleFunc("DELETE /api/playback/devices/{id}", s.authed(s.playbackRoute(s.deletePlaybackDevice)))
	mux.HandleFunc("GET /api/playback/devices/{id}/state", s.authed(s.playbackRoute(s.playbackState)))
	mux.HandleFunc("POST /api/playback/devices/{id}/commands", s.authed(s.playbackRoute(s.playbackCommand)))
}

// playbackRoute answers 404 without a playback service and 400 for a device ID
// in the path that can't be one.
func (s *Server) playbackRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.playback == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if id := r.PathValue("id"); id != "" && !playback.ValidID(id) {
			writeError(w, http.StatusBadRequest, "invalid device id")
			return
		}
		next(w, r)
	}
}

func (s *Server) playbackFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, playback.ErrOffline):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, playback.ErrTooManyStreams):
		writeError(w, http.StatusTooManyRequests, err.Error())
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) playbackDevices(w http.ResponseWriter, r *http.Request) {
	items, err := s.playback.Devices(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, map[string]any{"items": items})
}

func (s *Server) putPlaybackDevice(w http.ResponseWriter, r *http.Request) {
	var u playback.Update
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPlaybackBody)).Decode(&u); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.playback.Put(r.Context(), currentUser(r).ID, r.PathValue("id"), u); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) renamePlaybackDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name *string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Name == nil {
		writeError(w, http.StatusBadRequest, "name required")
		return
	}
	if err := s.playback.Rename(r.Context(), currentUser(r).ID, r.PathValue("id"), *body.Name); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletePlaybackDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.playback.Delete(r.Context(), currentUser(r).ID, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) playbackState(w http.ResponseWriter, r *http.Request) {
	st, err := s.playback.State(r.Context(), currentUser(r).ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, r, st)
}

func (s *Server) playbackCommand(w http.ResponseWriter, r *http.Request) {
	var c playback.Command
	if !readJSON(w, r, &c) {
		return
	}
	if err := s.playback.Send(r.Context(), currentUser(r).ID, r.PathValue("id"), c); err != nil {
		s.playbackFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// playbackStream sends server-sent events to one device until the client
// leaves, its session ends or the server shuts down. It is served outside the
// gzip wrapper, which would hold the events back.
func (s *Server) playbackStream(w http.ResponseWriter, r *http.Request) {
	device, tab := r.URL.Query().Get("device"), r.URL.Query().Get("tab")
	if !playback.ValidID(device) || !playback.ValidID(tab) {
		writeError(w, http.StatusBadRequest, "invalid device or tab")
		return
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil { // authed saw one
		s.fail(w, r, err)
		return
	}
	userID := currentUser(r).ID
	stream, err := s.playback.Subscribe(r.Context(), userID, device, tab)
	if err != nil {
		s.playbackFail(w, r, err)
		return
	}
	defer stream.Close()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	// write sends and flushes; false ends the stream.
	write := func(msg string) bool {
		// Not every writer has deadlines; then a stuck client only holds
		// its own goroutine.
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
		if _, err := fmt.Fprint(w, msg); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}
	event := func(name string, v any) bool {
		data, err := json.Marshal(v)
		if err != nil {
			s.log.Error("encode playback event", "err", err)
			return false
		}
		return write("event: " + name + "\ndata: " + string(data) + "\n\n")
	}

	tick := time.NewTicker(s.playback.Keepalive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.baseCtx.Done(): // shutdown must not wait for open streams
			return
		case <-stream.Closed():
			return
		case <-stream.Changed():
			items, err := s.playback.Devices(r.Context(), userID)
			if err != nil {
				if r.Context().Err() == nil {
					s.log.Warn("list playback devices", "err", err)
				}
				return
			}
			if !event("devices", map[string]any{"items": items}) {
				return
			}
		case cmd := <-stream.Commands():
			if !event("command", cmd) {
				return
			}
		case <-tick.C:
			ok, err := s.auth.SessionAlive(r.Context(), c.Value)
			if err != nil && r.Context().Err() == nil {
				s.log.Warn("check session of event stream", "err", err)
			}
			if !ok || !write(": keepalive\n\n") {
				return
			}
		}
	}
}
