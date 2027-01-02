// Package matest is a Music Assistant for tests: one HTTP endpoint with
// players, their queues and the OpenSubsonic source.
package matest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Token is the admin token the server accepts; Instance the source it has or
// creates.
const (
	Token    = "ma-secret-token"
	Instance = "opensubsonic--test"
)

// Item is a queue entry; Track is 0 for a song from elsewhere.
type Item struct {
	ID    string
	Track int64
}

// Player is a player with its queue.
type Player struct {
	// Info is what players/all says about it; change it with Server.Do.
	Info map[string]any

	Items   []Item
	Current int // -1 none
	State   string
	Elapsed float64
	Ended   bool
	Active  bool
}

// Server is the fake. Fields are guarded by Do.
type Server struct {
	URL string

	mu      sync.Mutex
	srv     *httptest.Server
	players []*Player
	next    int

	// Down drops every request without an answer; Revoked refuses the token.
	Down, Revoked bool
	// NoRights refuses the configuration, Old doesn't know it.
	NoRights, Old bool
	// SourceError is what the setup form answers with.
	SourceError string
	// Buffered makes the queue hold the next song already.
	Buffered bool
	// Unplayable are tracks that are silently left out.
	Unplayable map[int64]bool

	// Instances are the sources that exist.
	Instances map[string]bool
	// Values is what the last setup form was sent.
	Values map[string]any
	// Log lists the commands other than reads.
	Log []string
}

// New starts a server with the players of the given IDs.
func New(t testing.TB, ids ...string) *Server {
	s := &Server{Unplayable: map[int64]bool{}, Instances: map[string]bool{}}
	for _, id := range ids {
		s.players = append(s.players, &Player{Current: -1, State: "idle", Active: true, Info: map[string]any{
			"player_id": id, "display_name": "Player " + id, "type": "player", "available": true, "enabled": true,
			"volume_level": 40, "volume_muted": false, "supported_features": []string{"volume_set"}, "volume_control": "native",
		}})
	}
	s.srv = httptest.NewServer(s)
	s.URL = s.srv.URL
	t.Cleanup(s.srv.Close)
	return s
}

// Do runs f while nothing else reads or changes the server.
func (s *Server) Do(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// Player returns a player; only use it inside Do.
func (s *Server) Player(id string) *Player {
	for _, p := range s.players {
		if p.Info["player_id"] == id {
			return p
		}
	}
	return nil
}

// View is a copy of a player's queue.
func (s *Server) View(id string) Player {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := *s.Player(id)
	p.Items = slices.Clone(p.Items)
	return p
}

// Commands returns the commands so far.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.Log)
}

// Tracks are the track IDs of a queue.
func (p Player) Tracks() []int64 {
	out := make([]int64, len(p.Items))
	for i, it := range p.Items {
		out[i] = it.Track
	}
	return out
}

// NewItem makes a queue entry; only use it inside Do.
func (s *Server) NewItem(track int64) Item {
	s.next++
	return Item{ID: "q" + strconv.Itoa(s.next), Track: track}
}

// Advance ends the current song of a player, as if it had played through.
func (s *Server) Advance(id string) {
	s.Do(func() {
		p := s.Player(id)
		p.Elapsed = 0
		if p.Current+1 < len(p.Items) {
			p.Current++
			return
		}
		p.State, p.Ended = "idle", true
	})
}

type apiError struct {
	status, code int
	details      string
}

// ServeHTTP answers /api.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Down {
		panic(http.ErrAbortHandler)
	}
	var req struct {
		Command string         `json:"command"`
		Args    map[string]any `json:"args"`
	}
	if r.Method != http.MethodPost || r.URL.Path != "/api" || json.NewDecoder(r.Body).Decode(&req) != nil {
		http.NotFound(w, r)
		return
	}
	if s.Revoked || r.Header.Get("Authorization") != "Bearer "+Token {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error_code": 20, "details": "Authentication required"})
		return
	}
	switch req.Command {
	case "players/all", "players/get", "player_queues/get", "player_queues/items":
	default:
		s.Log = append(s.Log, req.Command)
	}
	out, e := s.run(req.Command, req.Args)
	if e != nil {
		w.WriteHeader(e.status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error_code": e.code, "details": e.details})
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) run(command string, args map[string]any) (any, *apiError) {
	str := func(k string) string { v, _ := args[k].(string); return v }
	num := func(k string) int { v, _ := args[k].(float64); return int(v) }
	if strings.HasPrefix(command, "config/") {
		return s.config(command, args)
	}
	if command == "players/all" {
		list := []any{}
		for _, p := range s.players {
			list = append(list, p.Info)
		}
		return list, nil
	}
	p := s.Player(str("player_id") + str("queue_id"))
	if p == nil {
		return nil, nil
	}
	switch command {
	case "players/get":
		return p.Info, nil
	case "players/cmd/volume_set":
		p.Info["volume_level"] = num("volume_level")
	case "players/cmd/group_volume":
		p.Info["group_volume"] = num("volume_level")
	case "players/cmd/volume_mute":
		p.Info["volume_muted"] = args["muted"]
	case "player_queues/get":
		q := map[string]any{
			"queue_id": str("queue_id"), "active": p.Active, "available": true, "items": len(p.Items),
			"current_index": nil, "elapsed_time": p.Elapsed, "state": p.State, "ended": p.Ended, "current_item": nil,
		}
		if p.Current >= 0 && p.Current < len(p.Items) {
			q["current_index"] = p.Current
			q["current_item"] = map[string]any{"queue_item_id": p.Items[p.Current].ID}
		}
		return q, nil
	case "player_queues/items":
		list := []any{}
		for i := num("offset"); i < min(len(p.Items), num("offset")+num("limit")); i++ {
			it := p.Items[i]
			mapping := map[string]any{"item_id": "xyz", "provider_instance": "spotify--1"}
			if it.Track != 0 {
				mapping = map[string]any{"item_id": "tr-" + strconv.FormatInt(it.Track, 10), "provider_instance": Instance}
			}
			list = append(list, map[string]any{"queue_item_id": it.ID, "media_item": map[string]any{
				"item_id": strconv.Itoa(1000 + i), "provider": "library", "provider_mappings": []any{mapping},
			}})
		}
		return list, nil
	case "player_queues/clear":
		p.Items, p.Current, p.State, p.Elapsed, p.Ended = nil, -1, "idle", 0, false
	case "player_queues/play_media":
		var add []Item
		media, _ := args["media"].([]any)
		for _, m := range media {
			uri, _ := m.(string)
			rest, ok := strings.CutPrefix(uri, Instance+"://track/tr-")
			id, err := strconv.ParseInt(rest, 10, 64)
			if ok && err == nil && !s.Unplayable[id] {
				add = append(add, s.NewItem(id))
			}
		}
		if str("option") == "replace_next" && p.Current >= 0 {
			keep := p.Current + 1
			if s.Buffered {
				keep++
			}
			p.Items = p.Items[:min(keep, len(p.Items))]
		}
		p.Items = append(p.Items, add...)
	case "player_queues/delete_item":
		i := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == str("item_id_or_index") })
		locked := p.Current
		if s.Buffered {
			locked++
		}
		if i < 0 || i <= locked {
			return nil, &apiError{400, 3, "cannot delete"}
		}
		p.Items = slices.Delete(p.Items, i, i+1)
	case "player_queues/play_index":
		i := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == str("index") })
		if i < 0 {
			return nil, &apiError{400, 3, "unknown item"}
		}
		p.Current, p.State, p.Elapsed, p.Ended, p.Active = i, "playing", float64(num("seek_position")), false, true
	case "player_queues/play":
		p.State = "playing"
	case "player_queues/pause":
		p.State = "paused"
	case "player_queues/stop":
		p.State, p.Elapsed = "idle", 0
	case "player_queues/seek":
		p.Elapsed = float64(num("position"))
	case "player_queues/repeat", "player_queues/autoplay":
	default:
		return nil, &apiError{400, 12, "Invalid Command: " + command}
	}
	return nil, nil
}

func (s *Server) config(command string, args map[string]any) (any, *apiError) {
	str := func(k string) string { v, _ := args[k].(string); return v }
	switch {
	case s.Old:
		return nil, &apiError{400, 12, "Invalid Command: " + command}
	case s.NoRights:
		return nil, &apiError{403, 22, "This command requires the config scope"}
	}
	form := map[string]any{"flow_id": "flow1", "type": "form"}
	switch command {
	case "config/providers":
		list := []any{}
		for id := range s.Instances {
			list = append(list, map[string]any{"instance_id": id, "enabled": s.Instances[id], "last_error": nil})
		}
		return list, nil
	case "config/providers/setup":
		return form, nil
	case "config/providers/reconfigure":
		if !s.Instances[str("instance_id")] {
			return nil, &apiError{400, 3, "unknown provider"}
		}
		return form, nil
	case "config/flows/submit":
		s.Values, _ = args["values"].(map[string]any)
		if s.SourceError != "" {
			return map[string]any{"flow_id": "flow1", "type": "form", "errors": map[string]any{"base": s.SourceError}}, nil
		}
		s.Instances[Instance] = true
		return map[string]any{"flow_id": "flow1", "type": "finish", "result": map[string]any{"instance_id": Instance}}, nil
	case "config/flows/abort":
	case "config/providers/remove":
		delete(s.Instances, str("instance_id"))
	default:
		return nil, &apiError{400, 12, "Invalid Command: " + command}
	}
	return nil, nil
}
