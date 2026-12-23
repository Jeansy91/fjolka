package artwork

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/httppace"
)

var (
	// ErrNotFound means the service has nothing for the ID.
	ErrNotFound = errors.New("artwork: not found")
	// ErrNotImage means a download wasn't an image.
	ErrNotImage = errors.New("artwork: not an image")
)

// StatusError is an unexpected HTTP status of a cover source.
type StatusError struct {
	Code   int
	Status string
}

func (e *StatusError) Error() string { return "artwork: " + e.Status }

// userAgent identifies Fjolka to the services.
func userAgent(version string) string {
	if version == "" {
		version = "dev"
	}
	return httppace.UserAgent(version)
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
		return &StatusError{Code: res.StatusCode, Status: res.Status}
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

// flexString decodes a JSON string or number into a string. The Cover Art
// Archive sends image ids as numbers that may exceed 2^53, so the digits are
// kept as text and never go through float64.
type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = flexString(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*s = flexString(n.String())
	return nil
}
