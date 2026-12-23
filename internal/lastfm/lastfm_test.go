package lastfm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(Options{BaseURL: srv.URL + "/2.0/", Interval: -1, Backoff: time.Millisecond, Version: "1.2"})
}

const artistsAnswer = `{"similarartists":{"artist":[
	{"name":"Radiohead","mbid":"A74B1B7F-71A5-4011-9441-D0B5E4122711","match":"1","url":"x"},
	{"name":"Portishead","mbid":"","match":"0.5","url":"y"},
	{"name":"","mbid":"","match":"0.4"}],"@attr":{"artist":"Björk"}}}`

func TestSimilarArtistsByMBIDAndName(t *testing.T) {
	var queries []string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Path != "/2.0/" || r.UserAgent() != "Fjolka/1.2 ( https://github.com/Jeansy91/fjolka )" {
			t.Errorf("request: %s %s", r.URL.Path, r.UserAgent())
		}
		_, _ = w.Write([]byte(artistsAnswer))
	})
	got, err := c.SimilarArtists(context.Background(), "k", "87c5dedd-371d-4a53-9f7f-80522fb7f3cb", "Björk", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "Radiohead" || got[0].MBID != "a74b1b7f-71a5-4011-9441-d0b5e4122711" || got[0].Match != 1 ||
		got[1].MBID != "" || got[1].Match != 0.5 {
		t.Errorf("got %+v", got)
	}
	q := queries[0]
	for _, want := range []string{"method=artist.getsimilar", "api_key=k", "format=json", "mbid=87c5dedd", "autocorrect=1", "limit=100"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %q", q, want)
		}
	}
	if strings.Contains(q, "artist=") {
		t.Errorf("name sent although the MBID was found: %q", q)
	}

	// Without an MBID the name is used.
	queries = nil
	if _, err := c.SimilarArtists(context.Background(), "k", "", "Björk", 100); err != nil || !strings.Contains(queries[0], "artist=Bj%C3%B6rk") {
		t.Errorf("by name: %v %v", queries, err)
	}
}

func TestNotFoundIsEmpty(t *testing.T) {
	var queries []string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(`{"error":6,"message":"The artist you supplied could not be found"}`))
	})
	got, err := c.SimilarArtists(context.Background(), "k", "87c5dedd-371d-4a53-9f7f-80522fb7f3cb", "Björk", 100)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
	if len(queries) != 2 || !strings.Contains(queries[1], "artist=") {
		t.Errorf("should fall back to the name: %v", queries)
	}
	if got, err := c.SimilarTracks(context.Background(), "k", "A", "B", 50); err != nil || len(got) != 0 {
		t.Errorf("tracks: %v, %v", got, err)
	}
}

func TestSimilarTracks(t *testing.T) {
	var q string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"similartracks":{"track":[
			{"name":"Karma Police","mbid":"","match":0.93,"artist":{"name":"Radiohead","mbid":"a74b1b7f-71a5-4011-9441-d0b5e4122711"}},
			{"name":"Roads","match":"0.4","artist":{"name":"Portishead"}}]}}`))
	})
	got, err := c.SimilarTracks(context.Background(), "k", "Björk", "Army of Me", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "Karma Police" || got[0].Artist != "Radiohead" || got[0].Match != 0.93 ||
		got[0].ArtistMBID != "a74b1b7f-71a5-4011-9441-d0b5e4122711" || got[1].Match != 0.4 || got[1].Artist != "Portishead" {
		t.Errorf("got %+v", got)
	}
	for _, want := range []string{"method=track.getsimilar", "artist=Bj%C3%B6rk", "track=Army+of+Me", "limit=50", "autocorrect=1"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %q", q, want)
		}
	}
}

func TestErrors(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":10,"message":"Invalid API key"}`))
	})
	if _, err := c.SimilarTracks(context.Background(), "bad", "A", "B", 5); !errors.Is(err, ErrBadKey) {
		t.Errorf("bad key: %v", err)
	}

	var n atomic.Int32
	c = newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		switch n.Add(1) {
		case 1:
			_, _ = w.Write([]byte(`{"error":29,"message":"Rate limit exceeded"}`))
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(artistsAnswer))
		}
	})
	if got, err := c.SimilarArtists(context.Background(), "k", "", "Björk", 5); err != nil || len(got) != 2 || n.Load() != 3 {
		t.Errorf("retry: %v %v after %d", got, err, n.Load())
	}

	n.Store(0)
	c = newClient(t, func(w http.ResponseWriter, _ *http.Request) { n.Add(1); w.WriteHeader(http.StatusInternalServerError) })
	c.retries = 1
	if _, err := c.SimilarArtists(context.Background(), "k", "", "Björk", 5); !errors.Is(err, ErrUnavailable) || n.Load() != 2 {
		t.Errorf("exhausted: %v after %d", err, n.Load())
	}

	if _, err := c.SimilarArtists(context.Background(), "k", "", "", 5); err != nil {
		t.Errorf("nothing to ask: %v", err)
	}
}

func TestKeyNeverInErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // connection refused
	c := New(Options{BaseURL: url, Interval: -1})
	_, err := c.SimilarArtists(context.Background(), "topsecretkey", "", "Björk", 5)
	if err == nil || strings.Contains(err.Error(), "topsecretkey") {
		t.Errorf("error should exist and not leak the key: %v", err)
	}
}

func TestTopTags(t *testing.T) {
	var queries []string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if strings.Contains(r.URL.RawQuery, "mbid=") {
			_, _ = w.Write([]byte(`{"error":6,"message":"The artist you supplied could not be found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"toptags":{"tag":[{"count":100,"name":"metal","url":"x"},{"count":"41","name":"Thrash Metal"},{"count":3,"name":" "}]}}`))
	})
	got, err := c.TopTags(context.Background(), "k", "87c5dedd-371d-4a53-9f7f-80522fb7f3cb", "Slayer")
	if err != nil || len(got) != 2 || got[0] != (Tag{Name: "metal", Count: 100}) || got[1] != (Tag{Name: "Thrash Metal", Count: 41}) {
		t.Errorf("got %+v %v", got, err)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "method=artist.gettoptags") || !strings.Contains(queries[1], "artist=Slayer") {
		t.Errorf("the name is the fallback for an unknown MBID: %v", queries)
	}
	if got, err := c.TopTags(context.Background(), "k", "", ""); err != nil || got != nil {
		t.Errorf("no ID and no name: %v %v", got, err)
	}
}

func TestRequestsArePaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(artistsAnswer))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Interval: 40 * time.Millisecond})
	start := time.Now()
	for range 3 {
		if _, err := c.SimilarArtists(context.Background(), "k", "", "Björk", 5); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 70*time.Millisecond {
		t.Errorf("three requests took %v, want at least two intervals", d)
	}
}
