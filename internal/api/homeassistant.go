package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
)

// Home Assistant polls what a person's server-controlled Chromecast session
// plays. Each person manages their own key with a session; the queue route
// takes only that key, as a Bearer token, and the key works nowhere else.

const (
	defaultHomeQueue = 20
	maxHomeQueue     = 50
)

// homeAssistantRoutes registers the routes of this file.
func (s *Server) homeAssistantRoutes(mux *http.ServeMux) {
	available := s.homeKeys != nil && s.cast != nil
	mux.HandleFunc("GET /api/me/home-assistant", s.authed(optional(available, s.homeAssistantKey)))
	mux.HandleFunc("POST /api/me/home-assistant", s.authed(optional(available, s.createHomeAssistantKey)))
	mux.HandleFunc("DELETE /api/me/home-assistant", s.authed(optional(available, s.deleteHomeAssistantKey)))
	mux.HandleFunc("GET /api/home-assistant/queue", optional(available, s.homeAssistantQueue))
}

func (s *Server) homeAssistantKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.homeKeys.Status(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"key": key})
}

func (s *Server) createHomeAssistantKey(w http.ResponseWriter, r *http.Request) {
	key, secret, err := s.homeKeys.Create(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.log.Info("created Home Assistant key", "username", currentUser(r).Username)
	w.Header().Set("Cache-Control", "no-store")
	// Shown once: only a hash is kept.
	writeJSON(w, r, map[string]any{"key": key, "secret": secret})
}

func (s *Server) deleteHomeAssistantKey(w http.ResponseWriter, r *http.Request) {
	err := s.homeKeys.Revoke(r.Context(), currentUser(r).ID)
	if errors.Is(err, auth.ErrNoHomeAssistantKey) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type homeSong struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
}

// homeQueue always has all fields, so templates need no checks. It carries no
// positions, times or cover addresses: Home Assistant writes a row to its
// database for every change of an attribute.
type homeQueue struct {
	State  string `json:"state"`
	Device string `json:"device"`
	homeSong
	// Index counts from 1; 0 when nothing plays.
	Index int        `json:"index"`
	Total int        `json:"total"`
	Next  []homeSong `json:"next"`
}

// newHomeQueue describes a session (nil for none) with up to limit songs after
// the current one. It uses the titles held in the session.
func newHomeQueue(st *cast.State, device string, limit int) homeQueue {
	idle := homeQueue{State: "idle", Next: []homeSong{}}
	if st == nil || (device != "" && st.DeviceID != device) || st.Index < 0 || st.Index >= len(st.Items) {
		return idle
	}
	var state string
	switch st.Status {
	case "playing", "paused":
		state = st.Status
	case "connecting", "buffering":
		state = "buffering"
	default: // ended, error
		return idle
	}
	song := func(it cast.Item) homeSong {
		return homeSong{Title: it.Track.Title, Artist: it.Track.Artist.Name, Album: it.Track.Album.Name}
	}
	q := homeQueue{
		State: state, Device: st.DeviceName, homeSong: song(st.Items[st.Index]),
		Index: st.Index + 1, Total: len(st.Items), Next: []homeSong{},
	}
	for _, it := range st.Items[st.Index+1 : min(len(st.Items), st.Index+1+limit)] {
		q.Next = append(q.Next, song(it))
	}
	return q
}

// homeAssistantQueue is GET /api/home-assistant/queue?device=&limit=. A
// session cookie does not open it.
func (s *Server) homeAssistantQueue(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		key = ""
	}
	u, err := s.homeKeys.Authenticate(r.Context(), strings.TrimSpace(key))
	if errors.Is(err, auth.ErrInvalidHomeAssistantKey) {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	limit := defaultHomeQueue
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > maxHomeQueue {
			writeError(w, http.StatusBadRequest, "limit must be 1 to 50")
			return
		}
	}
	writeJSON(w, r, newHomeQueue(s.cast.State(u.ID, true), q.Get("device"), limit))
}
