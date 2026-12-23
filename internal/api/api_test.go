package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playlists"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
	"github.com/jeansy91/fjolka/internal/transcode"
)

func setup(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	return setupWith(t, nil)
}

// setupWith is setup with a chance to change the services before the server starts.
func setupWith(t *testing.T, tweak func(d *Deps, pool *pgxpool.Pool, log *slog.Logger)) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	root := t.TempDir()
	for i := 1; i <= 5; i++ {
		artist := fmt.Sprintf("Artist %d", i)
		if i == 3 {
			artist = "Sigur Rós"
		}
		testaudio.Write(t, filepath.Join(root, artist, "Album", "01.mp3"), map[string]string{
			"title": fmt.Sprintf("Song %d", i), "artist": artist, "album": fmt.Sprintf("Album %d", i), "track": "1",
		})
	}
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=600x600", "-frames:v", "1",
		filepath.Join(root, "Sigur Rós", "Album", "folder.png")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// A broken image: thumbnails fail and the original is sent instead.
	if err := os.WriteFile(filepath.Join(root, "Artist 1", "Album", "folder.png"), []byte("\x89PNG\r\n\x1a\nfake"), 0o600); err != nil {
		t.Fatal(err)
	}
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>Fjolka</title>"), 0o600); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(pool, root, 2, log)
	if err := sc.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	setupToken, err := auth.SetupTokenFrom(testSetupToken)
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{
		SetupToken: setupToken,
		Library:    library.New(pool), Playlists: playlists.New(pool, library.New(pool)), Discovery: discovery.New(pool, library.New(pool)), Scanner: sc, Auth: auth.New(pool),
		Metadata: metadata.New(pool, musicbrainz.New(musicbrainz.Options{}), false, log),
		MusicDir: root, WebDir: web, Log: log,
		Images:     imaging.New("ffmpeg", t.TempDir(), 2, log),
		Lyrics:     lyrics.New(pool, false, ""),
		Keys:       testKeys(t),
		Transcoder: transcode.New(transcode.Options{FFmpeg: "ffmpeg", CacheDir: t.TempDir(), CacheSize: 1 << 30, Workers: 2, Log: log}),
	}
	if tweak != nil {
		tweak(&deps, pool, log)
	}
	app := New(context.Background(), deps)
	t.Cleanup(app.Close)
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(srv.Close)
	return srv, pool
}

const testSetupToken = "TEST-SETUP-TOKEN-1234"

// client is shared by the helpers; its cookie jar holds the session.
var client *http.Client

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func send(t *testing.T, c *http.Client, method, url string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, r)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// loginAdmin creates the first account and logs the shared client in.
func loginAdmin(t *testing.T, srv *httptest.Server) {
	t.Helper()
	client = newClient(t)
	res := send(t, client, "POST", srv.URL+"/api/auth/setup", map[string]string{"username": "jens", "password": "correct horse", "setupToken": testSetupToken})
	if res.StatusCode != 200 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
}

func get(t *testing.T, url string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	res := get(t, url, nil)
	if res.StatusCode != 200 {
		t.Fatalf("GET %s: %d", url, res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestBrowseSearchStream(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)

	// Cursor pagination visits every artist exactly once.
	var names []string
	cursor := ""
	for range 10 {
		var page library.Page[library.Artist]
		getJSON(t, srv.URL+"/api/artists?limit=2&cursor="+cursor, &page)
		for _, a := range page.Items {
			names = append(names, a.Name)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if len(names) != 5 || names[0] != "Artist 1" || names[4] != "Sigur Rós" {
		t.Fatalf("artists = %v", names)
	}

	var recent library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?sort=recent&limit=3", &recent)
	if len(recent.Items) != 3 || recent.Next == "" {
		t.Fatalf("recent page = %+v", recent)
	}
	var rest library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?sort=recent&limit=3&cursor="+recent.Next, &rest)
	if len(rest.Items) != 2 || rest.Next != "" {
		t.Fatalf("recent rest = %+v", rest)
	}

	// Accent-insensitive search across artist and title.
	var res library.SearchResult
	getJSON(t, srv.URL+"/api/search?q=sigur+ros+song", &res)
	if len(res.Tracks) != 1 || res.Tracks[0].Artist.Name != "Sigur Rós" {
		t.Fatalf("search = %+v", res)
	}
	getJSON(t, srv.URL+"/api/search?q=SIGUR", &res)
	if len(res.Artists) != 1 || !res.Albums[0].HasCover {
		t.Fatalf("search = %+v", res)
	}

	// One kind, paged: the total counts all matches, offset skips.
	var one library.SearchResult
	getJSON(t, srv.URL+"/api/search?q=artist&type=artists&limit=2", &one)
	if one.Total < 3 || len(one.Artists) != 2 || len(one.Albums) != 0 {
		t.Fatalf("typed search = %+v", one)
	}
	var more library.SearchResult
	getJSON(t, srv.URL+"/api/search?q=artist&type=artists&limit=2&offset=2", &more)
	if len(more.Artists) == 0 || more.Artists[0].ID == one.Artists[0].ID || more.Total != one.Total {
		t.Fatalf("typed search, offset = %+v", more)
	}
	if r := get(t, srv.URL+"/api/search?q=artist&type=nope", nil); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown type: %d", r.StatusCode)
	}

	var album library.AlbumDetail
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, res.Albums[0].ID), &album)
	if len(album.Tracks) != 1 {
		t.Fatalf("album = %+v", album)
	}

	// ETag revalidation.
	first := get(t, srv.URL+"/api/stats", nil)
	again := get(t, srv.URL+"/api/stats", map[string]string{"If-None-Match": first.Header.Get("ETag")})
	if again.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidate: %d", again.StatusCode)
	}

	// Range requests for seeking.
	// Lyrics: none in the test files, and online lookups are off.
	var ly lyrics.Lyrics
	getJSON(t, fmt.Sprintf("%s/api/tracks/%d/lyrics", srv.URL, album.Tracks[0].ID), &ly)
	if ly.Source != "" {
		t.Errorf("lyrics = %+v", ly)
	}
	if res := get(t, srv.URL+"/api/tracks/999999/lyrics", nil); res.StatusCode != 404 {
		t.Errorf("lyrics for missing track: %d", res.StatusCode)
	}

	// Transcoded: live first, then from the cache with Range support.
	opusURL := fmt.Sprintf("%s/api/tracks/%d/stream?format=opus&bitrate=96", srv.URL, album.Tracks[0].ID)
	for _, want := range []string{"live", "cache"} {
		res := get(t, opusURL, nil)
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || res.Header.Get("X-Transcode") != want || !bytes.HasPrefix(b, []byte("OggS")) {
			t.Fatalf("opus %s: %d %v", want, res.StatusCode, res.Header)
		}
	}
	if res := get(t, opusURL[:strings.Index(opusURL, "?")]+"?format=flac", nil); res.StatusCode != 400 {
		t.Errorf("unknown format: %d, want 400", res.StatusCode)
	}
	var st struct{ Transcode bool }
	getJSON(t, srv.URL+"/api/auth/status", &st)
	if !st.Transcode {
		t.Error("auth status should report transcoding")
	}

	stream := get(t, fmt.Sprintf("%s/api/tracks/%d/stream", srv.URL, album.Tracks[0].ID), map[string]string{"Range": "bytes=100-199"})
	body, _ := io.ReadAll(stream.Body)
	if stream.StatusCode != http.StatusPartialContent || len(body) != 100 || stream.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("stream: %d, %d bytes, %s", stream.StatusCode, len(body), stream.Header.Get("Content-Type"))
	}

	cover := get(t, fmt.Sprintf("%s/api/albums/%d/cover", srv.URL, album.ID), nil)
	if cover.StatusCode != 200 || cover.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("cover: %d %s", cover.StatusCode, cover.Header.Get("Content-Type"))
	}
	thumbURL := fmt.Sprintf("%s/api/albums/%d/cover?size=128", srv.URL, album.ID)
	thumb := get(t, thumbURL, nil)
	tb, _ := io.ReadAll(thumb.Body)
	if thumb.StatusCode != 200 || thumb.Header.Get("Content-Type") != "image/webp" || !bytes.HasPrefix(tb, []byte("RIFF")) {
		t.Fatalf("thumbnail: %d %s", thumb.StatusCode, thumb.Header.Get("Content-Type"))
	}
	if thumb.Header.Get("ETag") == cover.Header.Get("ETag") {
		t.Error("thumbnail and original share an ETag")
	}
	if res := get(t, thumbURL, map[string]string{"If-None-Match": thumb.Header.Get("ETag")}); res.StatusCode != http.StatusNotModified {
		t.Errorf("thumbnail revalidation: %d", res.StatusCode)
	}
	var all library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?limit=10", &all)
	checked := false
	for _, a := range all.Items {
		if a.Artist.Name == "Artist 1" {
			checked = true
			res := get(t, fmt.Sprintf("%s/api/albums/%d/cover?size=64", srv.URL, a.ID), nil)
			if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
				t.Errorf("broken cover fallback: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
			}
		}
	}
	if !checked {
		t.Error("album with the broken cover not found")
	}
	if res := get(t, strings.Replace(thumbURL, "128", "100", 1), nil); res.StatusCode != 400 {
		t.Errorf("odd thumbnail size: %d, want 400", res.StatusCode)
	}

	for _, path := range []string{"/api/albums/999999", "/api/tracks/999999/stream", "/api/nope"} {
		if res := get(t, srv.URL+path, nil); res.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", path, res.StatusCode)
		}
	}
	if res := get(t, srv.URL+"/api/artists?cursor=bad!cursor", nil); res.StatusCode != 400 {
		t.Errorf("bad cursor: %d", res.StatusCode)
	}

	// Paths outside the music folder are never served, even if the database says so.
	if _, err := pool.Exec(context.Background(), `UPDATE tracks SET path = '/etc/hostname' WHERE id = $1`, album.Tracks[0].ID); err != nil {
		t.Fatal(err)
	}
	if res := get(t, fmt.Sprintf("%s/api/tracks/%d/stream", srv.URL, album.Tracks[0].ID), nil); res.StatusCode != 404 {
		t.Errorf("stream outside library: %d, want 404", res.StatusCode)
	}
	if res := get(t, srv.URL+"/../../etc/hostname", nil); res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("static traversal: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}

	// Client-side routes fall back to the app shell.
	if res := get(t, srv.URL+"/library/albums", nil); res.StatusCode != 200 {
		t.Errorf("spa fallback: %d", res.StatusCode)
	}
}

// With a type the search only matches the field itself; without one it stays
// broad and puts title matches first.
func TestSearchByTitle(t *testing.T) {
	var lib *library.Library
	srv, pool := setupWith(t, func(d *Deps, _ *pgxpool.Pool, _ *slog.Logger) {
		lib = d.Library
		for dir, tags := range map[string][3]string{
			"a": {"Nights at the Café", "Zed", "Harbour"},
			"b": {"Morning", "Café Crew", "Blue"},
			"c": {"Evening", "Zed", "Le Café Sessions"},
		} {
			testaudio.Write(t, filepath.Join(d.MusicDir, "title", dir, "01.mp3"), map[string]string{
				"title": tags[0], "artist": tags[1], "album": tags[2], "track": "1",
			})
		}
		if err := d.Scanner.Run(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	})
	loginAdmin(t, srv)

	search := func(query string) library.SearchResult {
		t.Helper()
		var res library.SearchResult
		getJSON(t, srv.URL+"/api/search?q="+query, &res)
		return res
	}
	check := func() {
		t.Helper()
		tracks := search("cafe&type=tracks")
		if tracks.Total != 1 || len(tracks.Tracks) != 1 || tracks.Tracks[0].Title != "Nights at the Café" {
			t.Fatalf("tracks by title = %+v", tracks)
		}
		albums := search("caf%C3%A9&type=albums")
		if albums.Total != 1 || len(albums.Albums) != 1 || albums.Albums[0].Title != "Le Café Sessions" {
			t.Fatalf("albums by title = %+v", albums)
		}
	}
	check()

	broad := search("cafe")
	if len(broad.Tracks) != 3 || broad.Tracks[0].Title != "Nights at the Café" {
		t.Fatalf("broad tracks = %+v", broad.Tracks)
	}
	if len(broad.Albums) != 2 || broad.Albums[0].Title != "Le Café Sessions" {
		t.Fatalf("broad albums = %+v", broad.Albums)
	}
	if res := search("zed+evening&type=tracks"); res.Total != 0 {
		t.Fatalf("title and artist with a type = %+v", res)
	}

	// Rows from before the column existed are filled at startup.
	for _, q := range []string{`UPDATE tracks SET title_key = ''`, `UPDATE albums SET title_key = ''`} {
		if _, err := pool.Exec(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	if res := search("cafe&type=tracks"); res.Total != 0 {
		t.Fatalf("without title keys = %+v", res)
	}
	if err := lib.FillTitleKeys(context.Background()); err != nil {
		t.Fatal(err)
	}
	check()
}

func testKeys(t *testing.T) *auth.Keys {
	t.Helper()
	k, err := auth.NewKeys("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	return k
}
