package musicbrainz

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

const searchJSON = `{"created":"2026-12-01T10:00:00.000Z","count":2,"offset":0,"releases":[
 {"id":"b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0001","score":100,"status":"Official","title":"OK Computer",
  "artist-credit":[{"name":"Radiohead","artist":{"id":"a74b1b7f-71a5-4011-9441-d0b5e4122711","name":"Radiohead","sort-name":"Radiohead"}}],
  "release-group":{"id":"b1392450-e666-3926-a536-22c65f834433","primary-type":"Album","title":"OK Computer"},
  "date":"1997-05-21","country":"GB","track-count":12,"media":[{"format":"CD","disc-count":1,"track-count":12}]},
 {"id":"b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0002","score":92,"title":"OK Computer",
  "artist-credit":[{"name":"Radiohead","joinphrase":"","artist":{"id":"a74b1b7f-71a5-4011-9441-d0b5e4122711","name":"Radiohead"}}],
  "release-group":{"id":"b1392450-e666-3926-a536-22c65f834433","title":"OK Computer"},"track-count":12}]}`

const releaseJSON = `{"id":"b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0001","title":"OK Computer","date":"1997-05-21",
 "artist-credit":[{"name":"Radiohead","artist":{"id":"a74b1b7f-71a5-4011-9441-d0b5e4122711","name":"Radiohead"}}],
 "release-group":{"id":"b1392450-e666-3926-a536-22c65f834433","title":"OK Computer","primary-type":"Album"},
 "media":[{"position":1,"format":"CD","track-count":2,"tracks":[
  {"id":"11111111-0000-4000-8000-000000000001","position":1,"number":"1","title":"Airbag","length":284000,
   "artist-credit":[{"name":"Radiohead","artist":{"id":"a74b1b7f-71a5-4011-9441-d0b5e4122711","name":"Radiohead"}}],
   "recording":{"id":"22222222-0000-4000-8000-000000000001","title":"Airbag","length":284000}},
  {"id":"11111111-0000-4000-8000-000000000002","position":2,"number":"2","title":"Paranoid Android","length":383000,
   "recording":{"id":"22222222-0000-4000-8000-000000000002","title":"Paranoid Android"}}]}]}`

func TestClient(t *testing.T) {
	var agent, query, inc string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agent = r.Header.Get("User-Agent")
		if r.URL.Query().Get("fmt") != "json" {
			t.Errorf("fmt missing: %s", r.URL)
		}
		switch r.URL.Path {
		case "/ws/2/release":
			query = r.URL.Query().Get("query")
			_, _ = w.Write([]byte(searchJSON))
		case "/ws/2/release/b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0001":
			inc = r.URL.Query().Get("inc")
			if !strings.Contains(r.URL.RawQuery, "inc=recordings+artist-credits+release-groups") {
				t.Errorf("inc not sent as plus-separated list: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(releaseJSON))
		case "/ws/2/artist/a74b1b7f-71a5-4011-9441-d0b5e4122711":
			if !strings.Contains(r.URL.RawQuery, "inc=url-rels") {
				t.Errorf("inc missing: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"id":"a74b1b7f-71a5-4011-9441-d0b5e4122711","name":"Radiohead","relations":[
			 {"type":"wikidata","url":{"resource":"https://www.wikidata.org/wiki/Q44190"}},
			 {"type":"official homepage","url":{"resource":"https://radiohead.com/"}}]}`))
		case "/ws/2/artist":
			_, _ = w.Write([]byte(`{"count":1,"artists":[{"id":"a74b1b7f-71a5-4011-9441-d0b5e4122711","score":100,"name":"Radiohead","type":"Group"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL + "/", Version: "1.2.3"})
	ctx := context.Background()

	rels, err := c.SearchReleases(ctx, `release:`+Quote("OK Computer"), 5)
	if err != nil || len(rels) != 2 {
		t.Fatalf("search: %v %v", rels, err)
	}
	if want := "Fjolka/1.2.3 ( https://github.com/Jeansy91/fjolka )"; agent != want {
		t.Errorf("user agent %q", agent)
	}
	if query != `release:"OK Computer"` {
		t.Errorf("query %q", query)
	}
	r := rels[0]
	if r.ID == "" || r.Score != 100 || r.Year() != 1997 || r.Tracks() != 12 || r.ReleaseGroup.ID == "" ||
		CreditName(r.ArtistCredit) != "Radiohead" {
		t.Errorf("release: %+v", r)
	}

	full, err := c.Release(ctx, "b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0001")
	if err != nil {
		t.Fatal(err)
	}
	if inc != "recordings artist-credits release-groups" || len(full.Media) != 1 || len(full.Media[0].Tracks) != 2 ||
		full.Media[0].Tracks[1].Recording.ID != "22222222-0000-4000-8000-000000000002" || full.Tracks() != 2 {
		t.Errorf("lookup: %+v", full)
	}

	artists, err := c.SearchArtists(ctx, "artist:"+Quote("Radiohead"), 5)
	if err != nil || len(artists) != 1 || artists[0].Score != 100 {
		t.Errorf("artists: %v %v", artists, err)
	}

	withLinks, err := c.ArtistWithLinks(ctx, "a74b1b7f-71a5-4011-9441-d0b5e4122711")
	if err != nil || len(withLinks.Relations) != 2 || withLinks.Relations[0].Type != "wikidata" ||
		withLinks.Relations[0].URL.Resource != "https://www.wikidata.org/wiki/Q44190" {
		t.Errorf("artist links: %+v %v", withLinks, err)
	}

	if _, err := c.Release(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}

func TestQuote(t *testing.T) {
	if got := Quote(`Say "Hi" \ there`); got != `"Say \"Hi\" \\ there"` {
		t.Errorf("got %s", got)
	}
}

func TestRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			_, _ = w.Write([]byte(`{"artists":[]}`))
		}
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Backoff: 5 * time.Millisecond})
	start := time.Now()
	if _, err := c.SearchArtists(context.Background(), "x", 1); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls: %d", calls.Load())
	}
	if time.Since(start) < time.Second {
		t.Errorf("Retry-After not respected: %v", time.Since(start))
	}
}

func TestGivesUpAndCancels(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Backoff: time.Millisecond, Retries: 2})
	if _, err := c.SearchArtists(context.Background(), "x", 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("want ErrUnavailable, got %v", err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls: %d", calls.Load())
	}

	slow := New(Options{BaseURL: srv.URL, Backoff: time.Hour})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := slow.SearchArtists(ctx, "x", 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want deadline, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("cancel did not interrupt the back-off")
	}

	// Other errors are not retried.
	calls.Store(0)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "no", http.StatusBadRequest)
	}))
	defer bad.Close()
	if _, err := New(Options{BaseURL: bad.URL}).SearchArtists(context.Background(), "x", 1); err == nil || errors.Is(err, ErrUnavailable) || calls.Load() != 1 {
		t.Errorf("400: %v after %d calls", err, calls.Load())
	}
}

func TestRateLimit(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"artists":[]}`))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Interval: 100 * time.Millisecond})
	start := time.Now()
	for range 4 {
		if _, err := c.SearchArtists(context.Background(), "x", 1); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 280*time.Millisecond {
		t.Errorf("4 requests took %v, limit not applied", d)
	}
}

func TestReleasesOfGroup(t *testing.T) {
	var offsets []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/ws/2/release" || q.Get("release-group") != "rg1" || q.Get("limit") != "100" {
			t.Errorf("unexpected request %s", r.URL)
		}
		offsets = append(offsets, q.Get("offset"))
		// 150 releases in two pages.
		var b strings.Builder
		n := 100
		if q.Get("offset") == "100" {
			n = 50
		}
		b.WriteString(`{"release-count":150,"release-group-offset":0,"releases":[`)
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`{"id":"r` + q.Get("offset") + `-` + strings.Repeat("x", i%3) + `","status":"Official","country":"US","date":"2017-04-14",` +
				`"disambiguation":"clean","packaging":"Jewel Case","cover-art-archive":{"artwork":true,"front":true,"back":false,"count":2}}`)
		}
		b.WriteString(`]}`)
		_, _ = w.Write([]byte(b.String()))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})
	rels, err := c.ReleasesOfGroup(context.Background(), "rg1")
	if err != nil || len(rels) != 150 {
		t.Fatalf("releases: %d %v", len(rels), err)
	}
	if strings.Join(offsets, ",") != "0,100" {
		t.Errorf("offsets %v", offsets)
	}
	r := rels[0]
	if r.Disambiguation != "clean" || r.Country != "US" || !r.CoverArt.Front || r.CoverArt.Count != 2 || r.Packaging != "Jewel Case" {
		t.Errorf("release: %+v", r)
	}
}
