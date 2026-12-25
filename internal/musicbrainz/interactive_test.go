package musicbrainz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/httppace"
)

// A person waiting gets a few retries with short pauses, whatever the server says.
func TestInteractiveRetries(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := New(Options{BaseURL: srv.URL, Backoff: time.Millisecond})
	for _, tc := range []struct {
		ctx  context.Context
		want int32
	}{{httppace.Interactive(context.Background()), 5}, {context.Background(), 5}} {
		calls.Store(0)
		_, err := c.SearchArtists(tc.ctx, "x", 1)
		if !errors.Is(err, ErrUnavailable) || calls.Load() != tc.want {
			t.Errorf("%v: %d calls, want %d", err, calls.Load(), tc.want)
		}
	}
}

func TestInteractiveRetryAfterIsCapped(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"artists":[]}`))
	}))
	defer srv.Close()

	start := time.Now()
	_, err := New(Options{BaseURL: srv.URL}).SearchArtists(httppace.Interactive(context.Background()), "x", 1)
	if d := time.Since(start); err != nil || d < interactiveRetryWait || d > interactiveRetryWait+3*time.Second {
		t.Errorf("%v after %v", err, d)
	}
}

func TestInteractiveAttemptTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws/2/recording" { // headers, then silence
			_, _ = w.Write([]byte(`{"recordings":[`))
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	c := New(Options{BaseURL: srv.URL})
	c.interactiveTimeout = 50 * time.Millisecond
	ctx := httppace.Interactive(context.Background())
	_, err1 := c.SearchArtists(ctx, "x", 1)
	_, err2 := c.SearchRecordings(ctx, "x", 1)
	for _, err := range []error{err1, err2} {
		if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want an error of its own", err)
		}
	}
	// The caller's cancellation still is one.
	cctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.SearchArtists(cctx, "x", 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}
