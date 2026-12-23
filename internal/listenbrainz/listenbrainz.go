// Package listenbrainz is a small client for ListenBrainz: similar artists
// from the labs API and the play counts of recordings.
//
// Requests are paced (one per second by default) and retried with a back-off
// when the server answers 429 or a 5xx error; X-RateLimit-Reset-In is
// honoured. The token is optional, public data needs none.
package listenbrainz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultURL is the ListenBrainz API.
	DefaultURL = "https://api.listenbrainz.org"
	// DefaultLabsURL is the ListenBrainz labs API, home of similar artists.
	DefaultLabsURL = "https://labs.api.listenbrainz.org"
)

// SimilarAlgorithm selects the similarity model of the labs API. The name
// comes from a MetaBrainz forum post (2024) and may need updating when the
// labs service changes its models.
const SimilarAlgorithm = "session_based_days_9000_session_300_contribution_5_threshold_15_limit_50_skip_30"

var (
	// ErrNotFound means ListenBrainz has nothing for the ID.
	ErrNotFound = errors.New("listenbrainz: not found")
	// ErrUnavailable means the server stayed busy or failed after all retries.
	ErrUnavailable = errors.New("listenbrainz: server unavailable")
	// ErrUnauthorized means the server wants a (valid) token: 401 or 403.
	ErrUnauthorized = errors.New("listenbrainz: unauthorized")
)

// Options configure a Client.
type Options struct {
	// BaseURL of the API and LabsURL of the labs API; empty means the public ones.
	BaseURL, LabsURL string
	// Token is an optional user token, sent as "Authorization: Token <t>".
	Token string
	// Interval is the minimum time between two requests; default one second.
	// Use a negative value to switch the limit off (tests).
	Interval time.Duration
	// Version is shown in the User-Agent.
	Version string
	// Timeout for a single request; default 30 seconds.
	Timeout time.Duration
	// Retries is how often a 429/5xx answer is retried; default 4.
	Retries int
	// Backoff is the wait before the first retry when the server says
	// nothing; it doubles each time. Default 2 seconds.
	Backoff time.Duration
}

// Client talks to ListenBrainz. It is safe for concurrent use; all callers
// share the rate limit.
type Client struct {
	base, labs, token, ua string
	http                  *http.Client
	retries               int
	backoff               time.Duration

	interval time.Duration
	mu       sync.Mutex
	next     time.Time
}

// maxRetryWait caps the server's wait hint so a bad value can't stall a job.
const maxRetryWait = 2 * time.Minute

func New(o Options) *Client {
	if o.BaseURL == "" {
		o.BaseURL = DefaultURL
	}
	if o.LabsURL == "" {
		o.LabsURL = DefaultLabsURL
	}
	if o.Interval == 0 {
		o.Interval = time.Second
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
		base: strings.TrimRight(o.BaseURL, "/"), labs: strings.TrimRight(o.LabsURL, "/"), token: o.Token,
		ua:   "Fjolka/" + o.Version + " ( https://github.com/Jeansy91/fjolka )",
		http: &http.Client{Timeout: o.Timeout}, retries: o.Retries, backoff: o.Backoff, interval: o.Interval,
	}
}

// UserAgent is the identification sent with every request.
func (c *Client) UserAgent() string { return c.ua }

// SimilarArtist is an artist the labs API finds similar to another one.
type SimilarArtist struct {
	MBID string
	Name string
	// Score is the raw value of the service (a count, not limited to 1).
	Score float64
}

var mbidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// SimilarArtists returns the artists similar to the one with this MusicBrainz
// ID, best first. An unknown artist gives an empty list.
func (c *Client) SimilarArtists(ctx context.Context, artistMBID string) ([]SimilarArtist, error) {
	q := url.Values{"artist_mbids": {artistMBID}, "algorithm": {SimilarAlgorithm}}
	body, err := c.request(ctx, http.MethodGet, c.labs+"/similar-artists/json?"+q.Encode(), nil)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseSimilar(body, artistMBID)
}

// similarRow is one row of the labs answer.
type similarRow struct {
	ArtistMBID    string          `json:"artist_mbid"`
	Name          string          `json:"name"`
	Score         json.RawMessage `json:"score"`
	ReferenceMBID string          `json:"reference_mbid"`
}

// parseSimilar reads the answer of the labs API. Its exact shape is not
// documented and has changed before, so this accepts a plain array of rows,
// an array of objects that hold the rows under "data", and an object with
// "data" (nested as deep as needed). Rows are told apart by having an
// "artist_mbid" or a "name".
func parseSimilar(body []byte, seed string) ([]SimilarArtist, error) {
	var rows []similarRow
	if err := collectRows(bytes.TrimSpace(body), 0, &rows); err != nil {
		return nil, fmt.Errorf("listenbrainz: decode answer: %w", err)
	}
	seen := map[string]int{}
	var out []SimilarArtist
	for _, r := range rows {
		mbid := strings.ToLower(strings.TrimSpace(r.ArtistMBID))
		if !mbidRe.MatchString(mbid) {
			mbid = ""
		}
		name := strings.TrimSpace(r.Name)
		if mbid == "" && name == "" || mbid != "" && strings.EqualFold(mbid, seed) {
			continue
		}
		a := SimilarArtist{MBID: mbid, Name: name, Score: number(r.Score)}
		key := mbid
		if key == "" {
			key = "n:" + strings.ToLower(name)
		}
		if i, ok := seen[key]; ok { // keep the best of duplicate rows
			if a.Score > out[i].Score {
				out[i].Score = a.Score
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out, nil
}

// collectRows walks the answer and appends every row it finds.
func collectRows(raw []byte, depth int, out *[]similarRow) error {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	if depth > 6 {
		return errors.New("answer nested too deeply")
	}
	switch raw[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
		for _, it := range items {
			if err := collectRows(bytes.TrimSpace(it), depth+1, out); err != nil {
				return err
			}
		}
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return err
		}
		_, hasMBID := obj["artist_mbid"]
		_, hasName := obj["name"]
		if !hasMBID && !hasName {
			if data, ok := obj["data"]; ok {
				return collectRows(bytes.TrimSpace(data), depth+1, out)
			}
			return nil // some other object, such as a header
		}
		var r similarRow
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil // a row with odd field types is skipped, not fatal
		}
		*out = append(*out, r)
	default:
		return errors.New("unexpected answer")
	}
	return nil
}

// number reads a JSON number or a numeric string; anything else is 0.
func number(raw json.RawMessage) float64 {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0
	}
	return f
}

// Recording is how often a recording was played.
type Recording struct {
	MBID string
	// Listens counts all plays, Listeners the people who played it.
	Listens   int64
	Listeners int64
}

// popularityBatch is the most recordings asked about in one request.
const popularityBatch = 500

// RecordingPopularity returns the play counts of the recordings with these
// MusicBrainz IDs. Recordings ListenBrainz knows nothing about are left out.
func (c *Client) RecordingPopularity(ctx context.Context, mbids []string) ([]Recording, error) {
	var out []Recording
	for batch := range slices.Chunk(mbids, popularityBatch) {
		req, err := json.Marshal(map[string][]string{"recording_mbids": batch})
		if err != nil {
			return nil, err
		}
		body, err := c.request(ctx, http.MethodPost, c.base+"/1/popularity/recording", req)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		b := bytes.TrimSpace(body)
		if len(b) == 0 {
			continue
		}
		var rows []struct {
			MBID      string `json:"recording_mbid"`
			Listens   *int64 `json:"total_listen_count"`
			Listeners *int64 `json:"total_user_count"`
		}
		if err := json.Unmarshal(b, &rows); err != nil {
			return nil, fmt.Errorf("listenbrainz: decode answer: %w", err)
		}
		for _, r := range rows {
			if r.Listens != nil && r.Listeners != nil {
				out = append(out, Recording{MBID: r.MBID, Listens: *r.Listens, Listeners: *r.Listeners})
			}
		}
	}
	return out, nil
}

// request sends one request, with payload as a JSON body unless it is nil,
// and returns the body of the answer. 404 is ErrNotFound; 204 an empty body.
// It retries, so it must only be used for requests that change nothing.
func (c *Client) request(ctx context.Context, method, u string, payload []byte) ([]byte, error) {
	wait := c.backoff
	for attempt := 0; ; attempt++ {
		if err := c.pace(ctx); err != nil {
			return nil, err
		}
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload) // a fresh one for every attempt
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("User-Agent", c.ua)
		req.Header.Set("Accept", "application/json")
		if c.token != "" {
			req.Header.Set("Authorization", "Token "+c.token)
		}
		res, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("listenbrainz: %w", err)
		}
		body, rerr := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		status := res.StatusCode
		switch {
		case status == http.StatusOK && rerr == nil:
			return body, nil
		case status == http.StatusNoContent:
			return nil, nil
		case status == http.StatusNotFound:
			return nil, ErrNotFound
		}
		retry := status == http.StatusTooManyRequests || status >= 500 || status == http.StatusOK
		if !retry {
			return nil, c.statusError(req.URL, res, body)
		}
		if attempt >= c.retries {
			return nil, fmt.Errorf("%w: %s", ErrUnavailable, res.Status)
		}
		d := wait
		if hint := retryHint(res.Header); hint > 0 {
			d = min(hint, maxRetryWait)
		}
		wait *= 2
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// maxErrorMessage is how much of the server's error message is kept.
const maxErrorMessage = 200

// statusError describes a refused request: host and path (never the query or
// the token) and the server's "error" message, if the body has one.
func (c *Client) statusError(u *url.URL, res *http.Response, body []byte) error {
	detail := u.Host + u.EscapedPath() + ": " + res.Status
	var answer struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &answer) == nil {
		msg := strings.TrimSpace(answer.Error)
		if c.token != "" {
			msg = strings.ReplaceAll(msg, c.token, "***")
		}
		if r := []rune(msg); len(r) > maxErrorMessage {
			msg = string(r[:maxErrorMessage]) + "..."
		}
		if msg != "" {
			detail += ": " + msg
		}
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: %s", ErrUnauthorized, detail)
	}
	return fmt.Errorf("listenbrainz: %s", detail)
}

// retryHint reads X-RateLimit-Reset-In (seconds until the limit resets) or
// Retry-After.
func retryHint(h http.Header) time.Duration {
	for _, k := range []string{"X-RateLimit-Reset-In", "Retry-After"} {
		if f, err := strconv.ParseFloat(strings.TrimSpace(h.Get(k)), 64); err == nil && f >= 0 {
			return time.Duration(f * float64(time.Second))
		}
	}
	return 0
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
