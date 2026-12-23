package metadata

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

const (
	radiohead = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	okRelease = "b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0001"
	okGroup   = "b1392450-e666-3926-a536-22c65f834433"
	recAirbag = "22222222-0000-4000-8000-000000000001"
	rtAirbag  = "11111111-0000-4000-8000-000000000001"
	recParan  = "22222222-0000-4000-8000-000000000002"
	rtParan   = "11111111-0000-4000-8000-000000000002"
)

const okSearch = `{"releases":[{"id":"` + okRelease + `","score":100,"status":"Official","title":"OK Computer",
 "artist-credit":[{"name":"Radiohead","artist":{"id":"` + radiohead + `","name":"Radiohead"}}],
 "release-group":{"id":"` + okGroup + `","title":"OK Computer"},"date":"1997-05-21","track-count":2}]}`

const okLookup = `{"id":"` + okRelease + `","title":"OK Computer","date":"1997-05-21",
 "artist-credit":[{"name":"Radiohead","artist":{"id":"` + radiohead + `","name":"Radiohead"}}],
 "release-group":{"id":"` + okGroup + `","title":"OK Computer"},
 "media":[{"position":1,"track-count":2,"tracks":[
  {"id":"` + rtAirbag + `","position":1,"title":"Airbag","artist-credit":[{"name":"Radiohead","artist":{"id":"` + radiohead + `","name":"Radiohead"}}],
   "recording":{"id":"` + recAirbag + `","title":"Airbag"}},
  {"id":"` + rtParan + `","position":2,"title":"Paranoid Android","artist-credit":[{"name":"Radiohead","artist":{"id":"` + radiohead + `","name":"Radiohead"}}],
   "recording":{"id":"` + recParan + `","title":"Paranoid Android"}}]}]}`

// fakeMB answers like MusicBrainz and counts requests per endpoint.
type fakeMB struct {
	*httptest.Server
	mu       sync.Mutex
	calls    map[string]int
	releases func(query string) string
	artists  func(query string) string
}

func newFakeMB(t *testing.T) *fakeMB {
	t.Helper()
	f := &fakeMB{calls: map[string]int{}}
	f.releases = func(string) string { return `{"releases":[]}` }
	f.artists = func(string) string { return `{"artists":[]}` }
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query().Get("query")
		switch r.URL.Path {
		case "/ws/2/release":
			f.calls["release-search"]++
			_, _ = w.Write([]byte(f.releases(q)))
		case "/ws/2/release/" + okRelease:
			f.calls["release-lookup"]++
			_, _ = w.Write([]byte(okLookup))
		case "/ws/2/artist":
			f.calls["artist-search"]++
			_, _ = w.Write([]byte(f.artists(q)))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeMB) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func newMatcher(pool *pgxpool.Pool, f *fakeMB) *Matcher {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(pool, musicbrainz.New(musicbrainz.Options{BaseURL: f.URL}), true, log)
}

// seed inserts an artist with one album and tracks, returning their ids.
func seed(t *testing.T, pool *pgxpool.Pool, artist, album string, titles ...string) (artistID, albumID int64) {
	t.Helper()
	ctx := context.Background()
	key := strings.ToLower(artist)
	err := pool.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ($1, $2, $2, $2)
		ON CONFLICT (name_key) DO UPDATE SET name = excluded.name RETURNING id`, artist, key).Scan(&artistID)
	if err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, track_count, year)
		VALUES ($1, $2, $3, $3, $3, $4, 1997) RETURNING id`, album, artistID, key+"\x1f"+strings.ToLower(album), len(titles)).Scan(&albumID)
	if err != nil {
		t.Fatal(err)
	}
	for i, title := range titles {
		_, err := pool.Exec(ctx, `
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, track_no, format, search_key)
			VALUES ($1, 1, 1, $2, $3, $4, $5, 'mp3', $2)`, "/"+artist+"/"+album+"/"+title, title, albumID, artistID, i+1)
		if err != nil {
			t.Fatal(err)
		}
	}
	return artistID, albumID
}

type albumState struct {
	MBID, RG, Source, Status string
	Score                    *float32
	Checked                  bool
}

func albumOf(t *testing.T, pool *pgxpool.Pool, id int64) albumState {
	t.Helper()
	var s albumState
	err := pool.QueryRow(context.Background(), `
		SELECT coalesce(mbid::text, ''), coalesce(release_group_mbid::text, ''), coalesce(mb_source, ''),
		       mb_status, mb_score, mb_checked_at IS NOT NULL FROM albums WHERE id = $1`, id).
		Scan(&s.MBID, &s.RG, &s.Source, &s.Status, &s.Score, &s.Checked)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func trackIDs(t *testing.T, pool *pgxpool.Pool, albumID int64, title string) (rec, rt, source string) {
	t.Helper()
	err := pool.QueryRow(context.Background(), `
		SELECT coalesce(mbid::text, ''), coalesce(release_track_mbid::text, ''), coalesce(mb_source, '')
		  FROM tracks WHERE album_id = $1 AND title = $2`, albumID, title).Scan(&rec, &rt, &source)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func artistOf(t *testing.T, pool *pgxpool.Pool, id int64) (mbid, source, status string) {
	t.Helper()
	err := pool.QueryRow(context.Background(), `
		SELECT coalesce(mbid::text, ''), coalesce(mb_source, ''), mb_status FROM artists WHERE id = $1`, id).
		Scan(&mbid, &source, &status)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func TestMatchAlbum(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	f := newFakeMB(t)
	f.releases = func(q string) string {
		if !strings.Contains(q, `release:"OK Computer"`) || !strings.Contains(q, `artist:"Radiohead"`) {
			t.Errorf("unexpected query %q", q)
		}
		return okSearch
	}
	artistID, albumID := seed(t, pool, "Radiohead", "OK Computer", "Airbag", "Paranoid Android")
	m := newMatcher(pool, f)

	if err := m.Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	al := albumOf(t, pool, albumID)
	if al.MBID != okRelease || al.RG != okGroup || al.Source != "matched" || al.Status != "matched" ||
		al.Score == nil || *al.Score < 0.9 || !al.Checked {
		t.Fatalf("album: %+v", al)
	}
	if rec, rt, src := trackIDs(t, pool, albumID, "Airbag"); rec != recAirbag || rt != rtAirbag || src != "matched" {
		t.Errorf("track 1: %s %s %s", rec, rt, src)
	}
	if rec, rt, _ := trackIDs(t, pool, albumID, "Paranoid Android"); rec != recParan || rt != rtParan {
		t.Errorf("track 2: %s %s", rec, rt)
	}
	if mbid, src, status := artistOf(t, pool, artistID); mbid != radiohead || src != "matched" || status != "matched" {
		t.Errorf("artist: %s %s %s", mbid, src, status)
	}
	if f.count("release-search") != 1 || f.count("release-lookup") != 1 || f.count("artist-search") != 0 {
		t.Errorf("requests: %v", f.calls)
	}

	// Nothing left to do: a second run sends no requests.
	if err := m.Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if f.count("release-search")+f.count("release-lookup")+f.count("artist-search") != 2 {
		t.Errorf("second run asked again: %v", f.calls)
	}

	st, err := m.Status(ctx)
	if err != nil || st.Running || !st.Online || st.Albums.Total != 1 || st.Albums.Matched != 1 || st.Artists.Matched != 1 ||
		st.FinishedAt == nil || st.Error != "" {
		t.Errorf("status: %+v, %v", st, err)
	}
}

func TestTagsAreNeverOverwritten(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	f := newFakeMB(t)
	artistID, albumID := seed(t, pool, "Radiohead", "OK Computer", "Airbag", "Paranoid Android")
	const tagRecording = "99999999-0000-4000-8000-000000000009"
	const tagArtist = "88888888-0000-4000-8000-000000000008"
	// The album has its release ID from the tags (and no release group yet);
	// one track has a recording ID from the tags, the artist too.
	if _, err := pool.Exec(ctx, `UPDATE albums SET mbid = $2, mb_source = 'tags' WHERE id = $1`, albumID, okRelease); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tracks SET mbid = $2, mb_source = 'tags' WHERE album_id = $1 AND title = 'Airbag'`, albumID, tagRecording); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE artists SET mbid = $2, mb_source = 'tags', mb_status = 'matched' WHERE id = $1`, artistID, tagArtist); err != nil {
		t.Fatal(err)
	}

	if err := newMatcher(pool, f).Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if f.count("release-search") != 0 || f.count("release-lookup") != 1 {
		t.Errorf("requests: %v", f.calls)
	}
	al := albumOf(t, pool, albumID)
	if al.MBID != okRelease || al.RG != okGroup || al.Source != "tags" || al.Status != "matched" {
		t.Errorf("album: %+v", al)
	}
	rec, rt, src := trackIDs(t, pool, albumID, "Airbag")
	if rec != tagRecording || rt != rtAirbag || src != "tags" {
		t.Errorf("tagged track: %s %s %s", rec, rt, src)
	}
	if rec, _, src := trackIDs(t, pool, albumID, "Paranoid Android"); rec != recParan || src != "matched" {
		t.Errorf("untagged track: %s %s", rec, src)
	}
	if mbid, src, _ := artistOf(t, pool, artistID); mbid != tagArtist || src != "tags" {
		t.Errorf("artist overwritten: %s %s", mbid, src)
	}
}

func TestCompleteTagsNeedNoRequest(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	f := newFakeMB(t)
	_, albumID := seed(t, pool, "Radiohead", "OK Computer", "Airbag")
	if _, err := pool.Exec(ctx, `UPDATE albums SET mbid = $2, release_group_mbid = $3, mb_source = 'tags' WHERE id = $1`, albumID, okRelease, okGroup); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tracks SET mbid = $2, release_track_mbid = $3, mb_source = 'tags' WHERE album_id = $1`, albumID, recAirbag, rtAirbag); err != nil {
		t.Fatal(err)
	}
	if err := newMatcher(pool, f).Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if n := f.count("release-lookup") + f.count("release-search"); n != 0 {
		t.Errorf("%d requests for a fully tagged album", n)
	}
	if al := albumOf(t, pool, albumID); al.Status != "matched" || al.Source != "tags" {
		t.Errorf("album: %+v", al)
	}
}

func TestUnmatchedIsRetriedLater(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	f := newFakeMB(t)
	artistID, albumID := seed(t, pool, "Obscure Band", "Home Recordings", "Song")
	m := newMatcher(pool, f)

	if err := m.Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if al := albumOf(t, pool, albumID); al.Status != "unmatched" || al.MBID != "" || !al.Checked {
		t.Fatalf("album: %+v", al)
	}
	if _, _, status := artistOf(t, pool, artistID); status != "unmatched" {
		t.Errorf("artist status %q", status)
	}
	first := f.count("release-search")
	if first != 1 || f.count("artist-search") != 1 {
		t.Fatalf("requests: %v", f.calls)
	}

	// Fresh "unmatched" is left alone ...
	if err := m.Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if f.count("release-search") != first {
		t.Error("unmatched album asked again right away")
	}
	// ... unless a retry is requested ...
	if err := m.Run(ctx, Options{RetryUnmatched: true}); err != nil {
		t.Fatal(err)
	}
	if f.count("release-search") != first+1 {
		t.Errorf("retry did not ask again: %v", f.calls)
	}
	// ... or the answer is older than 30 days.
	if _, err := pool.Exec(ctx, `UPDATE albums SET mb_checked_at = now() - interval '31 days'`); err != nil {
		t.Fatal(err)
	}
	f.releases = func(string) string { return okSearch }
	if _, err := pool.Exec(ctx, `UPDATE albums SET title = 'OK Computer'; UPDATE artists SET name = 'Radiohead'`); err != nil {
		t.Fatal(err)
	}
	if err := m.Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if al := albumOf(t, pool, albumID); al.Status == "unmatched" {
		t.Errorf("old unmatched album not retried: %+v", al)
	}
}

func TestMatchArtists(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	f := newFakeMB(t)
	f.artists = func(q string) string {
		switch {
		case strings.Contains(q, `"Radiohead"`):
			return `{"artists":[{"id":"` + radiohead + `","score":100,"name":"Radiohead"},{"id":"x","score":60,"name":"Radiohead Tribute"}]}`
		case strings.Contains(q, `"Nirvana"`):
			return `{"artists":[{"id":"n1","score":100,"name":"Nirvana"},{"id":"n2","score":100,"name":"Nirvana"}]}`
		}
		return `{"artists":[]}`
	}
	// Artists without matched albums (single albums here are unmatched).
	a1, _ := seed(t, pool, "Radiohead", "Rare Demos", "x")
	a2, _ := seed(t, pool, "Nirvana", "Rare Demos 2", "y")
	a3, _ := seed(t, pool, "Various Artists", "Rare Demos 3", "z")
	a4, _ := seed(t, pool, "Unknown Artist", "Rare Demos 4", "w")
	if err := newMatcher(pool, f).Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	if mbid, src, st := artistOf(t, pool, a1); mbid != radiohead || src != "matched" || st != "matched" {
		t.Errorf("Radiohead: %s %s %s", mbid, src, st)
	}
	if mbid, _, st := artistOf(t, pool, a2); mbid != "" || st != "unmatched" {
		t.Errorf("ambiguous Nirvana: %s %s", mbid, st)
	}
	if mbid, _, _ := artistOf(t, pool, a3); mbid != musicbrainz.VariousArtistsID {
		t.Errorf("Various Artists: %s", mbid)
	}
	if mbid, _, st := artistOf(t, pool, a4); mbid != "" || st != "unmatched" {
		t.Errorf("Unknown Artist: %s %s", mbid, st)
	}
	if f.count("artist-search") != 2 {
		t.Errorf("artist searches: %d, want 2 (Various and Unknown need none)", f.count("artist-search"))
	}
}

func TestOfflineAndRunning(t *testing.T) {
	pool := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := New(pool, musicbrainz.New(musicbrainz.Options{BaseURL: "http://127.0.0.1:1"}), false, log)
	if err := m.Start(context.Background(), Options{}); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
	if st, err := m.Status(context.Background()); err != nil || st.Online {
		t.Errorf("status: %+v %v", st, err)
	}
}

func TestStopsWhenServerIsDown(t *testing.T) {
	pool := testdb.New(t)
	for i := range 8 {
		seed(t, pool, "Band "+string(rune('A'+i)), "Album", "Song")
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer down.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := New(pool, musicbrainz.New(musicbrainz.Options{BaseURL: down.URL}), true, log)
	if err := m.Run(context.Background(), Options{}); err == nil {
		t.Fatal("expected an error")
	}
	st, _ := m.Status(context.Background())
	if st.Failed != int64(maxFailures) || st.Processed != int64(maxFailures) || st.Error == "" || st.Albums.Pending != 8 {
		t.Errorf("status: %+v", st)
	}
}

func TestCancel(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, "Radiohead", "OK Computer", "Airbag")
	started := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer slow.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := New(pool, musicbrainz.New(musicbrainz.Options{BaseURL: slow.URL}), true, log)
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := m.Start(ctx, Options{}); !errors.Is(err, ErrRunning) {
		t.Errorf("second start: %v", err)
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for m.runner.Running() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m.runner.Running() {
		t.Fatal("run did not stop after cancel")
	}
}

// A rescan by the scanner must keep what the matcher found.
func TestRescanKeepsMatches(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	testaudio.Write(t, filepath.Join(root, "Radiohead", "OK Computer", "01.mp3"),
		map[string]string{"title": "Airbag", "artist": "Radiohead", "album": "OK Computer", "track": "1", "date": "1997"})
	testaudio.Write(t, filepath.Join(root, "Radiohead", "OK Computer", "02.mp3"),
		map[string]string{"title": "Paranoid Android", "artist": "Radiohead", "album": "OK Computer", "track": "2", "date": "1997"})

	sc := scanner.New(pool, root, 2, log)
	if err := sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	f := newFakeMB(t)
	f.releases = func(string) string { return okSearch }
	if err := newMatcher(pool, f).Run(ctx, Options{}); err != nil {
		t.Fatal(err)
	}
	var albumID, artistID int64
	if err := pool.QueryRow(ctx, `SELECT id, artist_id FROM albums`).Scan(&albumID, &artistID); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		if al := albumOf(t, pool, albumID); al.MBID != okRelease || al.RG != okGroup || al.Source != "matched" || al.Status != "matched" {
			t.Errorf("%s: album %+v", when, al)
		}
		if rec, rt, src := trackIDs(t, pool, albumID, "Airbag"); rec != recAirbag || rt != rtAirbag || src != "matched" {
			t.Errorf("%s: track %s %s %s", when, rec, rt, src)
		}
		if mbid, src, _ := artistOf(t, pool, artistID); mbid != radiohead || src != "matched" {
			t.Errorf("%s: artist %s %s", when, mbid, src)
		}
	}
	check("after matching")

	// Full rescan, and a changed file.
	if err := sc.Run(ctx, true); err != nil {
		t.Fatal(err)
	}
	check("after full rescan")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "Radiohead", "OK Computer", "01.mp3"), future, future); err != nil {
		t.Fatal(err)
	}
	if err := sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	check("after changed file")
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM albums`).Scan(&n); err != nil || n != 1 {
		t.Errorf("albums: %d, %v", n, err)
	}

	// An ID in the tags wins over a matched one and is marked as from the tags.
	const tagRecording = "99999999-0000-4000-8000-000000000009"
	testaudio.Write(t, filepath.Join(root, "Radiohead", "OK Computer", "01.mp3"),
		map[string]string{"title": "Airbag", "artist": "Radiohead", "album": "OK Computer", "track": "1", "date": "1997",
			"MUSICBRAINZ_TRACKID": tagRecording})
	if err := sc.Run(ctx, true); err != nil {
		t.Fatal(err)
	}
	if rec, rt, src := trackIDs(t, pool, albumID, "Airbag"); rec != tagRecording || rt != rtAirbag || src != "tags" {
		t.Errorf("tag ID: %s %s %s", rec, rt, src)
	}
}

func TestOnFinishRunsAfterMatching(t *testing.T) {
	pool := testdb.New(t)
	m := New(pool, musicbrainz.New(musicbrainz.Options{BaseURL: "http://127.0.0.1:1"}), true, slog.New(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan struct{})
	m.OnFinish(func(context.Context) {
		if m.runner.Running() {
			t.Error("follow-up started while matching still counts as running")
		}
		close(done)
	})
	if err := m.Start(context.Background(), Options{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("follow-up job not started")
	}
}
