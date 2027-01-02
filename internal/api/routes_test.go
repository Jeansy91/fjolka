package api

// Every route with its access level. The refactoring of the route setup must
// not change any of it; a new route has to be added here.

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/playback"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testdb"
)

type access int

const (
	public    access = iota // no session needed
	session                 // any signed-in person
	admin                   // admins only
	castToken               // a Cast token in the path
	homeKey                 // a Home Assistant key as Bearer token
)

// Answers as "status body".
const (
	notFound     = `404 {"error":"not found"}`
	noSession    = `401 {"error":"not logged in"}`
	adminOnly    = `403 {"error":"admin only"}`
	badCastToken = `401 {"error":"invalid or expired token"}`
	castApp      = `200 {"appId":"` + cast.FjolkaAppID + `"}`
	retouchOff   = `200 {"enabled":false,"available":false,"running":false,"progress":{"running":false,"processed":0,"queued":0,"proposed":0,"failed":0},` +
		`"counts":{"none":0,"found":0,"ready":0,"accepted":0,"rejected":0,"failed":0,"pending":0}}`
)

// routeTable lists what Handler registers. bare is the answer of a server
// without any optional service to a person with enough rights; empty when the
// route doesn't depend on one.
var routeTable = []struct {
	pattern string
	level   access
	bare    string
}{
	{"GET /api/health", public, ""},
	{"GET /api/auth/status", public, ""},
	{"POST /api/auth/setup", public, ""},
	{"POST /api/auth/login", public, ""},
	{"POST /api/auth/logout", public, ""},
	{"GET /api/me", session, ""},
	{"PATCH /api/me", session, ""},
	{"POST /api/me/password", session, ""},
	{"PUT /api/me/avatar", session, ""},
	{"DELETE /api/me/avatar", session, ""},
	{"POST /api/cast/session", session, notFound},
	{"GET /api/cast/config", session, castApp},
	{"GET /api/cast/devices", session, notFound},
	{"POST /api/cast/devices", admin, notFound},
	{"DELETE /api/cast/devices/{id}", admin, notFound},
	{"GET /api/cast/player", session, notFound},
	{"PUT /api/cast/player", session, notFound},
	{"PUT /api/cast/player/queue", session, notFound},
	{"POST /api/cast/player/command", session, notFound},
	{"GET /api/me/home-assistant", session, notFound},
	{"POST /api/me/home-assistant", session, notFound},
	{"DELETE /api/me/home-assistant", session, notFound},
	{"GET /api/home-assistant/queue", homeKey, notFound},
	{"GET /api/me/app-passwords", session, notFound},
	{"POST /api/me/app-passwords", session, notFound},
	{"DELETE /api/me/app-passwords/{id}", session, notFound},
	{"POST /api/auth/passkey/begin", public, notFound},
	{"POST /api/auth/passkey/finish", public, notFound},
	{"GET /api/me/login-security", session, notFound},
	{"POST /api/me/two-factor/setup", session, notFound},
	{"POST /api/me/two-factor/enable", session, notFound},
	{"POST /api/me/two-factor/disable", session, notFound},
	{"POST /api/me/two-factor/recovery-codes", session, notFound},
	{"POST /api/me/passkeys/begin", session, notFound},
	{"POST /api/me/passkeys/finish", session, notFound},
	{"PATCH /api/me/passkeys/{id}", session, notFound},
	{"DELETE /api/me/passkeys/{id}", session, notFound},
	{"GET /api/stats", session, ""},
	{"GET /api/artists", session, ""},
	{"GET /api/artists/{id}", session, ""},
	{"GET /api/artists/{id}/tracks", session, ""},
	{"GET /api/artists/{id}/missing", session, notFound},
	{"GET /api/albums", session, ""},
	{"GET /api/albums/random", session, ""},
	{"GET /api/albums/{id}", session, ""},
	{"GET /api/search", session, ""},
	{"GET /api/scan", session, ""},
	{"GET /api/metadata/status", session, notFound},
	{"GET /api/discovery/status", session, notFound},
	{"GET /api/radio", session, notFound},
	{"GET /api/radio/stations", session, notFound},
	{"GET /api/radio/stations/liked", session, notFound},
	{"GET /api/mixes", session, notFound},
	{"POST /api/mixes/refresh", session, notFound},
	{"GET /api/mixes/{id}", session, notFound},
	{"GET /api/discover/fresh", session, notFound},
	{"GET /api/discover/rediscover", session, notFound},
	{"GET /api/themes", session, notFound},
	{"GET /api/themes/preview", session, notFound},
	{"POST /api/themes", session, notFound},
	{"GET /api/themes/{id}", session, notFound},
	{"POST /api/themes/{id}/refresh", session, notFound},
	{"PATCH /api/themes/{id}", session, notFound},
	{"DELETE /api/themes/{id}", session, notFound},
	{"POST /api/themes/{id}/keep", session, notFound},
	{"POST /api/themes/{id}/playlist", session, notFound},
	{"GET /api/playlists", session, notFound},
	{"GET /api/playlists/shared", session, notFound},
	{"GET /api/playlists/search", session, notFound},
	{"POST /api/playlists", session, notFound},
	{"GET /api/playlists/{id}", session, notFound},
	{"PATCH /api/playlists/{id}", session, notFound},
	{"DELETE /api/playlists/{id}", session, notFound},
	{"POST /api/playlists/{id}/tracks", session, notFound},
	{"DELETE /api/playlists/{id}/tracks/{position}", session, notFound},
	{"GET /api/playlists/{id}/duplicates", session, notFound},
	{"POST /api/playlists/{id}/tracks/remove", session, notFound},
	{"GET /api/playlists/{id}/suggestions", session, notFound},
	{"GET /api/playlists/{id}/import", session, notFound},
	{"GET /api/spotify/connection", session, notFound},
	{"PUT /api/spotify/app", session, notFound},
	{"POST /api/spotify/connect", session, notFound},
	{"POST /api/spotify/callback", session, notFound},
	{"GET /api/spotify/callback", public, ""},
	{"DELETE /api/spotify/connection", session, notFound},
	{"GET /api/spotify/playlists", session, notFound},
	{"GET /api/playlist-import/providers", session, notFound},
	{"POST /api/playlist-import/preview", session, notFound},
	{"GET /api/playlist-import/search/{provider}", session, notFound},
	{"GET /api/playlist-import/library/{provider}", session, notFound},
	{"PUT /api/playlist-import/library/{provider}", session, notFound},
	{"DELETE /api/playlist-import/library/{provider}", session, notFound},
	{"POST /api/playlist-import/library/{provider}/upload", session, notFound},
	{"GET /api/playlist-import", session, notFound},
	{"POST /api/playlist-import", session, notFound},
	{"GET /api/playlist-import/{id}", session, notFound},
	{"GET /api/playlist-import/gaps/{id}", session, notFound},
	{"GET /api/playlist-import/gaps/{id}/{position}/candidates", session, notFound},
	{"PUT /api/playlist-import/gaps/{id}/{position}", session, notFound},
	{"PATCH /api/playlist-import/{id}", session, notFound},
	{"DELETE /api/playlist-import/{id}", session, notFound},
	{"POST /api/playlist-import/{id}/sync", session, notFound},
	{"POST /api/playlist-import/{id}/search", session, notFound},
	{"GET /api/albums/{id}/cover/candidates", admin, notFound},
	{"GET /api/tracks/{id}/lyrics", session, ""},
	{"POST /api/tracks/lookup", session, ""},
	{"POST /api/plays", session, ""},
	{"GET /api/plays", session, ""},
	{"GET /api/plays/albums", session, ""},
	{"GET /api/likes", session, ""},
	{"GET /api/likes/summary", session, notFound},
	{"PUT /api/likes/{id}", session, ""},
	{"DELETE /api/likes/{id}", session, ""},
	{"GET /api/dislikes", session, ""},
	{"PUT /api/dislikes/{id}", session, ""},
	{"DELETE /api/dislikes/{id}", session, ""},
	{"GET /api/playback/devices", session, notFound},
	{"PUT /api/playback/devices/{id}", session, notFound},
	{"PATCH /api/playback/devices/{id}", session, notFound},
	{"DELETE /api/playback/devices/{id}", session, notFound},
	{"GET /api/playback/devices/{id}/state", session, notFound},
	{"POST /api/playback/devices/{id}/commands", session, notFound},
	{"GET /api/acquisition/info", session, notFound},
	{"GET /api/acquisition/search", session, notFound},
	{"GET /api/acquisition/resolve", session, notFound},
	{"GET /api/acquisition/artists/{mbid}", session, notFound},
	{"GET /api/acquisition/counts", session, notFound},
	{"GET /api/acquisition/skipped-eps", admin, notFound},
	{"POST /api/acquisition/skipped-eps/{mbid}/load", admin, notFound},
	{"GET /api/requests", session, notFound},
	{"POST /api/requests", session, notFound},
	{"DELETE /api/requests", session, notFound},
	{"DELETE /api/requests/{id}", session, notFound},
	{"GET /api/monitored", session, notFound},
	{"GET /api/wanted", session, notFound},
	{"GET /api/downloads", session, notFound},
	{"GET /api/releases", session, notFound},
	{"GET /api/discover/radar", session, notFound},
	{"GET /api/discover/weekly", session, notFound},
	{"GET /api/arrivals", session, notFound},
	{"POST /api/requests/{id}/approve", admin, notFound},
	{"POST /api/requests/{id}/reject", admin, notFound},
	{"PATCH /api/monitored/{mbid}", admin, notFound},
	{"DELETE /api/monitored/{mbid}", admin, notFound},
	{"DELETE /api/wanted/{mbid}", admin, notFound},
	{"GET /api/settings/requests", admin, notFound},
	{"PUT /api/settings/requests", admin, notFound},
	{"GET /api/settings/requests/users", admin, notFound},
	{"PUT /api/settings/requests/users/{id}", admin, notFound},
	{"GET /api/settings/prowlarr", admin, notFound},
	{"PUT /api/settings/prowlarr", admin, notFound},
	{"POST /api/settings/prowlarr/test", admin, notFound},
	{"GET /api/download-clients", admin, notFound},
	{"POST /api/download-clients", admin, notFound},
	{"POST /api/download-clients/test", admin, notFound},
	{"PATCH /api/download-clients/{id}", admin, notFound},
	{"DELETE /api/download-clients/{id}", admin, notFound},
	{"GET /api/quality-profiles", admin, notFound},
	{"POST /api/quality-profiles", admin, notFound},
	{"PATCH /api/quality-profiles/{id}", admin, notFound},
	{"DELETE /api/quality-profiles/{id}", admin, notFound},
	{"POST /api/quality-profiles/{id}/default", admin, notFound},
	{"DELETE /api/downloads/{id}", admin, notFound},
	{"GET /api/settings/releases", admin, notFound},
	{"PUT /api/settings/releases", admin, notFound},
	{"GET /api/albums/{id}/upgrade", admin, notFound},
	{"POST /api/albums/{id}/upgrade", admin, notFound},
	{"GET /api/settings/import", admin, notFound},
	{"PUT /api/settings/import", admin, notFound},
	{"POST /api/settings/import/preview", admin, notFound},
	{"GET /api/imports", admin, notFound},
	{"POST /api/downloads/{id}/import", admin, notFound},
	{"POST /api/downloads/{id}/recheck", admin, notFound},
	{"POST /api/downloads/{id}/discard", admin, notFound},
	{"POST /api/wanted/{mbid}/search", admin, notFound},
	{"POST /api/wanted/{mbid}/grab", admin, notFound},
	{"POST /api/wanted/{mbid}/retry", admin, notFound},
	{"PUT /api/wanted/{mbid}/profile", admin, notFound},
	{"POST /api/scan", admin, ""},
	{"POST /api/metadata/match", admin, notFound},
	{"PUT /api/albums/{id}/cover", admin, notFound},
	{"POST /api/albums/{id}/cover/upload", admin, notFound},
	{"POST /api/albums/{id}/cover/square", admin, notFound},
	{"GET /api/settings/artwork", admin, notFound},
	{"PUT /api/settings/artwork", admin, notFound},
	{"POST /api/artwork/run", admin, notFound},
	{"POST /api/artwork/shrink", admin, notFound},
	{"GET /api/retouch/status", admin, retouchOff},
	{"POST /api/retouch/run", admin, notFound},
	{"GET /api/retouch/proposals", admin, notFound},
	{"GET /api/albums/{id}/retouch", admin, notFound},
	{"POST /api/albums/{id}/retouch/detect", admin, notFound},
	{"POST /api/albums/{id}/retouch/render", admin, notFound},
	{"POST /api/albums/{id}/retouch/accept", admin, notFound},
	{"POST /api/albums/{id}/retouch/reject", admin, notFound},
	{"POST /api/albums/{id}/retouch/restore", admin, notFound},
	{"GET /api/leftovers", admin, notFound},
	{"POST /api/leftovers/scan", admin, notFound},
	{"POST /api/leftovers/scan/stop", admin, notFound},
	{"GET /api/leftovers/items", admin, notFound},
	{"GET /api/leftovers/items/{id}", admin, notFound},
	{"GET /api/leftovers/items/{id}/search", admin, notFound},
	{"POST /api/leftovers/items/{id}/match", admin, notFound},
	{"POST /api/leftovers/import", admin, notFound},
	{"POST /api/leftovers/trash", admin, notFound},
	{"POST /api/leftovers/restore", admin, notFound},
	{"POST /api/leftovers/trash/empty", admin, notFound},
	{"POST /api/leftovers/ignore", admin, notFound},
	{"GET /api/cleanup", admin, notFound},
	{"POST /api/cleanup/scan", admin, notFound},
	{"POST /api/cleanup/scan/pause", admin, notFound},
	{"POST /api/cleanup/scan/resume", admin, notFound},
	{"GET /api/cleanup/items", admin, notFound},
	{"POST /api/cleanup/ignore", admin, notFound},
	{"POST /api/cleanup/apply", admin, notFound},
	{"POST /api/cleanup/undo", admin, notFound},
	{"POST /api/cleanup/duplicates", admin, notFound},
	{"POST /api/cleanup/trash/empty", admin, notFound},
	{"GET /api/cleanup/singles", admin, notFound},
	{"PUT /api/cleanup/singles", admin, notFound},
	{"POST /api/cleanup/singles/{id}/restore", admin, notFound},
	{"GET /api/cleanup/eps", admin, notFound},
	{"PUT /api/cleanup/eps", admin, notFound},
	{"POST /api/cleanup/eps/{id}/restore", admin, notFound},
	{"GET /api/albums/{id}/deletion", admin, notFound},
	{"DELETE /api/albums/{id}", admin, notFound},
	{"GET /api/cleanup/albums", admin, notFound},
	{"POST /api/cleanup/albums/{id}/restore", admin, notFound},
	{"GET /api/covercheck/status", admin, notFound},
	{"POST /api/covercheck/run", admin, notFound},
	{"PUT /api/covercheck/settings", admin, notFound},
	{"GET /api/covercheck/albums", admin, notFound},
	{"GET /api/import-history", admin, notFound},
	{"POST /api/import-history/review", admin, notFound},
	{"GET /api/albums/{id}/covercheck", admin, notFound},
	{"POST /api/albums/{id}/covercheck", admin, notFound},
	{"POST /api/albums/{id}/covercheck/ignore", admin, notFound},
	{"POST /api/albums/{id}/covercheck/unignore", admin, notFound},
	{"POST /api/artistinfo/run", admin, notFound},
	{"GET /api/artistfiles", admin, notFound},
	{"PUT /api/artistfiles/settings", admin, notFound},
	{"POST /api/artistfiles/run", admin, notFound},
	{"GET /api/app/web", session, ""},
	{"GET /api/app/android", session, notFound},
	{"GET /api/app/android/apk", session, notFound},
	{"POST /api/discovery/sync", admin, notFound},
	{"GET /api/settings/discovery", admin, notFound},
	{"PUT /api/settings/discovery", admin, notFound},
	{"GET /api/users", admin, ""},
	{"POST /api/users", admin, ""},
	{"PATCH /api/users/{id}", admin, ""},
	{"DELETE /api/users/{id}", admin, ""},
	{"POST /api/users/{id}/reset-login-security", admin, ""},
	{"/api/", public, ""},
	{"GET /api/tracks/{id}/stream", session, ""},
	{"GET /api/albums/{id}/cover", session, ""},
	{"GET /api/cast/{token}/tracks/{id}/stream", castToken, notFound},
	{"OPTIONS /api/cast/{token}/tracks/{id}/stream", public, ""},
	{"GET /api/cast/{token}/albums/{id}/cover", castToken, notFound},
	{"OPTIONS /api/cast/{token}/albums/{id}/cover", public, ""},
	{"GET /api/playback/events", session, notFound},
	{"GET /api/albums/{id}/retouch/image", admin, notFound},
	{"GET /api/artists/{id}/image", session, ""},
	{"GET /api/users/{id}/avatar", session, ""},
	{"GET /api/acquisition/cover/{mbid}", session, notFound},
	{"GET /api/albums/{id}/cover/candidates/{candidate}/preview", admin, notFound},
	{"/rest/", public, ""},
	{"/", public, ""},
}

// TestRouteTableComplete compares the table with the patterns in the sources.
func TestRouteTableComplete(t *testing.T) {
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	consts := map[string]ast.Expr{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
		ast.Inspect(f, func(n ast.Node) bool {
			if v, ok := n.(*ast.ValueSpec); ok {
				for i := range min(len(v.Names), len(v.Values)) {
					consts[v.Names[i].Name] = v.Values[i]
				}
			}
			return true
		})
	}
	// value resolves literals, constants and concatenations of them.
	var value func(e ast.Expr) (string, bool)
	value = func(e ast.Expr) (string, bool) {
		switch e := e.(type) {
		case *ast.BasicLit:
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		case *ast.Ident:
			c, ok := consts[e.Name]
			if !ok {
				return "", false
			}
			return value(c)
		case *ast.BinaryExpr:
			x, okx := value(e.X)
			y, oky := value(e.Y)
			return x + y, okx && oky && e.Op == token.ADD
		}
		return "", false
	}
	var registered []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc" {
				return true
			}
			p, ok := value(call.Args[0])
			if !ok {
				t.Errorf("%s: route pattern is not a constant", fset.Position(call.Pos()))
				return true
			}
			registered = append(registered, p)
			return true
		})
	}
	var listed []string
	for _, r := range routeTable {
		listed = append(listed, r.pattern)
	}
	// The catch-all and the mount of the API mux share the pattern "/api/".
	slices.Sort(registered)
	registered = slices.Compact(registered)
	slices.Sort(listed)
	for _, p := range registered {
		if !slices.Contains(listed, p) {
			t.Errorf("route %q is missing in routeTable", p)
		}
	}
	for _, p := range listed {
		if !slices.Contains(registered, p) {
			t.Errorf("route %q in routeTable is not registered", p)
		}
	}
	if !t.Failed() && !slices.Equal(registered, listed) {
		t.Error("a route is listed or registered twice")
	}
}

// bareServer serves with the required services only; tweak may add some.
func bareServer(t *testing.T, tweak func(d *Deps)) *httptest.Server {
	t.Helper()
	pool := testdb.New(t)
	root, web := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	setupToken, err := auth.SetupTokenFrom(testSetupToken)
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{
		SetupToken: setupToken, Library: library.New(pool), Scanner: scanner.New(pool, root, 1, log),
		Auth: auth.New(pool), MusicDir: root, WebDir: web, Log: log,
	}
	if tweak != nil {
		tweak(&d)
	}
	app := New(context.Background(), d)
	t.Cleanup(app.Close)
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(srv.Close)
	return srv
}

// answer sends an empty request and returns "status body" and the headers.
func answer(t *testing.T, c *http.Client, method, url string) (string, http.Header) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(res.StatusCode) + " " + strings.TrimSuffix(string(body), "\n"), res.Header
}

// routeRequest turns a pattern into a request. Wildcards get a value that no
// handler accepts as an ID, so that a missing service must answer before the
// ID is looked at, and other handlers stop early.
func routeRequest(pattern string) (method, path string) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = "GET", pattern
	}
	for {
		before, rest, ok := strings.Cut(path, "{")
		if !ok {
			return method, path
		}
		_, after, _ := strings.Cut(rest, "}")
		path = before + "%21" + after
	}
}

// userClients returns clients without a session, of a normal user and of an admin.
func userClients(t *testing.T, srv *httptest.Server) (anon, user, boss *http.Client) {
	t.Helper()
	loginAdmin(t, srv)
	boss = client
	res := send(t, boss, "POST", srv.URL+"/api/users", map[string]string{"username": "user", "password": "correct horse"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	user = newClient(t)
	res = send(t, user, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "user", "password": "correct horse"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", res.StatusCode)
	}
	anon = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return anon, user, boss
}

// publicAnswers are the answers of the public routes on a bare server, after
// setup, to an empty request without a session.
var publicAnswers = map[string]string{
	"GET /api/health":               `200 {"status":"ok"}`,
	"GET /api/auth/status":          `200 {"setupRequired":false,"user":null,"transcode":false,"passkeys":false}`,
	"POST /api/auth/setup":          `400 {"error":"invalid JSON body"}`,
	"POST /api/auth/login":          `400 {"error":"invalid JSON body"}`,
	"POST /api/auth/logout":         `204 `,
	"POST /api/auth/passkey/begin":  notFound,
	"POST /api/auth/passkey/finish": notFound,
	// A redirect to the settings page.
	"GET /api/spotify/callback":                    `303 <a href="/settings/spotify?reason=unavailable&amp;spotify=error">See Other</a>.` + "\n",
	"OPTIONS /api/cast/{token}/tracks/{id}/stream": `204 `,
	"OPTIONS /api/cast/{token}/albums/{id}/cover":  `204 `,
	"/api/": notFound,
	// Without app passwords /rest/ falls through to the web app.
	"/rest/": `200 <!doctype html>`,
	"/":      `200 <!doctype html>`,
}

func TestRouteAccess(t *testing.T) {
	srv := bareServer(t, nil)
	anon, user, boss := userClients(t, srv)

	for _, r := range routeTable {
		t.Run(r.pattern, func(t *testing.T) {
			method, path := routeRequest(r.pattern)
			url := srv.URL + path
			check := func(who string, c *http.Client, want string) {
				t.Helper()
				got, h := answer(t, c, method, url)
				if got != want {
					t.Errorf("%s: got %q, want %q", who, got, want)
				}
				if want == notFound && h.Get("Cache-Control") != "" {
					t.Errorf("%s: Cache-Control = %q on a 404", who, h.Get("Cache-Control"))
				}
			}
			allowed := user
			switch r.level {
			case public:
				check("anonymous", anon, publicAnswers[r.pattern])
				return
			case castToken, homeKey:
				check("anonymous", anon, r.bare)
				return
			case session:
				check("anonymous", anon, noSession)
			case admin:
				check("anonymous", anon, noSession)
				check("user", user, adminOnly)
				allowed = boss
			}
			switch {
			case r.bare != "":
				check("allowed", allowed, r.bare)
			case r.level == session:
				// Past the session check and on a registered route. Admin
				// routes that work without optional services are not run.
				if got, _ := answer(t, user, method, url); got == noSession || got == adminOnly || got == notFound {
					t.Errorf("user: got %q", got)
				}
			}
		})
	}
}

// Guards that depend on more than one service, or do more than answer 404.
func TestRouteGuards(t *testing.T) {
	// The import and the themes need playlists as well.
	srv := bareServer(t, func(d *Deps) {
		d.PlaylistImport = &playlistimport.Service{}
		d.Discovery = discovery.New(nil, d.Library)
		d.Playback = &playback.Service{}
	})
	_, user, _ := userClients(t, srv)
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/playlist-import", notFound},
		{"GET", "/api/playlists/1/import", notFound},
		{"POST", "/api/themes/%21/playlist", notFound},
		{"PUT", "/api/playback/devices/%21", `400 {"error":"invalid device id"}`},
	} {
		if got, _ := answer(t, user, c.method, srv.URL+c.path); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

// The routes that check their own credentials, with the services for it.
func TestRouteOwnCredentials(t *testing.T) {
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Pool = pool
		d.AppPasswords = auth.NewAppPasswords(d.Auth, d.Keys, log)
		d.HomeAssistantKeys = auth.NewHomeAssistantKeys(d.Auth, log)
	})
	anon := &http.Client{}
	if got, _ := answer(t, anon, "GET", srv.URL+"/api/home-assistant/queue"); got != `401 {"error":"invalid key"}` {
		t.Errorf("/api/home-assistant/queue: got %q", got)
	}
	for _, path := range []string{"/api/cast/x/tracks/1/stream", "/api/cast/x/albums/1/cover"} {
		if got, _ := answer(t, anon, "GET", srv.URL+path); got != badCastToken {
			t.Errorf("%s: got %q, want %q", path, got, badCastToken)
		}
	}
	if got, _ := answer(t, anon, "GET", srv.URL+"/rest/ping.view"); !strings.HasPrefix(got, "200 ") || !strings.Contains(got, "subsonic-response") {
		t.Errorf("/rest/ping.view: got %q", got)
	}
}
