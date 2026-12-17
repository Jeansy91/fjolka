package artwork

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

func TestFetchRefusesInternalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("GIF89a"))
	}))
	defer srv.Close()
	s := New(Options{Log: slog.Default()})

	safehttp.AllowLoopback = true
	if _, _, err := s.fetch(context.Background(), srv.URL, 1<<20); err != nil {
		t.Fatalf("with loopback allowed: %v", err)
	}
	safehttp.AllowLoopback = false
	s = New(Options{Log: slog.Default()}) // no pooled connection from the first call
	defer func() { safehttp.AllowLoopback = true }()
	_, _, err := s.fetch(context.Background(), srv.URL, 1<<20)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("loopback image URL must be refused, got %v", err)
	}
}
