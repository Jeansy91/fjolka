package artwork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	// ErrNotFound means the service has nothing for the ID.
	ErrNotFound = errors.New("artwork: not found")
	// ErrNotImage means a download wasn't an image.
	ErrNotImage = errors.New("artwork: not an image")
)

// userAgent identifies Fjolka to the services.
func userAgent(version string) string {
	if version == "" {
		version = "dev"
	}
	return "Fjolka/" + version + " ( https://github.com/Jeansy91/fjolka )"
}

// getJSON fetches u and decodes the JSON answer. A 404 is ErrNotFound. The
// URL may carry an API key, so errors never include it.
func getJSON(ctx context.Context, hc *http.Client, ua, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return errors.New("artwork: bad request")
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("artwork: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case res.StatusCode != http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return fmt.Errorf("artwork: %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("artwork: decode answer: %w", err)
	}
	return nil
}

func newHTTP(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &http.Client{Timeout: timeout}
}

// upgrade turns http:// into https:// when the service is reached over
// https; the Cover Art Archive still lists plain http image URLs.
func upgrade(base, u string) string {
	if strings.HasPrefix(base, "https://") && strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}
