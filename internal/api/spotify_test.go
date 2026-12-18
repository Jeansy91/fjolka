package api

import (
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/safehttp"
	"github.com/jeansy91/fjolka/internal/spotifyaccount"
	"github.com/jeansy91/fjolka/internal/spotifyaccount/spotifytest"
)

const spOwn = "0123456789abcdefghij01"

func spotifyServer(t *testing.T) (*httptest.Server, *spotifytest.Stub) {
	t.Helper()
	safehttp.AllowLoopback = true
	t.Cleanup(func() { safehttp.AllowLoopback = false })
	stub := spotifytest.New(t)
	stub.Playlists = []spotifytest.Playlist{
		{ID: spOwn, Name: "My Roadtrip", OwnerID: "jens", Tracks: []spotifytest.Track{
			{ID: "t1", Name: "Song One", Artists: []string{"Band"}, Album: "First", ISRC: "GBAYE9700001", Ms: 200000},
		}},
		{ID: "0123456789abcdefghij02", Name: "Foreign", OwnerID: "someone", Hidden: true, Tracks: []spotifytest.Track{{ID: "x"}}},
	}
	stub.Liked = []spotifytest.Track{{ID: "l1", Name: "Liked One", Artists: []string{"Band"}, Album: "L", Ms: 100000}, {ID: "l2", Name: "Liked Two", Artists: []string{"Band"}, Album: "L", Ms: 100000}}
	keys, err := auth.NewKeys(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		sp := spotifyaccount.New(spotifyaccount.Options{Pool: pool, Keys: keys, AccountsURL: stub.URL, APIURL: stub.URL, Log: log})
		d.Spotify = sp
		d.PlaylistImport = playlistimport.New(playlistimport.Options{
			Pool: pool, Playlists: d.Playlists, MB: musicbrainz.New(musicbrainz.Options{}), Log: log, DeepEvery: -1,
			Registry: playlistimport.DefaultRegistry(playlistimport.ProviderOptions{Spotify: sp}),
		})
	})
	return srv, stub
}

func TestSpotifyConnectionAPI(t *testing.T) {
	srv, stub := spotifyServer(t)
	anon := newClient(t)
	for _, c := range [][2]string{
		{"GET", "/api/spotify/connection"}, {"PUT", "/api/spotify/app"}, {"POST", "/api/spotify/connect"}, {"POST", "/api/spotify/callback"},
		{"DELETE", "/api/spotify/connection"}, {"GET", "/api/spotify/playlists"},
	} {
		if res := send(t, anon, c[0], srv.URL+c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	api := srv.URL + "/api/spotify"

	// Nothing set up yet.
	var conn map[string]any
	getJSON(t, api+"/connection", &conn)
	if conn["configured"] != false || conn["connected"] != false || conn["redirectUri"] != spotifyaccount.DefaultRedirectURI {
		t.Errorf("connection %v", conn)
	}
	res := send(t, client, "POST", api+"/connect", nil)
	if b := decodeObj(t, res); res.StatusCode != 409 || b["code"] != "spotify_no_app" {
		t.Errorf("connect without app: %d %v", res.StatusCode, b)
	}
	res = send(t, client, "PUT", api+"/app", jsonObj{"clientId": "not valid!"})
	if b := decodeObj(t, res); res.StatusCode != 400 || b["code"] != "invalid_client_id" {
		t.Errorf("bad client id: %d %v", res.StatusCode, b)
	}
	res = send(t, client, "PUT", api+"/app", jsonObj{"clientId": stub.ClientID, "redirectUri": "http://localhost:8888/callback"})
	if b := decodeObj(t, res); res.StatusCode != 400 || b["code"] != "invalid_redirect" {
		t.Errorf("localhost: %d %v", res.StatusCode, b)
	}
	res = send(t, client, "PUT", api+"/app", jsonObj{"clientId": stub.ClientID})
	conn = decodeObj(t, res)
	if res.StatusCode != 200 || conn["configured"] != true || conn["clientId"] != stub.ClientID || conn["connected"] != false {
		t.Errorf("app %d %v", res.StatusCode, conn)
	}

	// The playlist list needs the connection.
	res = send(t, client, "GET", api+"/playlists", nil)
	if b := decodeObj(t, res); res.StatusCode != 409 || b["code"] != "spotify_not_connected" {
		t.Errorf("playlists not connected: %d %v", res.StatusCode, b)
	}
	// Liked Songs can't be imported without it either.
	res = send(t, client, "POST", srv.URL+"/api/playlist-import", jsonObj{"provider": "spotify", "ref": "me:liked"})
	if b := decodeObj(t, res); res.StatusCode != 409 || b["code"] != "account_required" {
		t.Errorf("liked not connected: %d %v", res.StatusCode, b)
	}

	// Connect: a declined attempt, a wrong state, then the real one.
	res = send(t, client, "POST", api+"/connect", nil)
	started := decodeObj(t, res)
	authURL, _ := started["authorizeUrl"].(string)
	if res.StatusCode != 200 || !strings.HasPrefix(authURL, stub.URL+"/authorize?") || started["redirectUri"] != spotifyaccount.DefaultRedirectURI {
		t.Fatalf("connect %d %v", res.StatusCode, started)
	}
	state := mustQuery(t, authURL).Get("state")
	res = send(t, client, "POST", api+"/callback", jsonObj{"url": spotifyaccount.DefaultRedirectURI + "?error=access_denied&state=" + state})
	if b := decodeObj(t, res); res.StatusCode != 400 || b["code"] != "spotify_denied" {
		t.Errorf("denied: %d %v", res.StatusCode, b)
	}
	res = send(t, client, "POST", api+"/callback", jsonObj{"url": spotifyaccount.DefaultRedirectURI + "?code=abc&state=wrong"})
	if b := decodeObj(t, res); res.StatusCode != 400 || b["code"] != "spotify_bad_state" {
		t.Errorf("bad state: %d %v", res.StatusCode, b)
	}
	res = send(t, client, "POST", api+"/callback", jsonObj{"url": "http://127.0.0.1:8888/callback"})
	if b := decodeObj(t, res); res.StatusCode != 400 || b["code"] != "spotify_bad_address" {
		t.Errorf("no code: %d %v", res.StatusCode, b)
	}
	pasted := stub.Approve(t, authURL)
	res = send(t, client, "POST", api+"/callback", jsonObj{"url": pasted})
	conn = decodeObj(t, res)
	if res.StatusCode != 200 || conn["connected"] != true || conn["displayName"] != "Jens" {
		t.Fatalf("callback %d %v", res.StatusCode, conn)
	}
	if strings.Contains(strings.ToLower(toJSON(t, conn)), "token") {
		t.Errorf("the answer mentions a token: %v", conn)
	}

	// The lists: own and collaborative ones are importable, Liked Songs come with a count.
	var lists struct {
		Liked map[string]any   `json:"liked"`
		Items []map[string]any `json:"items"`
	}
	getJSON(t, api+"/playlists", &lists)
	if len(lists.Items) != 2 || lists.Liked["trackCount"] != 2.0 || lists.Liked["imported"] != false ||
		lists.Items[0]["owned"] != true || lists.Items[1]["owned"] != false || lists.Items[0]["name"] != "My Roadtrip" || lists.Items[0]["imported"] != false {
		t.Errorf("lists %+v", lists)
	}

	// Import by reference, then both show as imported.
	res = send(t, client, "POST", srv.URL+"/api/playlist-import", jsonObj{"provider": "spotify", "ref": spOwn, "sync": true})
	created := decodeObj(t, res)
	if res.StatusCode != 201 || created["import"].(jsonObj)["total"] != 1.0 || created["import"].(jsonObj)["sync"] != true {
		t.Fatalf("import %d %v", res.StatusCode, created)
	}
	res = send(t, client, "POST", srv.URL+"/api/playlist-import", jsonObj{"provider": "spotify", "ref": "me:liked", "name": "Lieblingssongs von Spotify"})
	if res.StatusCode != 201 {
		t.Fatalf("liked import %d %v", res.StatusCode, decodeObj(t, res))
	}
	getJSON(t, api+"/playlists", &lists)
	if lists.Items[0]["imported"] != true || lists.Items[0]["playlistId"] != created["playlistId"] || lists.Liked["imported"] != true || lists.Items[1]["imported"] != false {
		t.Errorf("marked lists %+v", lists)
	}

	// The link form still works for the same list (spotify:liked too).
	res = send(t, client, "POST", srv.URL+"/api/playlist-import/preview", jsonObj{"url": "spotify:liked"})
	if pv := decodeObj(t, res); res.StatusCode != 200 || pv["trackCount"] != 2.0 || pv["provider"] != "spotify" {
		t.Errorf("preview liked %d %v", res.StatusCode, pv)
	}

	// Disconnect.
	if res := send(t, client, "DELETE", api+"/connection", nil); res.StatusCode != 204 {
		t.Errorf("disconnect %d", res.StatusCode)
	}
	getJSON(t, api+"/connection", &conn)
	if conn["connected"] != false || conn["configured"] != true {
		t.Errorf("after disconnect %v", conn)
	}
}

func TestSpotifyRedirectOnFjolkaItself(t *testing.T) {
	srv, stub := spotifyServer(t)
	loginAdmin(t, srv)
	api := srv.URL + "/api/spotify"
	redirectURI := "https://music.example.com/api/spotify/callback"
	if res := send(t, client, "PUT", api+"/app", jsonObj{"clientId": stub.ClientID, "redirectUri": redirectURI}); res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	started := decodeObj(t, send(t, client, "POST", api+"/connect", nil))
	if started["redirectUri"] != redirectURI {
		t.Fatalf("%v", started)
	}
	pasted := stub.Approve(t, started["authorizeUrl"].(string))
	q := mustQuery(t, pasted)
	// The browser lands on Fjolka with the cookie: connected, back to the settings.
	noFollow := *client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := noFollow.Get(api + "/callback?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || loc != "/settings/spotify?spotify=connected" {
		t.Errorf("redirect %d %q", res.StatusCode, loc)
	}
	// Used up: again is an error, and so is a stranger without a session.
	res, _ = noFollow.Get(api + "/callback?" + q.Encode())
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "spotify=error") || !strings.Contains(loc, "reason=state") {
		t.Errorf("again %q", loc)
	}
	anon := newClient(t)
	anon.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, _ = anon.Get(api + "/callback?" + q.Encode())
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "reason=login") {
		t.Errorf("anonymous %q", loc)
	}
	res, _ = noFollow.Get(api + "/callback?error=access_denied&state=x")
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "reason=denied") {
		t.Errorf("denied %q", loc)
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
