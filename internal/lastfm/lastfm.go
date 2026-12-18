// Package lastfm is a small client for the Last.fm API: similar artists and
// similar tracks. It needs an API key, which is passed with every call so an
// admin can change it while the server runs.
//
// Requests are paced (five per second by default, the limit Last.fm asks for)
// and retried when the service reports that it is busy.
package lastfm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultURL is the Last.fm API root.
const DefaultURL = "https://ws.audioscrobbler.com/2.0/"

var (
	// ErrBadKey means Last.fm rejected the API key (invalid or suspended).
	ErrBadKey = errors.New("lastfm: the API key was rejected")
	// ErrUnavailable means the service stayed busy or failed after all retries.
	ErrUnavailable = errors.New("lastfm: service unavailable")
)

// Options configure a Client.
type Options struct {
	// BaseURL of the API; empty means Last.fm.
	BaseURL string
	// Interval is the minimum time between two requests; default 200 ms.
	// Use a negative value to switch the limit off (tests).
	Interval time.Duration
	// Version is shown in the User-Agent.
	Version string
	// Timeout for a single request; default 30 seconds.
	Timeout time.Duration
	// Retries is how often a busy answer is retried; default 4.
	Retries int
	// Backoff is the wait before the first retry; it doubles each time.
	// Default 2 seconds.
	Backoff time.Duration
	// Log, if set, gets debug messages about answers that are treated as empty.
	Log *slog.Logger
}

// Client talks to Last.fm. It is safe for concurrent use; all callers share
// the rate limit.
type Client struct {
	base, ua string
	http     *http.Client
	retries  int
	backoff  time.Duration
	log      *slog.Logger

	interval time.Duration
	mu       sync.Mutex
	next     time.Time
}

const maxRetryWait = 2 * time.Minute

func New(o Options) *Client {
	if o.BaseURL == "" {
		o.BaseURL = DefaultURL
	}
	if o.Interval == 0 {
		o.Interval = 200 * time.Millisecond
	}
	if o.Interval < 0 {
		o.Interval = 0
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	if o.Retries <= 0 {
		o.Retries = 4
	}
	if o.Backoff <= 0 {
		o.Backoff = 2 * time.Second
	}
	return &Client{
		base: o.BaseURL, ua: "Fjolka/" + o.Version + " ( https://github.com/Jeansy91/fjolka )",
		http: &http.Client{Timeout: o.Timeout}, retries: o.Retries, backoff: o.Backoff, interval: o.Interval, log: o.Log,
	}
}

// SimilarArtist is an artist Last.fm finds similar to another one.
type SimilarArtist struct {
	Name string
	// MBID is empty when Last.fm doesn't know the MusicBrainz ID.
	MBID string
	// Match is the similarity, 0 to 1.
	Match float64
}

// SimilarArtists returns up to limit artists similar to the one with this
// MusicBrainz ID, or to the one with this name when the ID is empty or
// unknown to Last.fm. Unknown artists give an empty list.
func (c *Client) SimilarArtists(ctx context.Context, key, mbid, name string, limit int) ([]SimilarArtist, error) {
	try := func(q url.Values) ([]SimilarArtist, bool, error) {
		var out struct {
			Similar struct {
				Artist []struct {
					Name  string          `json:"name"`
					MBID  string          `json:"mbid"`
					Match json.RawMessage `json:"match"`
				} `json:"artist"`
			} `json:"similarartists"`
		}
		found, err := c.call(ctx, key, "artist.getsimilar", q, &out)
		if err != nil || !found {
			return nil, found, err
		}
		list := make([]SimilarArtist, 0, len(out.Similar.Artist))
		for _, a := range out.Similar.Artist {
			if strings.TrimSpace(a.Name) != "" {
				list = append(list, SimilarArtist{Name: a.Name, MBID: strings.ToLower(a.MBID), Match: match(a.Match)})
			}
		}
		return list, true, nil
	}
	lim := strconv.Itoa(limit)
	if mbid != "" {
		list, found, err := try(url.Values{"mbid": {mbid}, "autocorrect": {"1"}, "limit": {lim}})
		if err != nil || found || name == "" {
			return list, err
		}
	}
	if name == "" {
		return nil, nil
	}
	list, _, err := try(url.Values{"artist": {name}, "autocorrect": {"1"}, "limit": {lim}})
	return list, err
}

// SimilarTrack is a track Last.fm finds similar to another one.
type SimilarTrack struct {
	Name       string
	MBID       string
	Artist     string
	ArtistMBID string
	// Match is the similarity, 0 to 1.
	Match float64
}

// SimilarTracks returns up to limit tracks similar to the given one.
// Unknown tracks give an empty list.
func (c *Client) SimilarTracks(ctx context.Context, key, artist, track string, limit int) ([]SimilarTrack, error) {
	var out struct {
		Similar struct {
			Track []struct {
				Name   string          `json:"name"`
				MBID   string          `json:"mbid"`
				Match  json.RawMessage `json:"match"`
				Artist struct {
					Name string `json:"name"`
					MBID string `json:"mbid"`
				} `json:"artist"`
			} `json:"track"`
		} `json:"similartracks"`
	}
	q := url.Values{"artist": {artist}, "track": {track}, "autocorrect": {"1"}, "limit": {strconv.Itoa(limit)}}
	found, err := c.call(ctx, key, "track.getsimilar", q, &out)
	if err != nil || !found {
		return nil, err
	}
	list := make([]SimilarTrack, 0, len(out.Similar.Track))
	for _, t := range out.Similar.Track {
		if strings.TrimSpace(t.Name) != "" {
			list = append(list, SimilarTrack{Name: t.Name, MBID: strings.ToLower(t.MBID), Artist: t.Artist.Name,
				ArtistMBID: strings.ToLower(t.Artist.MBID), Match: match(t.Match)})
		}
	}
	return list, nil
}

// Tag is a tag of an artist; Count is its weight from 0 to 100, relative to
// the artist's most used tag.
type Tag struct {
	Name  string
	Count int
}

// TopTags returns the most used tags of the artist with this MusicBrainz ID,
// or of the one with this name when the ID is empty or unknown to Last.fm.
// Unknown artists give an empty list.
func (c *Client) TopTags(ctx context.Context, key, mbid, name string) ([]Tag, error) {
	try := func(q url.Values) ([]Tag, bool, error) {
		var out struct {
			Top struct {
				Tag []struct {
					Name  string          `json:"name"`
					Count json.RawMessage `json:"count"`
				} `json:"tag"`
			} `json:"toptags"`
		}
		found, err := c.call(ctx, key, "artist.gettoptags", q, &out)
		if err != nil || !found {
			return nil, found, err
		}
		list := make([]Tag, 0, len(out.Top.Tag))
		for _, t := range out.Top.Tag {
			n, _ := strconv.Atoi(strings.Trim(strings.TrimSpace(string(t.Count)), `"`))
			if strings.TrimSpace(t.Name) != "" {
				list = append(list, Tag{Name: t.Name, Count: min(max(n, 0), 100)})
			}
		}
		return list, true, nil
	}
	if mbid != "" {
		list, found, err := try(url.Values{"mbid": {mbid}, "autocorrect": {"1"}})
		if err != nil || found || name == "" {
			return list, err
		}
	}
	if name == "" {
		return nil, nil
	}
	list, _, err := try(url.Values{"artist": {name}, "autocorrect": {"1"}})
	return list, err
}

// match reads a number or numeric string and limits it to 0..1.
func match(raw json.RawMessage) float64 {
	f, err := strconv.ParseFloat(strings.Trim(strings.TrimSpace(string(raw)), `"`), 64)
	if err != nil {
		return 0
	}
	return min(max(f, 0), 1)
}

// apiError is the {"error": 6, "message": "..."} answer of Last.fm.
type apiError struct {
	Code    int    `json:"error"`
	Message string `json:"message"`
}

// call runs one method and decodes the answer into out. found is false when
// Last.fm says it has nothing for the artist or track (error 6, "Invalid parameters").
func (c *Client) call(ctx context.Context, key, method string, q url.Values, out any) (found bool, err error) {
	q.Set("method", method)
	q.Set("api_key", key)
	q.Set("format", "json")
	u := c.base + "?" + q.Encode()

	wait := c.backoff
	for attempt := 0; ; attempt++ {
		if err := c.pace(ctx); err != nil {
			return false, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return false, scrub(err)
		}
		req.Header.Set("User-Agent", c.ua)
		req.Header.Set("Accept", "application/json")
		res, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, fmt.Errorf("lastfm: %w", scrub(err))
		}
		body, rerr := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()

		var ae apiError
		switch {
		case rerr == nil && json.Unmarshal(body, &ae) == nil && ae.Code != 0:
			switch ae.Code {
			case 6: // "Invalid parameters": not found when the key is valid, but a
				// missing or malformed parameter gives it too. Treated as empty.
				if c.log != nil {
					c.log.Debug("lastfm: error 6", "method", method, "message", ae.Message)
				}
				return false, nil
			case 4, 10, 26: // authentication failed, invalid key, key suspended
				return false, fmt.Errorf("%w: %s", ErrBadKey, ae.Message)
			case 8, 11, 16, 29: // operation failed, offline, temporarily unavailable, rate limit
				err = fmt.Errorf("%w: %s", ErrUnavailable, ae.Message)
			default:
				return false, fmt.Errorf("lastfm: error %d: %s", ae.Code, ae.Message)
			}
		case rerr == nil && res.StatusCode == http.StatusOK:
			if err := json.Unmarshal(body, out); err != nil {
				return false, fmt.Errorf("lastfm: decode answer: %w", err)
			}
			return true, nil
		case rerr == nil && res.StatusCode != http.StatusTooManyRequests && res.StatusCode < 500:
			return false, fmt.Errorf("lastfm: %s", res.Status)
		default:
			err = fmt.Errorf("%w: %s", ErrUnavailable, res.Status)
		}
		if attempt >= c.retries {
			return false, err
		}
		d := wait
		if n, perr := strconv.Atoi(strings.TrimSpace(res.Header.Get("Retry-After"))); perr == nil && n >= 0 {
			d = min(time.Duration(n)*time.Second, maxRetryWait)
		}
		wait *= 2
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// scrub removes the request URL, which holds the API key, from an error.
func scrub(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// pace blocks until the next request may be sent.
func (c *Client) pace(ctx context.Context) error {
	if c.interval <= 0 {
		return ctx.Err()
	}
	c.mu.Lock()
	at := c.next
	if now := time.Now(); at.Before(now) {
		at = now
	}
	c.next = at.Add(c.interval)
	c.mu.Unlock()
	if d := time.Until(at); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}
