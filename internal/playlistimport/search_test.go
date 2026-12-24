package playlistimport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/spotifyaccount/spotifytest"
)

const deezerSearch = `{"data":[
 {"id":11,"title":"Christmas Hits","public":true,"nb_tracks":50,"link":"https://www.deezer.com/playlist/11","picture_medium":"https://cdn.example/m.jpg","picture_big":"https://cdn.example/b.jpg","user":{"id":1,"name":"Ann"}},
 {"id":12,"title":"Secret","public":false,"nb_tracks":3},
 {"id":13,"title":"Bare","picture_big":"http://cdn.example/plain.jpg"},
 {"id":14,"title":"  "},
 {"title":"No id"},
 {"id":11,"title":"Twice"}],"total":6}`

// ytRow is a playlist row of a YouTube Music search; runs are the second column.
func ytRow(browse, title string, runs ...string) string {
	col := func(texts ...string) map[string]any {
		r := []any{}
		for _, t := range texts {
			r = append(r, map[string]any{"text": t})
		}
		return map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": r}}}
	}
	row := map[string]any{"flexColumns": []any{col(title), col(runs...)}}
	if browse != "" {
		row["navigationEndpoint"] = map[string]any{"browseEndpoint": map[string]any{"browseId": browse}}
	}
	b, _ := json.Marshal(map[string]any{"musicResponsiveListItemRenderer": row})
	return string(b)
}

func ytAnswer(kind string, rows ...string) string {
	return `{"contents":{"tabbedSearchResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"` +
		kind + `":{"contents":[` + strings.Join(rows, ",") + `]}}]}}}}]}}}`
}

const ytThumb = `{"musicResponsiveListItemRenderer":{"navigationEndpoint":{"browseEndpoint":{"browseId":"VLPLthumbnail0000001"}},
 "flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Cover only"}]}}}],
 "thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://i.example/s.jpg"},{"url":"https://i.example/l.jpg"}]}}}}}`

func ytSearchStub(t *testing.T, fail func(params string) bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query, Params string
			Context       map[string]any
		}
		if r.URL.Path != "/youtubei/v1/search" || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil || body.Query != "xmas" || body.Context == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if fail != nil && fail(body.Params) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch body.Params {
		case "EgeKAQQoADgBagwQDhAKEAMQBBAJEAU%3D":
			_, _ = io.WriteString(w, ytAnswer("musicShelfRenderer",
				ytRow("VLRDCLAK5uy_featured001", "Featured One", "YouTube Music", " • ", "1,234 songs"),
				ytRow("MPREb_album00000001", "An album", "Somebody"),
				ytRow("", "No link"),
				ytRow("VLshort", "Bad id"),
				ytRow("VLRDCLAK5uy_featured002", "Featured Two", "Playlist", " • ", "Ann", " & ", "Bo", " • ", "1 song")))
		case "EgeKAQQoAEABagwQDhAKEAMQBBAJEAU%3D":
			_, _ = io.WriteString(w, ytAnswer("itemSectionRenderer",
				ytRow("VLPLcommunity000001", "Community One", "Carl", " • ", "1.2M views"),
				ytRow("VLRDCLAK5uy_featured001", "Again", "x"),
				ytThumb))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDeezerSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/search/playlist" || r.URL.Query().Get("limit") != "20":
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Query().Get("q") == "quota":
			_, _ = io.WriteString(w, `{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`)
		case r.URL.Query().Get("q") == "none":
			_, _ = io.WriteString(w, `{"data":[],"total":0}`)
		case r.URL.Query().Get("q") == "gone":
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = io.WriteString(w, deezerSearch)
		}
	}))
	t.Cleanup(srv.Close)
	d := NewDeezer(ProviderOptions{DeezerURL: srv.URL})
	got, err := searchAt(context.Background(), d, 0, "christmas & more")
	want := []Found{
		{Ref: "11", Name: "Christmas Hits", Owner: "Ann", ImageURL: "https://cdn.example/m.jpg", URL: "https://www.deezer.com/playlist/11", TrackCount: 50},
		{Ref: "13", Name: "Bare", URL: "https://www.deezer.com/playlist/13"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v %+v", err, got)
	}
	for _, f := range got {
		if ref, ok := d.Parse(f.URL); !ok || ref != f.Ref {
			t.Errorf("%s does not parse", f.URL)
		}
	}
	if got, err := searchAt(context.Background(), d, 0, "none"); err != nil || len(got) != 0 {
		t.Errorf("none: %v %v", got, err)
	}
	if _, err := searchAt(context.Background(), d, 0, "quota"); !errors.Is(err, ErrRateLimited) {
		t.Errorf("quota: %v", err)
	}
	if _, err := searchAt(context.Background(), d, 0, "gone"); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotFound) {
		t.Errorf("404: %v", err)
	}
}

func TestYTMusicSearch(t *testing.T) {
	ctx := context.Background()
	y := NewYTMusic(ProviderOptions{YTMusicURL: ytSearchStub(t, nil).URL})
	got, err := searchAt(ctx, y, 0, "xmas")
	list := func(id string) string { return "https://music.youtube.com/playlist?list=" + id }
	want := []Found{
		{Ref: "RDCLAK5uy_featured001", Name: "Featured One", Owner: "YouTube Music", TrackCount: 1234, URL: list("RDCLAK5uy_featured001")},
		{Ref: "PLcommunity000001", Name: "Community One", Owner: "Carl", URL: list("PLcommunity000001")},
		{Ref: "RDCLAK5uy_featured002", Name: "Featured Two", Owner: "Ann & Bo", TrackCount: 1, URL: list("RDCLAK5uy_featured002")},
		{Ref: "PLthumbnail0000001", Name: "Cover only", ImageURL: "https://i.example/l.jpg", URL: list("PLthumbnail0000001")},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v\n%+v", err, got)
	}
	for _, f := range got {
		if ref, ok := y.Parse(f.URL); !ok || ref != f.Ref {
			t.Errorf("%s does not parse", f.URL)
		}
	}
	// One of the two requests failing: the other is used.
	one := NewYTMusic(ProviderOptions{YTMusicURL: ytSearchStub(t, func(p string) bool { return p == ytFeaturedPlaylists }).URL})
	if got, err := searchAt(ctx, one, 0, "xmas"); err != nil || len(got) != 3 || got[0].Name != "Community One" {
		t.Errorf("one failing: %v %+v", err, got)
	}
	both := NewYTMusic(ProviderOptions{YTMusicURL: ytSearchStub(t, func(string) bool { return true }).URL})
	if _, err := searchAt(ctx, both, 0, "xmas"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("both failing: %v", err)
	}
	if got := parseYTSearch(map[string]any{}); len(got) != 0 {
		t.Errorf("empty answer: %v", got)
	}
}

// deezerCounting is a search stub that counts, and a service using it.
func deezerCounting(t *testing.T, e *env, hang <-chan struct{}) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if hang != nil {
			select {
			case <-hang:
			case <-r.Context().Done():
			}
			return
		}
		_, _ = io.WriteString(w, deezerSearch)
	}))
	t.Cleanup(srv.Close)
	e.svc.Registry().Register(NewDeezer(ProviderOptions{DeezerURL: srv.URL}))
	return &n
}

func TestSearchCacheAndImportedLists(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	calls := deezerCounting(t, e, nil)
	pid, err := e.pl.Create(ctx, e.anna, "Mine", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO playlist_imports (user_id, playlist_id, provider, external_ref) VALUES ($1, $2, 'deezer', '11')`, e.anna, pid); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Search(ctx, e.anna, "deezer", "  Christmas  Hits ")
	if err != nil || len(got) != 2 || got[0].PlaylistID != pid || got[1].PlaylistID != 0 || got[0].Provider != "deezer" || got[0].ProviderName != "Deezer" {
		t.Fatalf("%v %+v", err, got)
	}
	// The same text is answered from memory, per person without their marks.
	got, err = e.svc.Search(ctx, e.bob, "deezer", "christmas hits")
	if err != nil || len(got) != 2 || got[0].PlaylistID != 0 || calls.Load() != 1 {
		t.Errorf("cached: %v %+v, %d calls", err, got, calls.Load())
	}
	*e.clock = e.clock.Add(searchTTL + time.Second)
	if _, err := e.svc.Search(ctx, e.anna, "deezer", "christmas hits"); err != nil || calls.Load() != 2 {
		t.Errorf("expired: %v, %d calls", err, calls.Load())
	}
	for i := range maxCachedSearches + 10 {
		e.svc.cacheSearch(strings.Repeat("x", i+1), nil)
	}
	if n := len(e.svc.searches); n > maxCachedSearches {
		t.Errorf("%d cached", n)
	}
	// Blank text asks nobody.
	if got, err := e.svc.Search(ctx, e.anna, "deezer", "  "); err != nil || got == nil || len(got) != 0 || calls.Load() != 2 {
		t.Errorf("blank: %v %v", got, err)
	}
}

func TestSearchRefusals(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	calls := deezerCounting(t, e, nil)
	for _, id := range []string{"nonsense", "file", "test"} {
		if _, err := e.svc.Search(ctx, e.anna, id, "x"); !errors.Is(err, ErrNoSearch) {
			t.Errorf("%s: %v", id, err)
		}
	}
	deezer, _ := e.svc.Registry().Get("deezer")
	file, _ := e.svc.Registry().Get("file")
	if a, b := e.svc.SearchState(ctx, e.anna, deezer), e.svc.SearchState(ctx, e.anna, file); a != SearchReady || b != "" {
		t.Errorf("state %q %q", a, b)
	}
	off := New(Options{Pool: e.pool, Playlists: e.pl, Registry: e.svc.Registry()})
	if _, err := off.Search(ctx, e.anna, "deezer", "x"); !errors.Is(err, ErrOffline) || calls.Load() != 0 {
		t.Errorf("offline: %v", err)
	}
	if st := off.SearchState(ctx, e.anna, deezer); st != "" {
		t.Errorf("offline state %q", st)
	}
}

func TestSearchTimeoutAndCancel(t *testing.T) {
	e := newEnv(t)
	hang := make(chan struct{})
	calls := deezerCounting(t, e, hang)
	t.Cleanup(func() { close(hang) })
	old := searchTimeout
	searchTimeout = 50 * time.Millisecond
	t.Cleanup(func() { searchTimeout = old })
	for range 2 { // a failure is not cached
		if _, err := e.svc.Search(context.Background(), e.anna, "deezer", "slow"); !errors.Is(err, ErrUnreachable) {
			t.Errorf("timeout: %v", err)
		}
	}
	if calls.Load() != 2 {
		t.Errorf("%d calls", calls.Load())
	}
	searchTimeout = old
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := e.svc.Search(ctx, e.anna, "deezer", "gone"); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnreachable) {
		t.Errorf("cancel: %v", err)
	}
}

func TestSpotifySearch(t *testing.T) {
	e := newSpotifyEnv(t)
	ctx := context.Background()
	p, _ := e.svc.Registry().Get("spotify")
	if st := e.svc.SearchState(ctx, e.anna, p); st != SearchAccount {
		t.Errorf("state %q", st)
	}
	if _, err := e.svc.Search(ctx, e.anna, "spotify", "xmas"); !errors.Is(err, ErrNeedsAccount) {
		t.Errorf("not connected: %v", err)
	}
	e.connect(e.anna)
	e.stub.Do(func() {
		e.stub.Found = []spotifytest.Playlist{
			{ID: ownID, Name: "Xmas", OwnerID: "jens", Tracks: make([]spotifytest.Track, 4)},
			{ID: foreignID, Name: "Christmas Classics", OwnerID: "spotify"},
			{ID: "bad", Name: "Bad id"},
		}
	})
	if st := e.svc.SearchState(ctx, e.anna, p); st != SearchReady {
		t.Errorf("state %q", st)
	}
	got, err := e.svc.Search(ctx, e.anna, "spotify", "xmas")
	if err != nil || len(got) != 2 || got[0].Ref != ownID || got[0].Owner != "Name of jens" || got[0].TrackCount != 4 ||
		got[0].ImageURL != "https://i.example/"+ownID+".jpg" || got[0].URL != "https://open.spotify.com/playlist/"+ownID || got[1].Ref != foreignID {
		t.Fatalf("%v %+v", err, got)
	}
	// Cached per person: bob has no account and gets nothing of it.
	if _, err := e.svc.Search(ctx, e.anna, "spotify", "XMAS"); err != nil || e.stub.CallCount("/v1/search") != 1 {
		t.Errorf("cache: %v, %d calls", err, e.stub.CallCount("/v1/search"))
	}
	if _, err := e.svc.Search(ctx, e.bob, "spotify", "xmas"); !errors.Is(err, ErrNeedsAccount) {
		t.Errorf("bob: %v", err)
	}
	e.stub.Do(func() { e.stub.Throttle = 100 })
	if _, err := e.svc.Search(ctx, e.anna, "spotify", "other"); !errors.Is(err, ErrRateLimited) {
		t.Errorf("throttled: %v", err)
	}
	// A wait longer than what is left of the search is not started.
	old := searchTimeout
	searchTimeout = time.Second
	t.Cleanup(func() { searchTimeout = old })
	before := e.stub.CallCount("/v1/search")
	if _, err := e.svc.Search(ctx, e.anna, "spotify", "third"); !errors.Is(err, ErrRateLimited) || e.stub.CallCount("/v1/search") != before+1 {
		t.Errorf("throttled with a deadline: %v, %d calls", err, e.stub.CallCount("/v1/search")-before)
	}
}
