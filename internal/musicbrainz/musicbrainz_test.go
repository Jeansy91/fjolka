package musicbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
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

func TestReleaseLabelsAndISRCs(t *testing.T) {
	var r Release
	err := json.Unmarshal([]byte(`{"barcode":"123","label-info":[{"catalog-number":"XL1","label":{"name":"XL"}},{"label":null}],
	 "media":[{"title":"Live","tracks":[{"recording":{"isrcs":["GBAYE9700001"]}},{"recording":{"isrcs":[{"id":"GBAYE9700002"}]}}]}]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	m := r.Media[0]
	if r.Barcode != "123" || len(r.LabelInfo) != 2 || r.LabelInfo[0].Label.Name != "XL" || r.LabelInfo[0].CatalogNumber != "XL1" || m.Title != "Live" ||
		m.Tracks[0].Recording.ISRCs[0] != "GBAYE9700001" || m.Tracks[1].Recording.ISRCs[0] != "GBAYE9700002" {
		t.Errorf("release: %+v", r)
	}
}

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
			if !strings.Contains(r.URL.RawQuery, "inc=recordings+artist-credits+release-groups+labels+isrcs") {
				t.Errorf("inc not sent as plus-separated list: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(releaseJSON))
		case "/ws/2/artist/a74b1b7f-71a5-4011-9441-d0b5e4122711":
			if !strings.Contains(r.URL.RawQuery, "inc=url-rels+aliases") {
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
	if inc != "recordings artist-credits release-groups labels isrcs" || len(full.Media) != 1 || len(full.Media[0].Tracks) != 2 ||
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

// With recordings MusicBrainz sends fewer releases than asked for, so the next
// page starts after those that came.
func TestReleasesOfGroupWithTracks(t *testing.T) {
	var offsets []string
	total := 5
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if !strings.Contains(r.URL.RawQuery, "inc=media+recordings+artist-credits") || q.Get("release-group") != "rg1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		offsets = append(offsets, q.Get("offset"))
		off, _ := strconv.Atoi(q.Get("offset"))
		var list []string
		for i := off; i < min(off+2, 5); i++ {
			list = append(list, `{"id":"r","status":"Official","media":[{"track-count":1,"data-tracks":[{}],"pregap":{"title":"Hidden"},
				"tracks":[{"title":"One","length":1000,"artist-credit":[{"name":"A"}],"recording":{"id":"rec","video":true,"length":1001}}]}]}`)
		}
		fmt.Fprintf(w, `{"release-count":%d,"releases":[%s]}`, total, strings.Join(list, ","))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})
	rels, complete, err := c.ReleasesOfGroupWithTracks(context.Background(), "rg1")
	if err != nil || !complete || len(rels) != 5 || strings.Join(offsets, ",") != "0,2,4" {
		t.Fatalf("releases: %d %v %v, offsets %v", len(rels), complete, err, offsets)
	}
	m := rels[0].Media[0]
	if tr := m.Tracks[0]; tr.Title != "One" || tr.Length != 1000 || tr.Recording.ID != "rec" || !tr.Recording.Video || CreditName(tr.ArtistCredit) != "A" ||
		m.Pregap == nil || m.Pregap.Title != "Hidden" || len(m.DataTracks) != 1 {
		t.Errorf("medium: %+v", m)
	}
	// An empty page ends it before everything came.
	offsets, total = nil, 9
	if rels, complete, err := c.ReleasesOfGroupWithTracks(context.Background(), "rg1"); err != nil || complete || len(rels) != 5 || len(offsets) != 4 {
		t.Errorf("short: %d %v %v, offsets %v", len(rels), complete, err, offsets)
	}
}

func TestReleaseGroups(t *testing.T) {
	const artist = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	var offsets []string
	var searched string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/ws/2/release-group" && q.Get("artist") == artist:
			if !strings.Contains(r.URL.RawQuery, "inc=artist-credits") || q.Get("limit") != "100" {
				t.Errorf("browse query: %s", r.URL.RawQuery)
			}
			offsets = append(offsets, q.Get("offset"))
			// 130 release groups in two pages.
			start, n := 0, 100
			if q.Get("offset") == "100" {
				start, n = 100, 30
			}
			var b strings.Builder
			for i := start; i < start+n; i++ {
				if i > start {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"id":"00000000-0000-4000-8000-%012d","title":"Release %d","primary-type":"Album","secondary-types":["Live"],"first-release-date":"199%d-05",
				  "artist-credit":[{"name":"Radiohead","joinphrase":"","artist":{"id":%q,"name":"Radiohead"}}]}`, i, i, i%10, artist)
			}
			fmt.Fprintf(w, `{"release-group-count":130,"release-group-offset":%s,"release-groups":[%s]}`, q.Get("offset"), b.String())
		case r.URL.Path == "/ws/2/release-group" && q.Get("artist") != "":
			http.NotFound(w, r)
		case r.URL.Path == "/ws/2/release-group":
			searched = q.Get("query")
			_, _ = w.Write([]byte(`{"count":1,"release-groups":[{"id":"b1392450-e666-3926-a536-22c65f834433","score":100,"title":"OK Computer","primary-type":"Album",
			  "first-release-date":"1997-05-21","artist-credit":[{"name":"Radiohead","artist":{"id":"` + artist + `","name":"Radiohead"}}]}]}`))
		case r.URL.Path == "/ws/2/release-group/b1392450-e666-3926-a536-22c65f834433":
			if !strings.Contains(r.URL.RawQuery, "inc=artist-credits") {
				t.Errorf("lookup query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"id":"b1392450-e666-3926-a536-22c65f834433","title":"OK Computer","primary-type":"Album","first-release-date":"1997-05-21",
			  "artist-credit":[{"name":"Radiohead","artist":{"id":"` + artist + `","name":"Radiohead"}}]}`))
		case r.URL.Path == "/ws/2/artist/"+artist:
			_, _ = w.Write([]byte(`{"id":"` + artist + `","name":"Radiohead","type":"Group","disambiguation":"UK rock band"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})
	ctx := context.Background()

	groups, err := c.ReleaseGroupsOfArtist(ctx, artist)
	if err != nil || len(groups) != 130 {
		t.Fatalf("browse: %d %v", len(groups), err)
	}
	if strings.Join(offsets, ",") != "0,100" {
		t.Errorf("offsets: %v", offsets)
	}
	g := groups[7]
	if g.Title != "Release 7" || g.PrimaryType != "Album" || len(g.SecondaryTypes) != 1 || g.SecondaryTypes[0] != "Live" ||
		g.FirstReleaseDate != "1997-05" || g.Year() != 1997 || CreditName(g.ArtistCredit) != "Radiohead" {
		t.Errorf("release group: %+v", g)
	}

	found, err := c.SearchReleaseGroups(ctx, `releasegroup:`+Quote("OK Computer"), 5)
	if err != nil || len(found) != 1 || found[0].Score != 100 || found[0].Year() != 1997 {
		t.Errorf("search: %v %v", found, err)
	}
	if searched != `releasegroup:"OK Computer"` {
		t.Errorf("query %q", searched)
	}

	one, err := c.ReleaseGroupByID(ctx, "b1392450-e666-3926-a536-22c65f834433")
	if err != nil || one.Title != "OK Computer" || CreditName(one.ArtistCredit) != "Radiohead" {
		t.Errorf("lookup: %+v %v", one, err)
	}
	a, err := c.ArtistByID(ctx, artist)
	if err != nil || a.Name != "Radiohead" || a.Type != "Group" || a.Disambiguation != "UK rock band" {
		t.Errorf("artist: %+v %v", a, err)
	}
	if _, err := c.ArtistByID(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown artist: %v", err)
	}
	if _, err := c.ReleaseGroupsOfArtist(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown artist browse: %v", err)
	}
	if (ReleaseGroup{}).Year() != 0 {
		t.Error("empty date should have no year")
	}
}

func TestReleasesOfGroupWithMedia(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "inc=media+artist-credits") || r.URL.Query().Get("release-group") != "rg1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"release-count":1,"releases":[{"id":"r1","title":"OK Computer","status":"Official",
			"media":[{"position":1,"format":"CD","track-count":12},{"position":2,"format":"CD","track-count":3}]}]}`))
	}))
	defer srv.Close()
	rels, err := New(Options{BaseURL: srv.URL}).ReleasesOfGroupWithMedia(context.Background(), "rg1")
	if err != nil || len(rels) != 1 || rels[0].Tracks() != 15 || len(rels[0].Media) != 2 || rels[0].Media[1].Format != "CD" {
		t.Errorf("releases: %+v %v", rels, err)
	}
}

func TestSearchRecordings(t *testing.T) {
	var got url.Values
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, path = r.URL.Query(), r.URL.Path
		_, _ = w.Write([]byte(`{"count":1,"recordings":[{"id":"r1","title":"Karma Police","length":261000,"score":100,
			"first-release-date":"1997-05-21",
			"artist-credit":[{"name":"Radiohead","joinphrase":"","artist":{"id":"a1","name":"Radiohead"}}],
			"releases":[{"id":"rel1","title":"OK Computer","status":"Official","date":"1997-05-21",
				"release-group":{"id":"rg1","title":"OK Computer","primary-type":"Album","secondary-types":[]}}]}]}`))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})
	recs, err := c.SearchRecordings(context.Background(), `recording:"Karma Police"`, 5)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/ws/2/recording" || got.Get("limit") != "5" || got.Get("fmt") != "json" || got.Get("query") != `recording:"Karma Police"` {
		t.Errorf("request: %s %v", path, got)
	}
	if len(recs) != 1 {
		t.Fatalf("recordings: %+v", recs)
	}
	r := recs[0]
	if r.ID != "r1" || r.Length != 261000 || r.Score != 100 || r.FirstReleaseDate != "1997-05-21" || CreditName(r.ArtistCredit) != "Radiohead" {
		t.Errorf("recording: %+v", r)
	}
	if len(r.Releases) != 1 || r.Releases[0].ReleaseGroup.ID != "rg1" || r.Releases[0].ReleaseGroup.PrimaryType != "Album" || r.Releases[0].Status != "Official" {
		t.Errorf("releases: %+v", r.Releases)
	}
}

func TestRecordingsByISRC(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		_, _ = w.Write([]byte(`{"recordings":[{"id":"22222222-0000-4000-8000-000000000001","title":"Airbag","length":284000,"score":100}]}`))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})
	recs, err := c.RecordingsByISRC(context.Background(), "gb-aye-97-00001")
	if err != nil || len(recs) != 1 || recs[0].Title != "Airbag" {
		t.Fatalf("%v %+v", err, recs)
	}
	if query != "isrc:GBAYE9700001" {
		t.Errorf("query %q", query)
	}
	for _, bad := range []string{"", "short", `GBAYE97000" OR x`, "GBAYE970000!"} {
		if _, err := c.RecordingsByISRC(context.Background(), bad); !errors.Is(err, ErrBadISRC) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestArtistGenres(t *testing.T) {
	const withGenres = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	const onlyTags = "b74b1b7f-71a5-4011-9441-d0b5e4122711"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "inc=genres+tags") {
			t.Errorf("inc not sent as plus-separated list: %s", r.URL.RawQuery)
		}
		switch r.URL.Path {
		case "/ws/2/artist/" + withGenres:
			_, _ = w.Write([]byte(`{"id":"x","genres":[{"name":"art rock","count":3},{"name":"alternative rock","count":11}],
			 "tags":[{"name":"seen live","count":50}]}`))
		case "/ws/2/artist/" + onlyTags:
			_, _ = w.Write([]byte(`{"id":"x","genres":[],"tags":[{"name":"british","count":0},{"name":"metal","count":4}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})

	got, err := c.ArtistGenres(context.Background(), withGenres)
	if err != nil || len(got) != 2 || got[0].Name != "alternative rock" || got[0].Count != 11 {
		t.Errorf("genres: %+v %v", got, err)
	}
	got, err = c.ArtistGenres(context.Background(), onlyTags)
	if err != nil || len(got) != 1 || got[0].Name != "metal" {
		t.Errorf("tags as fallback: %+v %v", got, err)
	}
	if _, err := c.ArtistGenres(context.Background(), "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}

// A short Retry-After doesn't replace the growing back-off.
func TestRetryAfterKeepsTheBackoff(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= 2 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"artists":[]}`))
	}))
	defer srv.Close()
	start := time.Now()
	if _, err := New(Options{BaseURL: srv.URL, Backoff: 800 * time.Millisecond}).SearchArtists(context.Background(), "x", 1); err != nil {
		t.Fatal(err)
	}
	// 1 s, then 1.6 s.
	if d := time.Since(start); d < 2600*time.Millisecond {
		t.Errorf("waited %v", d)
	}
}
