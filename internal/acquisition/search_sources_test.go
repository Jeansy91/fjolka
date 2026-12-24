package acquisition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/deezer"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/safehttp"
)

func mbCalls(e *env) int {
	return e.mb.count("artist-search") + e.mb.count("group-search") + e.mb.count("recording-search")
}

// A repeated search costs no request, but the states are read again.
func TestSearchIsCached(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	opt := SearchOptions{Limit: 8, Songs: true}
	first, err := e.svc.Search(ctx, "radiohead", opt)
	if err != nil || mbCalls(e) != 3 {
		t.Fatalf("first: %v, %d calls", err, mbCalls(e))
	}
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title) VALUES ($1, 'Kid A')`, kidA)
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	again, err := e.svc.Search(ctx, "radiohead", opt)
	if err != nil || mbCalls(e) != 3 {
		t.Fatalf("again: %v, %d calls", err, mbCalls(e))
	}
	if got := statuses(first.Albums); got != "OK Computer=none,Kid A=none" {
		t.Errorf("first: %s", got)
	}
	if got := statuses(again.Albums); got != "OK Computer=library,Kid A=wanted" {
		t.Errorf("again: %s", got)
	}
	if again.Artists[0].LibraryID == nil || len(again.Songs) != len(first.Songs) || again.Songs[0].Album.Status != StatusLibrary {
		t.Errorf("again: %+v %+v", again.Artists, again.Songs[0].Album)
	}
	*e.now = e.now.Add(searchTTL + time.Minute)
	if _, err := e.svc.Search(ctx, "radiohead", opt); err != nil || mbCalls(e) != 6 {
		t.Errorf("after the TTL: %v, %d calls", err, mbCalls(e))
	}
}

func TestSearchCacheEvictsOldest(t *testing.T) {
	var c searchCache
	at := time.Now()
	for i := range maxSearches + 1 {
		c.put(cacheKey("k", fmt.Sprint(i), 1), at.Add(time.Duration(i)), i)
	}
	var v int
	if len(c.entries) != maxSearches || c.get(cacheKey("k", "0", 1), at, &v) || !c.get(cacheKey("k", "1", 1), at, &v) || v != 1 {
		t.Errorf("%d entries, got %d", len(c.entries), v)
	}
}

func TestSearchBroad(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	for _, c := range []struct{ kind, query string }{
		{library.SearchArtists, "(artist:ok OR alias:ok OR sortname:ok)"},
		{library.SearchAlbums, "(releasegroup:ok OR artist:ok)"},
		{library.SearchTracks, "(recording:ok OR artist:ok)"},
	} {
		before := len(e.mb.queries)
		if _, err := e.svc.Search(ctx, "ok", SearchOptions{Limit: 8, Kind: c.kind, Broad: true}); err != nil {
			t.Fatal(err)
		}
		if got := e.mb.queries[before:]; len(got) != 1 || got[0] != c.query {
			t.Errorf("%s: queries %q", c.kind, got)
		}
	}
}

const deezerArtistsJSON = `{"data":[{"id":399,"name":"Radiohead","picture_medium":"https://img/a.jpg"},{"id":5,"name":"Radio Heads","picture_medium":""}]}`

const deezerAlbumsJSON = `{"data":[
 {"id":1,"title":"OK Computer","cover_medium":"https://img/1.jpg","record_type":"album","explicit_lyrics":false,"artist":{"name":"Radiohead"}},
 {"id":2,"title":"OK Computer (Explicit)","cover_medium":"https://img/2.jpg","record_type":"album","explicit_lyrics":true,"artist":{"name":"Radiohead"}},
 {"id":3,"title":"Kid A","record_type":"album","artist":{"name":"Radiohead"}},
 {"id":4,"title":"Creep","record_type":"single","artist":{"name":"Radiohead"}},
 {"id":5,"title":"Greatest","record_type":"compile","artist":{"name":"Somebody"}},
 {"id":6,"title":"Amnesiac","record_type":"ep","artist":{"name":"Radiohead"}}]}`

const deezerTracksJSON = `{"data":[
 {"id":11,"title":"Karma Police","duration":261,"artist":{"name":"Radiohead"},"album":{"id":1,"title":"OK Computer","cover_medium":"https://img/1.jpg"}},
 {"id":12,"title":"Creep","duration":238,"explicit_lyrics":true,"artist":{"name":"Radiohead"},"album":{"id":7,"title":"Pablo Honey"}}]}`

// newDeezerEnv is newEnv with a Deezer stub; it counts the requests.
func newDeezerEnv(t *testing.T) (*env, *atomic.Int32, *atomic.Bool) {
	t.Helper()
	safehttp.AllowLoopback = true
	e := newEnv(t, true)
	calls, down := &atomic.Int32{}, &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if down.Load() {
			_, _ = w.Write([]byte(`{"error":{"message":"Quota limit exceeded","code":4}}`))
			return
		}
		body := map[string]string{"/search/artist": deezerArtistsJSON, "/search/album": deezerAlbumsJSON, "/search/track": deezerTracksJSON}[r.URL.Path]
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	e.svc.deezer = deezer.New(deezer.Options{BaseURL: srv.URL})
	return e, calls, down
}

func TestSearchDeezer(t *testing.T) {
	e, calls, down := newDeezerEnv(t)
	ctx := context.Background()
	// Library: OK Computer by its ID, Amnesiac by name only, and one song.
	album := e.libraryAlbum(t, "radiohead", radiohead, "OK Computer", okc)
	e.libraryAlbum(t, "radiohead", radiohead, "amnesiac (remaster)", "")
	var track int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key)
		SELECT 'p', 1, 1, 'Creep', id, artist_id, 'flac', 'creep' FROM albums WHERE id = $1 RETURNING id`, album).Scan(&track); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name) VALUES ($1, 'Kid A', 'Radiohead')`, kidA)

	opt := SearchOptions{Limit: 8, Songs: true, Source: SourceDeezer}
	res, err := e.svc.Search(ctx, "radiohead", opt)
	if err != nil {
		t.Fatal(err)
	}
	if mbCalls(e) != 0 || calls.Load() != 3 {
		t.Errorf("calls: %d %d", mbCalls(e), calls.Load())
	}
	a := res.Artists[0]
	if a.MBID != radiohead || a.DeezerID != "399" || a.ImageURL != "https://img/a.jpg" || a.LibraryID == nil {
		t.Errorf("artist: %+v", a)
	}
	if u := res.Artists[1]; u.MBID != "" || u.LibraryID != nil || u.DeezerID != "5" {
		t.Errorf("unknown artist: %+v", u)
	}
	if got := statuses(res.Albums); got != "OK Computer=library,OK Computer (Explicit)=library,Kid A=wanted,Creep=none,Greatest=none,Amnesiac=library" &&
		got != "OK Computer (Explicit)=library,Kid A=wanted,Creep=none,Greatest=none,Amnesiac=library" {
		t.Errorf("albums: %s", got)
	}
	// The explicit edition is kept, in the place of the first.
	ok := res.Albums[0]
	if ok.DeezerID != "2" || ok.MBID != okc || ok.CoverURL != "https://img/2.jpg" || ok.PrimaryType != "Album" || ok.ArtistMBID == nil || ok.Library == nil {
		t.Errorf("OK Computer: %+v", ok)
	}
	byTitle := map[string]Album{}
	for _, al := range res.Albums {
		byTitle[al.Title] = al
	}
	if k := byTitle["Kid A"]; k.MBID != kidA {
		t.Errorf("Kid A: %+v", k)
	}
	if c := byTitle["Greatest"]; c.PrimaryType != "Album" || len(c.SecondaryTypes) != 1 || c.SecondaryTypes[0] != "Compilation" || c.MBID != "" || c.ArtistMBID != nil {
		t.Errorf("compilation: %+v", c)
	}
	if s := byTitle["Creep"]; s.PrimaryType != "Single" || byTitle["Amnesiac"].PrimaryType != "EP" {
		t.Errorf("types: %+v", s)
	}
	karmaHit, creepHit := res.Songs[0], res.Songs[1]
	if karmaHit.MBID != "" || karmaHit.DeezerID != "11" || karmaHit.LengthMs != 261000 || karmaHit.LibraryTrackID != nil ||
		karmaHit.Album == nil || karmaHit.Album.MBID != okc || karmaHit.Album.Status != StatusLibrary {
		t.Errorf("song: %+v %+v", karmaHit, karmaHit.Album)
	}
	if creepHit.LibraryTrackID == nil || *creepHit.LibraryTrackID != track {
		t.Errorf("library song: %+v", creepHit)
	}

	// Again: nobody is asked.
	if _, err := e.svc.Search(ctx, "radiohead", opt); err != nil || calls.Load() != 3 {
		t.Errorf("cached: %v, %d calls", err, calls.Load())
	}
	// One kind, without broad: only titles with all words.
	res, err = e.svc.Search(ctx, "computer ok", SearchOptions{Limit: 8, Kind: library.SearchAlbums, Source: SourceDeezer})
	if err != nil || len(res.Albums) != 1 || !strings.HasPrefix(res.Albums[0].Title, "OK Computer") || len(res.Artists)+len(res.Songs) != 0 {
		t.Errorf("by title: %+v %v", res, err)
	}
	res, err = e.svc.Search(ctx, "computer ok", SearchOptions{Limit: 2, Kind: library.SearchAlbums, Source: SourceDeezer, Broad: true})
	if err != nil || len(res.Albums) != 2 {
		t.Errorf("broad: %+v %v", res.Albums, err)
	}

	down.Store(true)
	if _, err := e.svc.Search(ctx, "new", opt); !errors.Is(err, ErrDeezerUnavailable) {
		t.Errorf("down: %v", err)
	}
	e.svc.deezer = nil
	if _, err := e.svc.Search(ctx, "new", opt); !errors.Is(err, ErrDeezerOff) {
		t.Errorf("off: %v", err)
	}
	e.svc.online = false
	if _, err := e.svc.Search(ctx, "new", opt); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
}

func TestResolve(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()

	r, err := e.svc.Resolve(ctx, KindArtist, "RADIOHEAD", "")
	if err != nil || r.Album != nil || r.Artist == nil || r.Artist.MBID != radiohead || r.Artist.Disambiguation != "UK rock band" {
		t.Fatalf("artist: %+v %v", r, err)
	}
	// Now the catalog knows the name.
	r, err = e.svc.Resolve(ctx, KindArtist, "Radiohead", "")
	if err != nil || r.Artist.MBID != radiohead || e.mb.count("artist-search") != 1 {
		t.Errorf("from the catalog: %+v %v, %v", r.Artist, err, e.mb.calls)
	}
	if _, err := e.svc.Resolve(ctx, KindArtist, "Portishead", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("other artist: %v", err)
	}

	r, err = e.svc.Resolve(ctx, KindAlbum, "Radiohead", "Kid A (Deluxe Edition)")
	if err != nil || r.Artist != nil || r.Album == nil || r.Album.MBID != kidA || r.Album.Status != StatusNone {
		t.Fatalf("album: %+v %v", r.Album, err)
	}
	searches := e.mb.count("group-search")
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title) VALUES ($1, 'Kid A')`, kidA)
	r, err = e.svc.Resolve(ctx, KindAlbum, "radiohead", "kid a")
	if err != nil || r.Album.MBID != kidA || r.Album.Status != StatusWanted || e.mb.count("group-search") != searches {
		t.Errorf("album from the catalog: %+v %v", r.Album, err)
	}
	for _, c := range [][2]string{{"Radiohead", "Unknown Album"}, {"Portishead", "OK Computer"}} {
		if _, err := e.svc.Resolve(ctx, KindAlbum, c[0], c[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if _, err := e.svc.Resolve(ctx, "song", "a", "b"); !errors.Is(err, ErrBadKind) {
		t.Errorf("kind: %v", err)
	}
	e.mb.setDown(true)
	if _, err := e.svc.Resolve(ctx, KindArtist, "Muse", ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("down: %v", err)
	}
	e.svc.online = false
	if _, err := e.svc.Resolve(ctx, KindArtist, "Muse", ""); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
	if r, err := e.svc.Resolve(ctx, KindArtist, "Radiohead", ""); err != nil || r.Artist.MBID != radiohead {
		t.Errorf("offline from the catalog: %v", err)
	}
}
