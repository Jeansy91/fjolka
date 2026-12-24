package spotifyaccount

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MaxTracks bounds one read of a playlist or of Liked Songs (the size of a Fjolka playlist).
const MaxTracks = 10000

// maxPages bounds paging, whatever the answers say.
const maxPages = 250

// Track is a song of the Web API.
type Track struct {
	ID         string
	Title      string
	Artists    []string
	Album      string
	ISRC       string
	DurationMs int
	Explicit   bool
	// AddedAt is when the person added the song to the list; zero if unknown.
	AddedAt time.Time
}

// Playlist is a playlist of the Web API.
type Playlist struct {
	ID          string
	Name        string
	Description string
	ImageURL    string
	TrackCount  int
	OwnerID     string
	// OwnerName is the display name of the owner; only search results have it.
	OwnerName     string
	Collaborative bool
}

// Owned reports whether the Web API shows the songs of the playlist to this
// account: the account owns it or collaborates on it.
func (p Playlist) Owned(spotifyUserID string) bool {
	return p.Collaborative || (p.OwnerID != "" && p.OwnerID == spotifyUserID)
}

var playlistIDRe = regexp.MustCompile(`^[0-9A-Za-z]{16,32}$`)

// apiGet is one authorized GET with a token that is already at hand (used to
// read /me while connecting). 429 is waited for; other statuses map to errors.
func (s *Service) apiGet(ctx context.Context, token, path string, q url.Values, out any) error {
	_, err := s.apiCall(ctx, token, path, q, out)
	return err
}

// apiCall returns the status too: 401 is returned as errUnauthorized.
func (s *Service) apiCall(ctx context.Context, token, path string, q url.Values, out any) (int, error) {
	u := s.api + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", s.userAgent())
		body, res, err := s.send(req)
		if err != nil {
			return 0, err
		}
		switch {
		case res.StatusCode == http.StatusTooManyRequests:
			if attempt >= maxRetries {
				return res.StatusCode, ErrRateLimited
			}
			if err := s.waitRetry(ctx, res); err != nil {
				return res.StatusCode, err
			}
			continue
		case res.StatusCode >= 200 && res.StatusCode < 300:
			if err := json.Unmarshal(body, out); err != nil {
				return res.StatusCode, fmt.Errorf("%w: unreadable answer", ErrUnreachable)
			}
			return res.StatusCode, nil
		case res.StatusCode == http.StatusUnauthorized:
			return res.StatusCode, ErrNotConnected
		case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusNotFound:
			return res.StatusCode, ErrNotFound
		}
		return res.StatusCode, fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
	}
}

// get calls the API for the person: with their token, refreshed when it ran
// out, and once more with a fresh one after a 401.
func (s *Service) get(ctx context.Context, userID int64, path string, q url.Values, out any) error {
	tok, err := s.accessToken(ctx, userID, "")
	if err != nil {
		return err
	}
	status, err := s.apiCall(ctx, tok, path, q, out)
	if status == http.StatusUnauthorized {
		if tok, err = s.accessToken(ctx, userID, tok); err != nil {
			return err
		}
		status, err = s.apiCall(ctx, tok, path, q, out)
		if status == http.StatusUnauthorized {
			_ = s.Disconnect(context.WithoutCancel(ctx), userID)
		}
	}
	return err
}

type apiImage struct {
	URL   string `json:"url"`
	Width int    `json:"width"`
}

type apiTrack struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Explicit   bool   `json:"explicit"`
	DurationMs int    `json:"duration_ms"`
	Artists    []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name string `json:"name"`
	} `json:"album"`
	ExternalIDs struct {
		ISRC string `json:"isrc"`
	} `json:"external_ids"`
}

func (t *apiTrack) track() (Track, bool) {
	if t == nil || strings.TrimSpace(t.Name) == "" || (t.Type != "" && t.Type != "track") {
		return Track{}, false
	}
	out := Track{ID: t.ID, Title: t.Name, Album: t.Album.Name, ISRC: strings.ToUpper(t.ExternalIDs.ISRC), DurationMs: t.DurationMs, Explicit: t.Explicit}
	for _, a := range t.Artists {
		if a.Name != "" {
			out.Artists = append(out.Artists, a.Name)
		}
	}
	return out, true
}

// trackPage is a page of playlist items or saved tracks. Since 2026 the
// playlist endpoint calls the song "item" instead of "track"; both are read.
type trackPage struct {
	Items []struct {
		AddedAt time.Time `json:"added_at"`
		Item    *apiTrack `json:"item"`
		Track   *apiTrack `json:"track"`
	} `json:"items"`
	Total int `json:"total"`
}

// readTracks pages through a track list. It stops at MaxTracks songs
// (truncated is then true) and returns the total the API names.
func (s *Service) readTracks(ctx context.Context, userID int64, path string, limit int, extra url.Values) (tracks []Track, total int, truncated bool, err error) {
	offset := 0
	for page := 0; page < maxPages; page++ {
		q := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
		for k, v := range extra {
			q[k] = v
		}
		var p trackPage
		if err := s.get(ctx, userID, path, q, &p); err != nil {
			return nil, 0, false, err
		}
		if page == 0 || p.Total > total {
			total = p.Total
		}
		for _, it := range p.Items {
			t := it.Item
			if t == nil {
				t = it.Track
			}
			tr, ok := t.track()
			if !ok {
				continue
			}
			if len(tracks) >= MaxTracks {
				return tracks, total, true, nil
			}
			tr.AddedAt = it.AddedAt
			tracks = append(tracks, tr)
		}
		offset += len(p.Items)
		if len(p.Items) == 0 || (p.Total > 0 && offset >= p.Total) {
			return tracks, total, false, nil
		}
	}
	return tracks, total, true, nil
}

// PlaylistItems reads all songs of a playlist the account owns or collaborates on.
// For other playlists the API answers with no items or 403/404 (ErrNotFound).
func (s *Service) PlaylistItems(ctx context.Context, userID int64, id string) (tracks []Track, truncated bool, err error) {
	if !playlistIDRe.MatchString(id) {
		return nil, false, ErrNotFound
	}
	tracks, _, truncated, err = s.readTracks(ctx, userID, "/v1/playlists/"+id+"/items", 100, url.Values{"additional_types": {"track"}})
	return tracks, truncated, err
}

// LikedTracks reads the Liked Songs, newest first.
func (s *Service) LikedTracks(ctx context.Context, userID int64) (tracks []Track, truncated bool, err error) {
	tracks, _, truncated, err = s.readTracks(ctx, userID, "/v1/me/tracks", 50, nil)
	return tracks, truncated, err
}

// LikedTotal is the number of Liked Songs.
func (s *Service) LikedTotal(ctx context.Context, userID int64) (int, error) {
	var p trackPage
	if err := s.get(ctx, userID, "/v1/me/tracks", url.Values{"limit": {"1"}}, &p); err != nil {
		return 0, err
	}
	return p.Total, nil
}

type apiPlaylist struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Images        []apiImage `json:"images"`
	Collaborative bool       `json:"collaborative"`
	Owner         struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"owner"`
	// The count sits in "tracks" and, since 2026, in "items".
	Tracks *struct {
		Total int `json:"total"`
	} `json:"tracks"`
	Items *struct {
		Total int `json:"total"`
	} `json:"items"`
}

func (a *apiPlaylist) playlist() (Playlist, bool) {
	if a == nil || !playlistIDRe.MatchString(a.ID) {
		return Playlist{}, false
	}
	p := Playlist{ID: a.ID, Name: a.Name, Description: a.Description, OwnerID: a.Owner.ID, OwnerName: a.Owner.DisplayName, Collaborative: a.Collaborative}
	switch {
	case a.Tracks != nil:
		p.TrackCount = a.Tracks.Total
	case a.Items != nil:
		p.TrackCount = a.Items.Total
	}
	for _, im := range a.Images {
		if strings.HasPrefix(im.URL, "https://") {
			p.ImageURL = im.URL
			break
		}
	}
	return p, true
}

// PlaylistMeta reads the name, cover and owner of a playlist.
func (s *Service) PlaylistMeta(ctx context.Context, userID int64, id string) (Playlist, error) {
	if !playlistIDRe.MatchString(id) {
		return Playlist{}, ErrNotFound
	}
	var a apiPlaylist
	if err := s.get(ctx, userID, "/v1/playlists/"+id, url.Values{"fields": {"id,name,description,images,collaborative,owner(id)"}}, &a); err != nil {
		return Playlist{}, err
	}
	p, ok := a.playlist()
	if !ok {
		a.ID = id
		p, _ = a.playlist()
	}
	return p, nil
}

// SearchLimit is the most results of one search: since 2026 apps in Development
// Mode get ten per page, and one page is what is read.
const SearchLimit = 10

// SearchPlaylists searches the public playlists of Spotify with the person's account.
func (s *Service) SearchPlaylists(ctx context.Context, userID int64, q string) ([]Playlist, error) {
	var p struct {
		Playlists struct {
			Items []*apiPlaylist `json:"items"` // entries may be null
		} `json:"playlists"`
	}
	if err := s.get(ctx, userID, "/v1/search", url.Values{"type": {"playlist"}, "limit": {strconv.Itoa(SearchLimit)}, "q": {q}}, &p); err != nil {
		return nil, err
	}
	var out []Playlist
	for _, a := range p.Playlists.Items {
		if pl, ok := a.playlist(); ok {
			out = append(out, pl)
		}
	}
	return out, nil
}

// Playlists lists the playlists of the account (own, collaborative and followed).
func (s *Service) Playlists(ctx context.Context, userID int64) ([]Playlist, error) {
	var out []Playlist
	offset := 0
	for page := 0; page < 100; page++ {
		var p struct {
			Items []*apiPlaylist `json:"items"`
			Total int            `json:"total"`
		}
		if err := s.get(ctx, userID, "/v1/me/playlists", url.Values{"limit": {"50"}, "offset": {strconv.Itoa(offset)}}, &p); err != nil {
			return nil, err
		}
		for _, a := range p.Items {
			if pl, ok := a.playlist(); ok {
				out = append(out, pl)
			}
		}
		offset += len(p.Items)
		if len(p.Items) == 0 || (p.Total > 0 && offset >= p.Total) {
			break
		}
	}
	return out, nil
}
