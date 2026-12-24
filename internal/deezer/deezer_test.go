package deezer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

func stub(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	safehttp.AllowLoopback = true
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(Options{BaseURL: srv.URL + "/", Timeout: time.Second})
}

func TestSearch(t *testing.T) {
	c := stub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/track" || r.URL.Query().Get("q") != "a & b" || r.URL.Query().Get("limit") != "3" || r.UserAgent() == "" {
			t.Errorf("request: %s %q", r.URL, r.UserAgent())
		}
		_, _ = w.Write([]byte(`{"data":[{"id":7,"title":"Creep","duration":238,"explicit_lyrics":true,
			"artist":{"id":1,"name":"Radiohead"},"album":{"id":9,"title":"Pablo Honey","cover_medium":"https://x/9.jpg"}}]}`))
	})
	got, err := c.SearchTracks(context.Background(), "a & b", 3)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	g := got[0]
	if g.ID.String() != "7" || g.Duration != 238 || !g.Explicit || g.Artist.Name != "Radiohead" || g.Album.ID.String() != "9" || g.Album.Cover != "https://x/9.jpg" {
		t.Errorf("track: %+v", g)
	}
}

func TestSearchFails(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"quota": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`))
		},
		"status": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusBadGateway) },
		"junk":   func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"slow":   func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
	} {
		_, err := stub(t, h).SearchAlbums(context.Background(), "x", 1)
		if !errors.Is(err, ErrUnavailable) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := stub(t, http.NotFound).SearchArtists(ctx, "x", 1); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
