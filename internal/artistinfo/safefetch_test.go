package artistinfo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDownloadRedirectHostIsRevalidated(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer other.Close()
	var self string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, self+"/img", http.StatusFound)
		case "/img":
			_, _ = w.Write([]byte("x"))
		default:
			http.Redirect(w, r, other.URL+"/img", http.StatusFound)
		}
	}))
	defer srv.Close()
	self = srv.URL
	w := NewWiki(WikiOptions{Delay: -1})
	if _, err := w.Download(context.Background(), srv.URL+"/same", 1<<20); err != nil {
		t.Fatalf("same-host redirect: %v", err)
	}
	_, err := w.Download(context.Background(), srv.URL+"/other", 1<<20)
	if err == nil || !strings.Contains(err.Error(), "unexpected host") {
		t.Fatalf("redirect to another host must be refused, got %v", err)
	}
}
