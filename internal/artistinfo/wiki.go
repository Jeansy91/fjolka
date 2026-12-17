// Package artistinfo fills in biographies and photos of artists that have a
// MusicBrainz ID. MusicBrainz links an artist to Wikidata, Wikidata to the
// Wikipedia articles, and the Wikipedia summary has the text and a picture.
// fanart.tv artist thumbnails are preferred over the Wikipedia picture.
package artistinfo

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
	"sync"
	"time"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

const (
	// DefaultWikidataURL is the public Wikidata site.
	DefaultWikidataURL = "https://www.wikidata.org"
	// DefaultWikipediaURL is the Wikipedia address; {lang} is replaced by
	// the language code. A mirror or a test server can use another template.
	DefaultWikipediaURL = "https://{lang}.wikipedia.org"

	maxRetryWait = 2 * time.Minute
	maxJSON      = 8 << 20
)

var (
	// ErrNotFound means the service has nothing for the ID or title.
	ErrNotFound = errors.New("artistinfo: not found")
	// ErrNotImage means a download wasn't an image.
	ErrNotImage = errors.New("artistinfo: not an image")
	// ErrBusy means a Wikimedia service kept answering 429 or 503.
	ErrBusy = errors.New("artistinfo: service busy")
)

// StatusError is an unexpected HTTP answer.
type StatusError struct {
	Code   int
	Status string
}

func (e *StatusError) Error() string { return "artistinfo: " + e.Status }

// WikiOptions configure a Wiki.
type WikiOptions struct {
	WikidataURL  string
	WikipediaURL string
	// UserAgent identifies Fjolka; Wikimedia asks for a descriptive one.
	UserAgent string
	// Delay is the minimum time between two requests (default 400 ms).
	Delay time.Duration
	// Backoff is the wait before the first retry after a 429 or 503 without
	// Retry-After; it doubles each time (default 5 s).
	Backoff time.Duration
	// Retries is how often such an answer is retried (default 3).
	Retries int
	// Timeout for one request (default 30 s).
	Timeout time.Duration
}

// Wiki talks to Wikidata, Wikipedia and the image servers of Wikimedia, one
// request at a time with a small pause in between. It is safe for concurrent
// use; all callers share the pause.
type Wiki struct {
	wikidata  string
	wikipedia string
	ua        string
	http      *http.Client
	// img fetches pictures whose URLs come from upstream data.
	img     *http.Client
	delay   time.Duration
	backoff time.Duration
	retries int

	mu   sync.Mutex
	next time.Time
}

// NewWiki creates the client; empty options mean the public sites.
func NewWiki(o WikiOptions) *Wiki {
	if o.WikidataURL == "" {
		o.WikidataURL = DefaultWikidataURL
	}
	if o.WikipediaURL == "" {
		o.WikipediaURL = DefaultWikipediaURL
	}
	if o.UserAgent == "" {
		o.UserAgent = "Fjolka/dev ( https://github.com/Jeansy91/fjolka )"
	}
	if o.Delay == 0 {
		o.Delay = 400 * time.Millisecond
	}
	if o.Backoff <= 0 {
		o.Backoff = 5 * time.Second
	}
	if o.Retries <= 0 {
		o.Retries = 3
	}
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	w := &Wiki{
		wikidata: strings.TrimRight(o.WikidataURL, "/"), wikipedia: strings.TrimRight(o.WikipediaURL, "/"),
		ua: o.UserAgent, http: &http.Client{Timeout: o.Timeout}, delay: o.Delay, backoff: o.Backoff, retries: o.Retries,
	}
	w.img = safehttp.New(o.Timeout, w.checkImageRedirect)
	return w
}

// checkImageRedirect re-applies the picture allowlist on every hop: Wikimedia
// (or the configured mirror), fanart.tv, or the host the request started at.
func (w *Wiki) checkImageRedirect(req *http.Request, via []*http.Request) error {
	host := strings.ToLower(req.URL.Hostname())
	switch {
	case w.AllowedImage(req.URL.String()),
		host == "fanart.tv", strings.HasSuffix(host, ".fanart.tv"),
		len(via) > 0 && strings.EqualFold(via[0].URL.Host, req.URL.Host):
		return nil
	}
	return fmt.Errorf("artistinfo: redirect to unexpected host %q", host)
}

// pace blocks until the next request may be sent.
func (w *Wiki) pace(ctx context.Context) error {
	if w.delay <= 0 {
		return ctx.Err()
	}
	w.mu.Lock()
	at := w.next
	if now := time.Now(); at.Before(now) {
		at = now
	}
	w.next = at.Add(w.delay)
	w.mu.Unlock()
	if d := time.Until(at); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

// get fetches u and returns at most limit bytes of the body. 429 and 503 are
// retried, waiting for Retry-After when the server sends it. A 404 is
// ErrNotFound.
func (w *Wiki) get(ctx context.Context, u, accept string, limit int64) ([]byte, error) {
	return w.getWith(ctx, w.http, u, accept, limit)
}

func (w *Wiki) getWith(ctx context.Context, hc *http.Client, u, accept string, limit int64) ([]byte, error) {
	wait := w.backoff
	for attempt := 0; ; attempt++ {
		if err := w.pace(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, errors.New("artistinfo: bad request")
		}
		req.Header.Set("User-Agent", w.ua)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		res, err := hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return nil, fmt.Errorf("artistinfo: %w", err)
		}
		switch res.StatusCode {
		case http.StatusOK:
			b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
			res.Body.Close()
			if err != nil {
				return nil, fmt.Errorf("artistinfo: read answer: %w", err)
			}
			if int64(len(b)) > limit {
				return nil, fmt.Errorf("artistinfo: answer larger than %d MB", limit>>20)
			}
			return b, nil
		case http.StatusNotFound:
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
			return nil, ErrNotFound
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		res.Body.Close()
		busy := res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable
		if !busy {
			return nil, &StatusError{Code: res.StatusCode, Status: res.Status}
		}
		if attempt >= w.retries {
			return nil, fmt.Errorf("%w: %s", ErrBusy, res.Status)
		}
		d := wait
		if after := retryAfter(res.Header.Get("Retry-After")); after > 0 {
			d = min(after, maxRetryWait)
		}
		wait *= 2
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// retryAfter reads a Retry-After header in seconds or as an HTTP date.
func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0)
	}
	return 0
}

func (w *Wiki) getJSON(ctx context.Context, u string, out any) error {
	b, err := w.get(ctx, u, "application/json", maxJSON)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("artistinfo: decode answer: %w", err)
	}
	return nil
}

// Download returns an image file of at most limit bytes.
func (w *Wiki) Download(ctx context.Context, u string, limit int64) ([]byte, error) {
	return w.getWith(ctx, w.img, u, "image/*", limit)
}

// Entity is what Fjolka needs from a Wikidata item.
type Entity struct {
	// Titles are the article titles by language code ("de", "en").
	Titles map[string]string
	// Website is the official website (P856), if any.
	Website string
}

// Entity loads a Wikidata item. It returns ErrNotFound for unknown IDs.
func (w *Wiki) Entity(ctx context.Context, qid string) (Entity, error) {
	var r struct {
		Entities map[string]struct {
			Sitelinks map[string]struct {
				Title string `json:"title"`
			} `json:"sitelinks"`
			Claims map[string][]struct {
				Rank     string `json:"rank"`
				Mainsnak struct {
					Datavalue struct {
						Value json.RawMessage `json:"value"`
					} `json:"datavalue"`
				} `json:"mainsnak"`
			} `json:"claims"`
		} `json:"entities"`
	}
	if err := w.getJSON(ctx, w.wikidata+"/wiki/Special:EntityData/"+url.PathEscape(qid)+".json", &r); err != nil {
		return Entity{}, err
	}
	e, ok := r.Entities[qid]
	if !ok { // a redirected item comes back under its new ID
		for _, v := range r.Entities {
			e, ok = v, true
			break
		}
	}
	if !ok {
		return Entity{}, ErrNotFound
	}
	out := Entity{Titles: map[string]string{}}
	for _, lang := range []string{"de", "en"} {
		if t := e.Sitelinks[lang+"wiki"].Title; t != "" {
			out.Titles[lang] = t
		}
	}
	best := ""
	for _, c := range e.Claims["P856"] {
		var v string
		if c.Rank == "deprecated" || json.Unmarshal(c.Mainsnak.Datavalue.Value, &v) != nil {
			continue
		}
		if v = cleanWebsite(v); v != "" && (best == "" || c.Rank == "preferred") {
			best = v
		}
	}
	out.Website = best
	return out, nil
}

// Summary is a Wikipedia article summary.
type Summary struct {
	Title string
	// Extract is the plain-text introduction.
	Extract string
	PageURL string
	// ImageURL is a picture of at most about 1000 px, "" if the article has none.
	ImageURL string
}

// Summary loads the REST summary of an article. It returns ErrNotFound when
// the page is missing or only a disambiguation page.
func (w *Wiki) Summary(ctx context.Context, lang, title string) (Summary, error) {
	var r struct {
		Type    string `json:"type"`
		Title   string `json:"title"`
		Extract string `json:"extract"`
		Thumb   *img   `json:"thumbnail"`
		Orig    *img   `json:"originalimage"`
		URLs    struct {
			Desktop struct {
				Page string `json:"page"`
			} `json:"desktop"`
		} `json:"content_urls"`
	}
	base := strings.ReplaceAll(w.wikipedia, "{lang}", lang)
	u := base + "/api/rest_v1/page/summary/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
	if err := w.getJSON(ctx, u, &r); err != nil {
		return Summary{}, err
	}
	if r.Type == "disambiguation" || strings.TrimSpace(r.Extract) == "" {
		return Summary{}, ErrNotFound
	}
	page := r.URLs.Desktop.Page
	if !isWebURL(page) {
		page = base + "/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
	}
	return Summary{Title: r.Title, Extract: tidyExtract(r.Extract), PageURL: page, ImageURL: pickImage(r.Thumb, r.Orig)}, nil
}

// AllowedImage reports whether u may be downloaded as a Wikipedia picture:
// an https address on Wikimedia, or on the host of a configured mirror.
func (w *Wiki) AllowedImage(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return false
	}
	host := strings.ToLower(p.Hostname())
	if p.Scheme == "https" && (host == "wikimedia.org" || strings.HasSuffix(host, ".wikimedia.org")) {
		return true
	}
	for _, base := range []string{w.wikidata, strings.ReplaceAll(w.wikipedia, "{lang}", "en")} {
		if b, err := url.Parse(base); err == nil && b.Host == p.Host && (p.Scheme == "http" || p.Scheme == "https") {
			return true
		}
	}
	return false
}
