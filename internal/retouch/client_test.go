package retouch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClient(t *testing.T) {
	f := newFake(t)
	c := NewClient(f.srv.URL+"/", nil)
	ctx := context.Background()

	h, err := c.Health(ctx)
	if err != nil || !h.OK || !h.Ready || h.Model != "fake" {
		t.Fatalf("health: %+v %v", h, err)
	}
	img := testImage(t, true)
	d, err := c.Detect(ctx, img)
	if err != nil || d.Width != 100 || d.Height != 80 || len(d.Boxes) != 2 || d.Boxes[0].Score != 0.9 {
		t.Fatalf("detect: %+v %v", d, err)
	}
	out, err := c.Inpaint(ctx, img, Box{X: 10, Y: 10, W: 20, H: 20})
	if err != nil || http.DetectContentType(out) != "image/png" {
		t.Fatalf("inpaint: %d bytes, %v", len(out), err)
	}
	if f.lastBox != (Box{X: 10, Y: 10, W: 20, H: 20}) {
		t.Errorf("box sent: %+v", f.lastBox)
	}
	if _, err := c.Inpaint(ctx, img, Box{X: 90, Y: 10, W: 20, H: 20}); !errors.Is(err, ErrBadBox) {
		t.Errorf("bad box: %v", err)
	}
	if _, err := c.Detect(ctx, []byte("junk")); err == nil || errors.Is(err, ErrBadBox) {
		t.Errorf("junk image: %v", err)
	}
}

func TestClientErrors(t *testing.T) {
	notReady := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer notReady.Close()
	if _, err := NewClient(notReady.URL, nil).Inpaint(context.Background(), []byte("x"), Box{W: 1, H: 1}); !errors.Is(err, ErrNotReady) {
		t.Errorf("503: %v", err)
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	if _, err := NewClient(url, nil).Health(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unreachable: %v", err)
	}

	// A cancelled context ends a slow request.
	block := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := NewClient(slow.URL, nil).Detect(ctx, []byte("x")); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("slow detect: %v after %v", err, time.Since(start))
	}
}
