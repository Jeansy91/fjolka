// Package deezer is a small client for the search of the public Deezer API
// (no key). Playlists are read by package playlistimport.
package deezer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/httppace"
	"github.com/jeansy91/fjolka/internal/safehttp"
)

// DefaultURL is the public Deezer API.
const DefaultURL = "https://api.deezer.com"

// maxBody bounds what is read from one answer.
const maxBody = 4 << 20

// ErrUnavailable means Deezer didn't give a usable answer: unreachable, an
// error status, or an error in the body (such as the request quota).
var ErrUnavailable = errors.New("deezer: not available")

// Options configure a Client.
type Options struct {
	// BaseURL of the API; empty means the public one.
	BaseURL string
	// Version is shown in the User-Agent.
	Version string
	// Timeout for a single request; default 8 seconds.
	Timeout time.Duration
}

// Client searches Deezer. It is safe for concurrent use.
type Client struct {
	base string
	ua   string
	http *http.Client
}

// New returns a client. Redirects may only stay on the host of the API.
func New(o Options) *Client {
	if o.BaseURL == "" {
		o.BaseURL = DefaultURL
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	if o.Timeout <= 0 {
		o.Timeout = 8 * time.Second
	}
	c := &Client{base: strings.TrimRight(o.BaseURL, "/"), ua: httppace.UserAgent(o.Version)}
	c.http = safehttp.New(o.Timeout, func(req *http.Request, via []*http.Request) error {
		if !strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname()) {
			return fmt.Errorf("redirect to %s is not allowed", req.URL.Hostname())
		}
		return nil
	})
	return c
}

// Artist is an artist hit.
type Artist struct {
	ID      json.Number `json:"id"`
	Name    string      `json:"name"`
	Picture string      `json:"picture_medium"`
}

// Album is an album hit, or the album of a track (ID, Title and Cover only).
type Album struct {
	ID    json.Number `json:"id"`
	Title string      `json:"title"`
	Cover string      `json:"cover_medium"`
	// RecordType is "album", "ep", "single" or "compile".
	RecordType string `json:"record_type"`
	Explicit   bool   `json:"explicit_lyrics"`
	// ReleaseDate is usually missing in search results.
	ReleaseDate string `json:"release_date"`
	Artist      Artist `json:"artist"`
}

// Track is a song hit.
type Track struct {
	ID    json.Number `json:"id"`
	Title string      `json:"title"`
	// Duration is in seconds.
	Duration int    `json:"duration"`
	Explicit bool   `json:"explicit_lyrics"`
	Artist   Artist `json:"artist"`
	Album    Album  `json:"album"`
}

// SearchArtists finds artists by free text.
func (c *Client) SearchArtists(ctx context.Context, q string, limit int) ([]Artist, error) {
	return search[Artist](ctx, c, "artist", q, limit)
}

// SearchAlbums finds albums by free text.
func (c *Client) SearchAlbums(ctx context.Context, q string, limit int) ([]Album, error) {
	return search[Album](ctx, c, "album", q, limit)
}

// SearchTracks finds songs by free text.
func (c *Client) SearchTracks(ctx context.Context, q string, limit int) ([]Track, error) {
	return search[Track](ctx, c, "track", q, limit)
}

func search[T any](ctx context.Context, c *Client, kind, q string, limit int) ([]T, error) {
	u := c.base + "/search/" + kind + "?" + url.Values{"q": {q}, "limit": {strconv.Itoa(limit)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	// failed keeps the client's own timeout from looking like the caller's.
	failed := func(what string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %s", ErrUnavailable, what)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, failed(err.Error())
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	switch {
	case err != nil:
		return nil, failed("read answer: " + err.Error())
	case res.StatusCode != http.StatusOK:
		return nil, failed(res.Status)
	case len(body) > maxBody:
		return nil, failed("answer too large")
	}
	var out struct {
		Data []T `json:"data"`
		// Error comes with status 200.
		Error *struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, failed("unreadable answer")
	}
	if out.Error != nil {
		return nil, failed(fmt.Sprintf("error %d: %s", out.Error.Code, out.Error.Message))
	}
	return out.Data, nil
}
