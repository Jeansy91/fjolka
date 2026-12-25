// Package retouch removes the "Parental Advisory" logo from album covers with
// the optional retouch service (see docs/retouch.md). The service detects the
// logo and paints over it; this package stores the proposals, lets an admin
// review them and applies them only after confirmation. The original cover is
// always kept and can be restored.
package retouch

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
	"time"
)

var (
	// ErrBadBox means the service rejected the rectangle (HTTP 422).
	ErrBadBox = errors.New("retouch: the box is not valid for this image")
	// ErrNotReady means the service is up but still loading its model (HTTP 503).
	ErrNotReady = errors.New("retouch: the service is not ready")
	// ErrUnavailable means the service can't be reached.
	ErrUnavailable = errors.New("retouch: the service is unavailable")
)

const (
	detectTimeout  = 30 * time.Second
	inpaintTimeout = 5 * time.Minute
	healthTimeout  = 3 * time.Second
	// maxImage is the largest image the service accepts.
	maxImage = 20 << 20
	// maxResult limits what is read back from the service.
	maxResult = 64 << 20
)

// Box is a rectangle in pixels of the original image. Score is the detector's
// confidence between 0 and 1; it is zero for boxes drawn by hand.
type Box struct {
	X     int     `json:"x"`
	Y     int     `json:"y"`
	W     int     `json:"w"`
	H     int     `json:"h"`
	Score float64 `json:"score"`
}

// Detection is the answer of /detect.
type Detection struct {
	Width  int   `json:"width"`
	Height int   `json:"height"`
	Boxes  []Box `json:"boxes"`
}

// Health is the answer of /health.
type Health struct {
	OK    bool   `json:"ok"`
	Ready bool   `json:"ready"`
	Model string `json:"model"`
	// Detector is the version of the logo detector; older services leave it out.
	Detector int `json:"detector"`
}

// Client talks to the retouch service over HTTP.
type Client struct {
	base string
	http *http.Client
}

// NewClient returns a client for the service at baseURL. A nil hc uses a
// client without an overall timeout; every call sets its own.
func NewClient(baseURL string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), http: hc}
}

func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, q url.Values, body []byte) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxResult))
	if err != nil {
		return nil, res.StatusCode, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return b, res.StatusCode, nil
}

// serviceError turns an unexpected status into an error.
func serviceError(op string, status int, body []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil {
		msg = e.Error
	}
	switch status {
	case http.StatusUnprocessableEntity:
		if msg != "" {
			return fmt.Errorf("%w: %s", ErrBadBox, msg)
		}
		return ErrBadBox
	case http.StatusServiceUnavailable:
		return ErrNotReady
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return fmt.Errorf("retouch: %s: %d %s", op, status, msg)
}

// Health asks whether the service is up and has loaded its model.
func (c *Client) Health(ctx context.Context) (Health, error) {
	b, status, err := c.do(ctx, healthTimeout, http.MethodGet, "/health", nil, nil)
	if err != nil {
		return Health{}, err
	}
	if status != http.StatusOK {
		return Health{}, serviceError("health", status, b)
	}
	var h Health
	if err := json.Unmarshal(b, &h); err != nil {
		return Health{}, fmt.Errorf("retouch: health: bad answer: %w", err)
	}
	return h, nil
}

// Detect looks for logos in img (JPEG, PNG or WebP). Boxes come best first.
func (c *Client) Detect(ctx context.Context, img []byte) (Detection, error) {
	if len(img) > maxImage {
		return Detection{}, errors.New("retouch: cover is larger than 20 MiB")
	}
	b, status, err := c.do(ctx, detectTimeout, http.MethodPost, "/detect", nil, img)
	if err != nil {
		return Detection{}, err
	}
	if status != http.StatusOK {
		return Detection{}, serviceError("detect", status, b)
	}
	var d Detection
	if err := json.Unmarshal(b, &d); err != nil {
		return Detection{}, fmt.Errorf("retouch: detect: bad answer: %w", err)
	}
	return d, nil
}

// Inpaint paints over box and returns the image (PNG) with the same size.
func (c *Client) Inpaint(ctx context.Context, img []byte, box Box) ([]byte, error) {
	if len(img) > maxImage {
		return nil, errors.New("retouch: cover is larger than 20 MiB")
	}
	q := url.Values{"x": {strconv.Itoa(box.X)}, "y": {strconv.Itoa(box.Y)}, "w": {strconv.Itoa(box.W)}, "h": {strconv.Itoa(box.H)}}
	b, status, err := c.do(ctx, inpaintTimeout, http.MethodPost, "/inpaint", q, img)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, serviceError("inpaint", status, b)
	}
	return b, nil
}
