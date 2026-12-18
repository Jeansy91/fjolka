package playlistimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

const (
	// maxBody bounds what is read from one answer of a service.
	maxBody = 16 << 20
	// maxPages bounds paging through one playlist.
	maxPages = 200
	// userAgent looks like a browser: the embed pages and InnerTube answer
	// differently (or not at all) to unknown clients.
	userAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
)

// fetcher does the HTTP of the providers: the checked client of package safehttp,
// bounded answers, and the mapping of status codes to the package's errors.
type fetcher struct {
	client *http.Client
	// hosts, if not nil, are the hosts redirects may lead to.
	hosts func(host string) bool
}

func newFetcher(hosts func(string) bool) *fetcher {
	f := &fetcher{hosts: hosts}
	f.client = safehttp.New(25*time.Second, func(req *http.Request, _ []*http.Request) error {
		if f.hosts != nil && !f.hosts(strings.ToLower(req.URL.Hostname())) {
			return fmt.Errorf("redirect to %s is not allowed", req.URL.Hostname())
		}
		return nil
	})
	return f
}

// do sends the request and returns the body (at most maxBody bytes) and the final URL.
func (f *fetcher) do(req *http.Request) ([]byte, *url.URL, int, error) {
	res, err := f.client.Do(req)
	if err != nil {
		if errors.Is(req.Context().Err(), context.Canceled) {
			return nil, nil, 0, req.Context().Err()
		}
		return nil, nil, 0, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return nil, nil, res.StatusCode, fmt.Errorf("%w: read answer", ErrUnreachable)
	}
	if len(body) > maxBody {
		return nil, nil, res.StatusCode, fmt.Errorf("%w: answer too large", ErrUnreachable)
	}
	return body, res.Request.URL, res.StatusCode, nil
}

// get fetches a URL with GET.
func (f *fetcher) get(ctx context.Context, u string, header http.Header) ([]byte, *url.URL, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "*/*")
	for k, v := range header {
		req.Header[k] = v
	}
	return f.do(req)
}

// statusError maps an HTTP status to the package's errors; nil for 2xx.
func statusError(code int) error {
	switch {
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusNotFound, code == http.StatusForbidden, code == http.StatusUnauthorized, code == http.StatusGone, code == http.StatusBadRequest:
		return ErrNotFound
	case code == http.StatusTooManyRequests:
		return ErrRateLimited
	}
	return fmt.Errorf("%w: HTTP %d", ErrUnreachable, code)
}

// hostIs reports whether host is domain or a subdomain of it.
func hostIs(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// parseURL reads a pasted link; "open.spotify.com/..." without a scheme is
// accepted. Anything that is not http(s) is no link.
func parseURL(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return nil, false
	}
	return u, true
}

// trimDesc shortens a description for the playlist comment.
func trimDesc(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
