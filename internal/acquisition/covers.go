package acquisition

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jeansy91/fjolka/internal/httppace"
	"github.com/jeansy91/fjolka/internal/imaging"
)

// ErrNoCover means the Cover Art Archive has no front image.
var ErrNoCover = errors.New("no cover")

// coverFetcher loads front covers of release groups from the Cover Art
// Archive, so browsers never contact it themselves. Answers are kept in
// memory for a while, so a page of results doesn't ask again on every view.
type coverFetcher struct {
	base string
	ua   string
	http *http.Client
	sem  chan struct{}

	mu    sync.Mutex
	cache map[string]coverEntry
}

type coverEntry struct {
	data []byte
	typ  string
	at   time.Time
}

const (
	coverCacheMax = 300
	coverHitTTL   = 6 * time.Hour
	coverMissTTL  = 30 * time.Minute
	coverMaxBytes = 4 << 20
)

func newCoverFetcher(base, version string) *coverFetcher {
	if base == "" {
		base = "https://coverartarchive.org"
	}
	if version == "" {
		version = "dev"
	}
	return &coverFetcher{
		base: strings.TrimRight(base, "/"), ua: httppace.UserAgent(version),
		http: &http.Client{Timeout: 20 * time.Second}, sem: make(chan struct{}, 4), cache: map[string]coverEntry{},
	}
}

// Cover returns the front image of a release group, 250 or 500 px wide.
// ErrNoCover means there is none; ErrOffline that lookups are off.
func (s *Service) Cover(ctx context.Context, mbid string, size int) ([]byte, string, error) {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return nil, "", err
	}
	if !s.online {
		return nil, "", ErrOffline
	}
	if size != 500 {
		size = 250
	}
	return s.covers.get(ctx, mbid, size)
}

func (c *coverFetcher) get(ctx context.Context, mbid string, size int) ([]byte, string, error) {
	key := fmt.Sprintf("%s/%d", mbid, size)
	c.mu.Lock()
	e, ok := c.cache[key]
	c.mu.Unlock()
	if ok {
		if e.data == nil && time.Since(e.at) < coverMissTTL {
			return nil, "", ErrNoCover
		}
		if e.data != nil && time.Since(e.at) < coverHitTTL {
			return e.data, e.typ, nil
		}
	}
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/release-group/%s/front-%d", c.base, mbid, size), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", c.ua)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("cover art archive: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		c.put(key, coverEntry{at: time.Now()})
		return nil, "", ErrNoCover
	case res.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("cover art archive: %s", res.Status)
	}
	typ := res.Header.Get("Content-Type")
	if typ != "image/jpeg" && typ != "image/png" && typ != "image/webp" {
		return nil, "", fmt.Errorf("cover art archive: unexpected content type %q", typ)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, coverMaxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("cover art archive: %w", err)
	}
	if len(data) > coverMaxBytes {
		return nil, "", fmt.Errorf("cover art archive: image larger than %d bytes", coverMaxBytes)
	}
	if t, ok := imaging.SniffType(data); ok {
		typ = t
	} else {
		return nil, "", errors.New("cover art archive: body is not a jpeg, png or webp image")
	}
	c.put(key, coverEntry{data: data, typ: typ, at: time.Now()})
	return data, typ, nil
}

func (c *coverFetcher) put(key string, e coverEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= coverCacheMax {
		// Drop the oldest entry; the cache is small, a scan is fine.
		var oldest string
		var at time.Time
		for k, v := range c.cache {
			if oldest == "" || v.at.Before(at) {
				oldest, at = k, v.at
			}
		}
		delete(c.cache, oldest)
	}
	c.cache[key] = e
}
