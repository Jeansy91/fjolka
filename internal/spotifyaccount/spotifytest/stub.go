// Package spotifytest is a fake Spotify (accounts and Web API on one server)
// for the tests of the packages that use Spotify accounts.
package spotifytest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Track is a song of the fake.
type Track struct {
	ID       string
	Name     string
	Artists  []string
	Album    string
	ISRC     string
	Ms       int
	Explicit bool
	Episode  bool
}

// Playlist is a playlist of the fake.
type Playlist struct {
	ID, Name, OwnerID string
	Collaborative     bool
	Tracks            []Track
	// Hidden: like a foreign playlist, the API names it but shows no songs.
	Hidden bool
	// Forbidden: the items endpoint answers 403.
	Forbidden bool
}

// Stub is the fake. Set the fields before use; they are read under the lock
// by the handlers, so change them with Do.
type Stub struct {
	*httptest.Server
	mu sync.Mutex

	ClientID    string
	UserID      string
	DisplayName string
	Playlists   []Playlist
	Liked       []Track
	// Found is what a playlist search answers, with a null entry in front.
	Found []Playlist
	// LegacyTrackKey names the song "track" in playlist items (before 2026) instead of "item".
	LegacyTrackKey bool
	// RotateRefresh makes every refresh answer a new refresh token.
	RotateRefresh bool
	// PageCap is the most items one page holds (default 100).
	PageCap int
	// Throttle answers the next n API calls with 429 and Retry-After: 2.
	Throttle int
	// RevokeRefresh makes refreshing fail with invalid_grant.
	RevokeRefresh bool

	codes   map[string]codeInfo
	access  map[string]bool
	refresh string
	seq     int

	// Counters.
	Exchanges, Refreshes int
	Calls                map[string]int
	// LastVerifier is the code_verifier of the last exchange.
	LastVerifier string
}

type codeInfo struct{ challenge, redirect, client string }

// New starts the fake. Close is registered with t.
func New(t *testing.T) *Stub {
	t.Helper()
	s := &Stub{ClientID: "abcdef0123456789abcdef0123456789", UserID: "jens", DisplayName: "Jens", codes: map[string]codeInfo{}, access: map[string]bool{}, Calls: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Do runs f with the lock held (to change the fake while handlers may run).
func (s *Stub) Do(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// ExpireAccess makes every access token handed out so far invalid (401).
func (s *Stub) ExpireAccess() {
	s.Do(func() { s.access = map[string]bool{} })
}

// CallCount returns how often an API path was called.
func (s *Stub) CallCount(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Calls[path]
}

// Approve plays the person who opens the authorize address and agrees: it
// checks the address and returns what the browser would be redirected to.
func (s *Stub) Approve(t *testing.T, authorizeURL string) string {
	t.Helper()
	u, err := url.Parse(authorizeURL)
	if err != nil || u.Path != "/authorize" {
		t.Fatalf("authorize address %q", authorizeURL)
	}
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("client_id") != s.ClientID {
		t.Fatalf("authorize query %v", q)
	}
	for _, sc := range []string{"playlist-read-private", "user-library-read"} {
		if !strings.Contains(q.Get("scope"), sc) {
			t.Errorf("scope %q lacks %s", q.Get("scope"), sc)
		}
	}
	s.mu.Lock()
	s.seq++
	code := "code-" + strconv.Itoa(s.seq)
	s.codes[code] = codeInfo{q.Get("code_challenge"), q.Get("redirect_uri"), q.Get("client_id")}
	s.mu.Unlock()
	r := url.Values{"code": {code}, "state": {q.Get("state")}}
	return q.Get("redirect_uri") + "?" + r.Encode()
}

func (s *Stub) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.URL.Path == "/api/token" && r.Method == http.MethodPost:
		s.token(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/"):
		s.api(w, r)
	default:
		http.NotFound(w, r)
	}
}

func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Stub) newAccess() string {
	s.seq++
	tok := fmt.Sprintf("access-token-%d", s.seq)
	s.access[tok] = true
	return tok
}

func (s *Stub) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		jsonOut(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	f := r.PostForm
	if f.Get("client_id") != s.ClientID {
		jsonOut(w, 400, map[string]string{"error": "invalid_client"})
		return
	}
	switch f.Get("grant_type") {
	case "authorization_code":
		ci, ok := s.codes[f.Get("code")]
		delete(s.codes, f.Get("code"))
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if !ok || ci.redirect != f.Get("redirect_uri") || ci.client != f.Get("client_id") || ci.challenge != base64.RawURLEncoding.EncodeToString(sum[:]) {
			jsonOut(w, 400, map[string]string{"error": "invalid_grant", "error_description": "code or verifier wrong"})
			return
		}
		s.Exchanges++
		s.LastVerifier = f.Get("code_verifier")
		s.seq++
		s.refresh = fmt.Sprintf("refresh-token-%d", s.seq)
		jsonOut(w, 200, map[string]any{"access_token": s.newAccess(), "token_type": "Bearer", "expires_in": 3600, "refresh_token": s.refresh, "scope": "playlist-read-private user-library-read"})
	case "refresh_token":
		if s.RevokeRefresh || f.Get("refresh_token") != s.refresh {
			jsonOut(w, 400, map[string]string{"error": "invalid_grant", "error_description": "Refresh token revoked"})
			return
		}
		s.Refreshes++
		out := map[string]any{"access_token": s.newAccess(), "token_type": "Bearer", "expires_in": 3600}
		if s.RotateRefresh {
			s.seq++
			s.refresh = fmt.Sprintf("refresh-token-%d", s.seq)
			out["refresh_token"] = s.refresh
		}
		jsonOut(w, 200, out)
	default:
		jsonOut(w, 400, map[string]string{"error": "unsupported_grant_type"})
	}
}

func trackJSON(t Track) map[string]any {
	arts := []map[string]string{}
	for _, a := range t.Artists {
		arts = append(arts, map[string]string{"name": a})
	}
	typ := "track"
	if t.Episode {
		typ = "episode"
	}
	return map[string]any{
		"id": t.ID, "name": t.Name, "type": typ, "explicit": t.Explicit, "duration_ms": t.Ms, "artists": arts,
		"album": map[string]string{"name": t.Album}, "external_ids": map[string]string{"isrc": t.ISRC},
	}
}

func (s *Stub) page(w http.ResponseWriter, r *http.Request, tracks []Track, key string) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	capN := s.PageCap
	if capN == 0 {
		capN = 100
	}
	if limit <= 0 || limit > capN {
		limit = capN
	}
	items := []map[string]any{}
	for i := offset; i < len(tracks) && i < offset+limit; i++ {
		items = append(items, map[string]any{"added_at": "2026-01-01T00:00:00Z", key: trackJSON(tracks[i])})
	}
	jsonOut(w, 200, map[string]any{"items": items, "total": len(tracks), "limit": limit, "offset": offset})
}

func (s *Stub) api(w http.ResponseWriter, r *http.Request) {
	s.Calls[r.URL.Path]++
	if !s.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
		jsonOut(w, 401, map[string]any{"error": map[string]any{"status": 401, "message": "The access token expired"}})
		return
	}
	if s.Throttle > 0 {
		s.Throttle--
		w.Header().Set("Retry-After", "2")
		jsonOut(w, 429, map[string]any{"error": map[string]any{"status": 429}})
		return
	}
	path := r.URL.Path
	switch {
	case path == "/v1/me":
		jsonOut(w, 200, map[string]any{"id": s.UserID, "display_name": s.DisplayName})
	case path == "/v1/search":
		q := r.URL.Query()
		if q.Get("type") != "playlist" || q.Get("limit") != "10" || q.Get("q") == "" {
			jsonOut(w, 400, map[string]any{"error": map[string]any{"status": 400}})
			return
		}
		items := []any{nil}
		for i, p := range s.Found {
			j := s.playlistJSON(p, i%2 == 1)
			j["owner"] = map[string]string{"id": p.OwnerID, "display_name": "Name of " + p.OwnerID}
			items = append(items, j)
		}
		jsonOut(w, 200, map[string]any{"playlists": map[string]any{"items": items, "total": len(s.Found)}})
	case path == "/v1/me/tracks":
		s.page(w, r, s.Liked, "track")
	case path == "/v1/me/playlists":
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 || limit > 50 {
			limit = 50
		}
		items := []any{}
		for i := offset; i < len(s.Playlists) && i < offset+limit; i++ {
			items = append(items, s.playlistJSON(s.Playlists[i], i%2 == 0))
		}
		jsonOut(w, 200, map[string]any{"items": items, "total": len(s.Playlists), "limit": limit, "offset": offset})
	case strings.HasPrefix(path, "/v1/playlists/"):
		rest := strings.TrimPrefix(path, "/v1/playlists/")
		id, sub, _ := strings.Cut(rest, "/")
		for _, p := range s.Playlists {
			if p.ID != id {
				continue
			}
			switch sub {
			case "":
				jsonOut(w, 200, s.playlistJSON(p, false))
			case "items":
				switch {
				case p.Forbidden:
					jsonOut(w, 403, map[string]any{"error": map[string]any{"status": 403}})
				case p.Hidden:
					jsonOut(w, 200, map[string]any{"items": []any{}, "total": 0})
				case s.LegacyTrackKey:
					s.page(w, r, p.Tracks, "track")
				default:
					s.page(w, r, p.Tracks, "item")
				}
			default:
				http.NotFound(w, r)
			}
			return
		}
		jsonOut(w, 404, map[string]any{"error": map[string]any{"status": 404}})
	default:
		http.NotFound(w, r)
	}
}

func (s *Stub) playlistJSON(p Playlist, renamedCount bool) map[string]any {
	n := map[string]int{"total": len(p.Tracks)}
	out := map[string]any{
		"id": p.ID, "name": p.Name, "description": "about " + p.Name, "collaborative": p.Collaborative,
		"owner":  map[string]string{"id": p.OwnerID},
		"images": []map[string]any{{"url": "https://i.example/" + p.ID + ".jpg", "width": 640}},
	}
	if renamedCount { // the count was "tracks" and is "items" now; both occur
		out["items"] = n
	} else {
		out["tracks"] = n
	}
	return out
}
