package subsonic

import (
	"context"
	"crypto/md5" //nolint:gosec // Subsonic tokens are md5(secret + salt)
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
	"github.com/jeansy91/fjolka/internal/transcode"
)

// fakeMedia serves covers straight from the folder image and records the
// size it was asked for.
type fakeMedia struct {
	root string
	pool *pgxpool.Pool

	mu     sync.Mutex
	sizes  []int
	photos map[int64]string
}

func (m *fakeMedia) LibraryPath(p string) (string, bool) {
	rel, err := filepath.Rel(m.root, filepath.Clean(p))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.Join(m.root, rel), true
}

func (m *fakeMedia) ServeAlbumCover(w http.ResponseWriter, r *http.Request, albumID int64, px int) bool {
	var p *string
	if err := m.pool.QueryRow(r.Context(), `SELECT cover_path FROM albums WHERE id = $1`, albumID).Scan(&p); err != nil || p == nil {
		return false
	}
	m.mu.Lock()
	m.sizes = append(m.sizes, px)
	m.mu.Unlock()
	w.Header().Set("Content-Type", "image/png")
	http.ServeFile(w, r, *p)
	return true
}

func (m *fakeMedia) ServeArtistImage(w http.ResponseWriter, r *http.Request, artistID int64, _ int) bool {
	p, ok := m.photos[artistID]
	if !ok {
		return false
	}
	w.Header().Set("Content-Type", "image/png")
	http.ServeFile(w, r, p)
	return true
}

func (m *fakeMedia) lastSize() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sizes) == 0 {
		return -1
	}
	return m.sizes[len(m.sizes)-1]
}

// fakeMixer returns the mixes a test sets (the tests of the discovery
// package cover making them).
type fakeMixer struct {
	mu    sync.Mutex
	mixes map[int64][]discovery.Mix // by user id
	err   error
}

func (m *fakeMixer) Mixes(_ context.Context, userID int64, _ int) ([]discovery.Mix, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mixes[userID], m.err
}

type env struct {
	t      *testing.T
	srv    *httptest.Server
	pool   *pgxpool.Pool
	media  *fakeMedia
	apps   *auth.AppPasswords
	svc    *auth.Service
	root   string
	user   auth.User // admin "jens"
	secret string    // app password of jens
	anna   auth.User // normal user
	annaPW string
	ids    map[string]int64 // artist/album/track ids by name
	inner  *Server
	mixer  *fakeMixer
}

// newEnv generates a small library, scans it and starts the API:
//
//	Björk: Debut (1993, Electronic, 3 songs), Homogenic (1997, Electronic, 2 songs)
//	The Beatles: Abbey Road (1969, Rock, 2 FLAC songs)
//	Various Artists: Hits (2001, Pop, compilation, 2 songs by Amy and Zed)
func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	root := t.TempDir()
	write := func(file string, tags map[string]string) {
		testaudio.Write(t, filepath.Join(root, file), tags)
	}
	for i, title := range []string{"Human Behaviour", "Crying", "Venus as a Boy"} {
		write("Bjork/Debut/0"+string(rune('1'+i))+".mp3", map[string]string{
			"title": title, "artist": "Björk", "album": "Debut", "track": string(rune('1' + i)), "date": "1993", "genre": "Electronic",
		})
	}
	for i, title := range []string{"Hunter", "Joga"} {
		write("Bjork/Homogenic/0"+string(rune('1'+i))+".mp3", map[string]string{
			"title": title, "artist": "Björk", "album": "Homogenic", "track": string(rune('1' + i)), "date": "1997", "genre": "electronic",
		})
	}
	for i, title := range []string{"Come Together", "Something"} {
		write("Beatles/Abbey Road/0"+string(rune('1'+i))+".flac", map[string]string{
			"title": title, "artist": "The Beatles", "album": "Abbey Road", "track": string(rune('1' + i)), "date": "1969", "genre": "Rock", "disc": "1",
		})
	}
	write("Various/Hits/01.mp3", map[string]string{
		"title": "Zed Song", "artist": "Zed", "album_artist": "Various Artists", "album": "Hits", "track": "1", "date": "2001", "genre": "Pop", "compilation": "1",
	})
	write("Various/Hits/02.mp3", map[string]string{
		"title": "Amy Song", "artist": "Amy", "album_artist": "Various Artists", "album": "Hits", "track": "2", "date": "2001", "genre": "Pop", "compilation": "1",
	})
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=600x600", "-frames:v", "1",
		filepath.Join(root, "Bjork", "Debut", "folder.png")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := scanner.New(pool, root, 2, log).Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	svc := auth.New(pool)
	keys, err := auth.NewKeys(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	apps := auth.NewAppPasswords(svc, keys, log)
	ctx := context.Background()
	jens, err := svc.CreateUser(ctx, "jens", "", "correct horse", auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := apps.Create(ctx, jens.ID, "Test")
	if err != nil {
		t.Fatal(err)
	}
	anna, err := svc.CreateUser(ctx, "anna", "", "anna-password", auth.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	_, annaPW, err := apps.Create(ctx, anna.ID, "Test")
	if err != nil {
		t.Fatal(err)
	}

	media := &fakeMedia{root: root, pool: pool, photos: map[int64]string{}}
	mixer := &fakeMixer{mixes: map[int64][]discovery.Mix{}}
	s := New(Deps{
		Pool: pool, Library: library.New(pool), Auth: apps, Media: media, Version: "test-1.2.3", Log: log,
		Mixer: mixer, Radio: discovery.New(pool, library.New(pool)), Lyrics: lyrics.New(pool, false, ""),
		Transcoder: transcode.New(transcode.Options{FFmpeg: "ffmpeg", CacheDir: t.TempDir(), CacheSize: 1 << 30, Workers: 2, Log: log}),
	})
	mux := http.NewServeMux()
	mux.Handle("/rest/", s)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e := &env{t: t, srv: srv, pool: pool, media: media, apps: apps, svc: svc, root: root, user: jens, secret: secret, anna: anna, annaPW: annaPW, ids: map[string]int64{}, inner: s, mixer: mixer}
	for _, q := range []struct{ key, sql string }{
		{"Björk", `SELECT id FROM artists WHERE name = 'Björk'`},
		{"The Beatles", `SELECT id FROM artists WHERE name = 'The Beatles'`},
		{"Various Artists", `SELECT id FROM artists WHERE name = 'Various Artists'`},
		{"Zed", `SELECT id FROM artists WHERE name = 'Zed'`},
		{"Debut", `SELECT id FROM albums WHERE title = 'Debut'`},
		{"Homogenic", `SELECT id FROM albums WHERE title = 'Homogenic'`},
		{"Abbey Road", `SELECT id FROM albums WHERE title = 'Abbey Road'`},
		{"Hits", `SELECT id FROM albums WHERE title = 'Hits'`},
		{"Crying", `SELECT id FROM tracks WHERE title = 'Crying'`},
		{"Hunter", `SELECT id FROM tracks WHERE title = 'Hunter'`},
		{"Come Together", `SELECT id FROM tracks WHERE title = 'Come Together'`},
		{"Something", `SELECT id FROM tracks WHERE title = 'Something'`},
		{"Joga", `SELECT id FROM tracks WHERE title = 'Joga'`},
		{"Human Behaviour", `SELECT id FROM tracks WHERE title = 'Human Behaviour'`},
		{"Zed Song", `SELECT id FROM tracks WHERE title = 'Zed Song'`},
		{"Venus as a Boy", `SELECT id FROM tracks WHERE title = 'Venus as a Boy'`},
		{"Amy Song", `SELECT id FROM tracks WHERE title = 'Amy Song'`},
	} {
		var id int64
		if err := pool.QueryRow(ctx, q.sql).Scan(&id); err != nil {
			t.Fatalf("%s: %v", q.key, err)
		}
		e.ids[q.key] = id
	}
	return e
}

// authParams are the token login parameters of the admin.
func (e *env) authParams() url.Values { return e.tokenAuth("jens", e.secret) }

func (e *env) tokenAuth(user, secret string) url.Values {
	salt := "salt123"
	sum := md5.Sum([]byte(secret + salt)) //nolint:gosec // see import
	return url.Values{"u": {user}, "t": {hex.EncodeToString(sum[:])}, "s": {salt}, "v": {"1.16.1"}, "c": {"test"}}
}

func merge(base url.Values, more ...string) url.Values {
	out := url.Values{}
	for k, v := range base {
		out[k] = append([]string(nil), v...)
	}
	for i := 0; i+1 < len(more); i += 2 {
		out.Set(more[i], more[i+1])
	}
	return out
}

func (e *env) url(method string, q url.Values) string {
	return e.srv.URL + "/rest/" + method + "?" + q.Encode()
}

// call sends a request as jens (token login) and returns the status and body.
func (e *env) raw(method string, kv ...string) (*http.Response, []byte) {
	e.t.Helper()
	return e.rawAs(e.authParams(), method, kv...)
}

func (e *env) rawAs(base url.Values, method string, kv ...string) (*http.Response, []byte) {
	e.t.Helper()
	res, err := http.Get(e.url(method, merge(base, kv...)))
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return res, body
}

// obj is a decoded JSON object.
type obj map[string]any

func (o obj) obj(key string) obj {
	v, _ := o[key].(map[string]any)
	return obj(v)
}

func (o obj) list(key string) []obj {
	arr, _ := o[key].([]any)
	out := make([]obj, len(arr))
	for i, v := range arr {
		m, _ := v.(map[string]any)
		out[i] = obj(m)
	}
	return out
}

func (o obj) str(key string) string { s, _ := o[key].(string); return s }

func (o obj) num(key string) int { f, _ := o[key].(float64); return int(f) }

// json calls a method as jens with f=json and returns the "subsonic-response" object.
func (e *env) json(method string, kv ...string) obj { return e.jsonAs(e.authParams(), method, kv...) }

func (e *env) jsonAs(base url.Values, method string, kv ...string) obj {
	e.t.Helper()
	res, body := e.rawAs(base, method, append([]string{"f", "json"}, kv...)...)
	if res.StatusCode != 200 {
		e.t.Fatalf("%s: HTTP %d: %s", method, res.StatusCode, body)
	}
	var env struct {
		R obj `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		e.t.Fatalf("%s: %v\n%s", method, err, body)
	}
	return env.R
}

// ok calls a method and requires status "ok".
func (e *env) ok(method string, kv ...string) obj {
	e.t.Helper()
	r := e.json(method, kv...)
	if r.str("status") != "ok" {
		e.t.Fatalf("%s: %v", method, r)
	}
	return r
}

// fail calls a method and requires an error with the given code.
func (e *env) fail(code int, method string, kv ...string) {
	e.t.Helper()
	r := e.json(method, kv...)
	if r.str("status") != "failed" || r.obj("error").num("code") != code {
		e.t.Fatalf("%s: want error %d, got %v", method, code, r)
	}
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func ids(prefix string, n int64) string { return formatID(prefix, n) }

func titles(items []obj) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.str("title")
		if out[i] == "" {
			out[i] = it.str("name")
		}
	}
	return out
}

func join(s []string) string { return strings.Join(s, ",") }

// srvForTest returns the Server behind the test HTTP server, for calling internals.
func (e *env) srvForTest() *Server { return e.inner }

func makeImage(path string) ([]byte, error) {
	return exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=300x300", "-frames:v", "1", path).CombinedOutput()
}

// okQ calls a method as jens with parameters that can repeat (id=1&id=2)
// and requires status "ok"; failQ requires an error with the given code.
func (e *env) jsonQ(method string, extra url.Values) obj {
	e.t.Helper()
	q := e.authParams()
	q.Set("f", "json")
	for k, v := range extra {
		q[k] = v
	}
	res, err := http.Get(e.url(method, q))
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	var out struct {
		R obj `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		e.t.Fatalf("%s: %v\n%s", method, err, body)
	}
	return out.R
}

func (e *env) okQ(method string, extra url.Values) obj {
	e.t.Helper()
	r := e.jsonQ(method, extra)
	if r.str("status") != "ok" {
		e.t.Fatalf("%s: %v", method, r)
	}
	return r
}

func (e *env) failQ(code int, method string, extra url.Values) {
	e.t.Helper()
	r := e.jsonQ(method, extra)
	if r.str("status") != "failed" || r.obj("error").num("code") != code {
		e.t.Fatalf("%s: want error %d, got %v", method, code, r)
	}
}
