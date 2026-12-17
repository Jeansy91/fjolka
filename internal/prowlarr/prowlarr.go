// Package prowlarr is a small client for the Prowlarr API (v1): it searches
// the indexers Prowlarr manages and downloads the .torrent or .nzb of a
// result, so Fjolka can hand it to a download client itself.
//
// Prowlarr is a service the admin runs, so its address is configured, not
// fixed. API keys travel in the X-Api-Key header; error messages never
// contain a URL, because the download links Prowlarr hands out carry the key.
package prowlarr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Newznab categories for music.
const (
	CategoryAudio = 3000
)

var (
	// ErrUnauthorized means Prowlarr rejected the API key.
	ErrUnauthorized = errors.New("prowlarr: API key rejected")
	// ErrNotProwlarr means the address answered, but not like Prowlarr.
	ErrNotProwlarr = errors.New("prowlarr: unexpected answer, is this the address of Prowlarr?")
	// ErrBadRelease means a downloaded file isn't a .torrent or .nzb.
	ErrBadRelease = errors.New("prowlarr: the indexer returned something that is not a torrent or nzb")
)

// Options configure a Client.
type Options struct {
	BaseURL string
	APIKey  string
	// Version is shown in the User-Agent.
	Version string
	// Timeout of one request; searches can take a while because Prowlarr
	// asks every indexer. Default 90 seconds.
	Timeout time.Duration
	// Interval is the minimum time between two searches (default 1 second),
	// so a queue of wanted albums doesn't hammer the indexers.
	Interval time.Duration
}

// Client talks to one Prowlarr. It is safe for concurrent use; searches
// share a rate limit.
type Client struct {
	base string
	key  string
	ua   string
	http *http.Client

	interval time.Duration
	mu       sync.Mutex
	next     time.Time
}

// New makes a client. BaseURL is the address of Prowlarr, for example http://prowlarr:9696.
func New(o Options) *Client {
	if o.Timeout <= 0 {
		o.Timeout = 90 * time.Second
	}
	if o.Interval < 0 {
		o.Interval = 0
	} else if o.Interval == 0 {
		o.Interval = time.Second
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	return &Client{
		base: strings.TrimRight(strings.TrimSpace(o.BaseURL), "/"),
		key:  o.APIKey,
		ua:   "Fjolka/" + o.Version,
		http: &http.Client{
			Timeout: o.Timeout,
			// A magnet redirect can't be followed; Fetch reads it from the answer.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return http.ErrUseLastResponse
				}
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				return nil
			},
		},
		interval: o.Interval,
	}
}

// Category is a Newznab category of a release.
type Category struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Release is one search result.
type Release struct {
	GUID      string `json:"guid"`
	Title     string `json:"title"`
	Size      int64  `json:"size"`
	Indexer   string `json:"indexer"`
	IndexerID int    `json:"indexerId"`
	// Protocol is "torrent" or "usenet".
	Protocol string `json:"protocol"`
	// DownloadURL is Prowlarr's own link; it contains the API key and must
	// never be shown to anybody.
	DownloadURL string     `json:"downloadUrl"`
	MagnetURL   string     `json:"magnetUrl"`
	InfoHash    string     `json:"infoHash"`
	Seeders     *int       `json:"seeders"`
	Leechers    *int       `json:"leechers"`
	PublishDate time.Time  `json:"publishDate"`
	Categories  []Category `json:"categories"`
}

// CategoryIDs lists the IDs of the release's categories.
func (r Release) CategoryIDs() []int {
	ids := make([]int, 0, len(r.Categories))
	for _, c := range r.Categories {
		ids = append(ids, c.ID)
	}
	return ids
}

// Torrent reports whether the release is a torrent.
func (r Release) Torrent() bool { return r.Protocol == "torrent" }

// Indexer is an indexer configured in Prowlarr.
type Indexer struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Enable   bool   `json:"enable"`
	Protocol string `json:"protocol"`
}

// Search asks every indexer for query in the given categories (3000 is all
// of music; indexers map the sub categories 3010 MP3 and 3040 Lossless).
func (c *Client) Search(ctx context.Context, query string, categories ...int) ([]Release, error) {
	if len(categories) == 0 {
		categories = []int{CategoryAudio}
	}
	q := url.Values{"query": {query}, "type": {"search"}}
	for _, cat := range categories {
		q.Add("categories", strconv.Itoa(cat))
	}
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	var out []Release
	if err := c.getJSON(ctx, "/api/v1/search?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Indexers lists the configured indexers. It is the connection test: it
// needs a valid API key, unlike the status page.
func (c *Client) Indexers(ctx context.Context) ([]Indexer, error) {
	var out []Indexer
	if err := c.getJSON(ctx, "/api/v1/indexer", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// wait paces searches.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := c.next
	if at.Before(now) {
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
	return nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	if c.base == "" {
		return errors.New("prowlarr: no address configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.ua)
	res, err := c.http.Do(req)
	if err != nil {
		return cleanError(err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return ErrUnauthorized
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("prowlarr: answered %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return cleanError(err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return ErrNotProwlarr
	}
	return nil
}

// File is a downloaded release: the bytes of a .torrent or .nzb, or a magnet link.
type File struct {
	Data   []byte
	Magnet string
}

// maxFile caps a .torrent or .nzb; real ones are a few megabytes at most.
const maxFile = 32 << 20

// Fetch downloads the release through Prowlarr. A torrent can come back as
// a magnet link, which Prowlarr signals by redirecting to it.
func (c *Client) Fetch(ctx context.Context, r Release) (File, error) {
	switch {
	case r.DownloadURL != "":
		return c.fetch(ctx, r)
	case r.MagnetURL != "":
		return File{Magnet: r.MagnetURL}, nil
	}
	return File{}, errors.New("prowlarr: the release has no download link")
}

func (c *Client) fetch(ctx context.Context, r Release) (File, error) {
	u, err := url.Parse(r.DownloadURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		if strings.HasPrefix(r.DownloadURL, "magnet:") {
			return File{Magnet: r.DownloadURL}, nil
		}
		return File{}, errors.New("prowlarr: bad download link")
	}
	// Prowlarr builds the link from the address it was reached at, which may
	// differ from what is configured here (proxies, container names).
	if b, err := url.Parse(c.base); err == nil && b.Host != "" {
		u.Scheme, u.Host = b.Scheme, b.Host
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return File{}, err
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("User-Agent", c.ua)
	res, err := c.http.Do(req)
	if err != nil {
		return File{}, cleanError(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		if loc := res.Header.Get("Location"); strings.HasPrefix(loc, "magnet:") {
			return File{Magnet: loc}, nil
		}
	}
	if res.StatusCode != http.StatusOK {
		return File{}, fmt.Errorf("prowlarr: download answered %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxFile+1))
	if err != nil {
		return File{}, cleanError(err)
	}
	if len(data) > maxFile {
		return File{}, ErrBadRelease
	}
	if !looksLike(data, r.Protocol) {
		return File{}, ErrBadRelease
	}
	return File{Data: data}, nil
}

// looksLike checks the first bytes: bencoded dictionaries start with "d",
// NZB files are XML with an <nzb element.
func looksLike(data []byte, protocol string) bool {
	if protocol == "usenet" {
		head := data
		if len(head) > 2048 {
			head = head[:2048]
		}
		return bytes.Contains(bytes.ToLower(head), []byte("<nzb"))
	}
	return len(data) > 2 && data[0] == 'd'
}

// cleanError removes the URL, and with it the API key, from transport errors.
func cleanError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if errors.Is(ue.Err, context.DeadlineExceeded) || ue.Timeout() {
			return errors.New("prowlarr: timeout")
		}
		return fmt.Errorf("prowlarr: %w", ue.Err)
	}
	return err
}
