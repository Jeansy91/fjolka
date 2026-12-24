package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
)

// withSubsonic enables the Subsonic API and the app password endpoints.
func withSubsonic(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
	keys, err := auth.NewKeys("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	if err != nil {
		panic(err)
	}
	d.Pool = pool
	d.Version = "test"
	d.AppPasswords = auth.NewAppPasswords(d.Auth, keys, log)
}

type appPassword struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	Secret     string  `json:"secret"`
}

func createAppPassword(t *testing.T, c *http.Client, srv *httptest.Server, name string) appPassword {
	t.Helper()
	res := send(t, c, "POST", srv.URL+"/api/me/app-passwords", map[string]string{"name": name})
	if res.StatusCode != 200 {
		t.Fatalf("create app password: %d", res.StatusCode)
	}
	var p appPassword
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func rest(t *testing.T, srv *httptest.Server, method string, q url.Values) (*http.Response, string) {
	t.Helper()
	res, err := http.Get(srv.URL + "/rest/" + method + "?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestAppPasswordEndpoints(t *testing.T) {
	srv, _ := setupWith(t, withSubsonic)
	anon := newClient(t)
	for _, c := range [][2]string{{"GET", "/api/me/app-passwords"}, {"POST", "/api/me/app-passwords"}, {"DELETE", "/api/me/app-passwords/1"}} {
		if res := send(t, anon, c[0], srv.URL+c[1], map[string]string{"name": "x"}); res.StatusCode != 401 {
			t.Errorf("%v without login: %d", c, res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	admin := client
	p := createAppPassword(t, admin, srv, "Symfonium on Pixel")
	if p.Name != "Symfonium on Pixel" || len(p.Secret) != 20 || p.ID == 0 {
		t.Fatalf("created = %+v", p)
	}

	// The list never contains secrets.
	res := send(t, admin, "GET", srv.URL+"/api/me/app-passwords", nil)
	raw, _ := io.ReadAll(res.Body)
	if strings.Contains(string(raw), p.Secret) || strings.Contains(string(raw), "secret") || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("list leaks or caches: %s", raw)
	}
	var list struct {
		Items []appPassword `json:"items"`
		Max   int           `json:"max"`
	}
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Items) != 1 || list.Items[0].LastUsedAt != nil || list.Max != auth.MaxAppPasswords {
		t.Fatalf("list = %s %v", raw, err)
	}

	// The secret works for the Subsonic API; the account password doesn't.
	q := url.Values{"u": {"jens"}, "p": {p.Secret}, "v": {"1.16.1"}, "c": {"test"}, "f": {"json"}}
	if _, body := rest(t, srv, "ping", q); !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("ping with app password: %s", body)
	}
	q.Set("p", "correct horse")
	if _, body := rest(t, srv, "ping", q); !strings.Contains(body, `"code":40`) {
		t.Errorf("ping with account password: %s", body)
	}
	q.Set("p", p.Secret)
	res = send(t, admin, "GET", srv.URL+"/api/me/app-passwords", nil)
	_ = json.NewDecoder(res.Body).Decode(&list)
	if list.Items[0].LastUsedAt == nil {
		t.Error("last use not shown")
	}

	// Validation and limits.
	for _, name := range []string{"", "   ", strings.Repeat("x", 65)} {
		if res := send(t, admin, "POST", srv.URL+"/api/me/app-passwords", map[string]string{"name": name}); res.StatusCode != 400 {
			t.Errorf("name %q: %d", name, res.StatusCode)
		}
	}
	for i := 1; i < auth.MaxAppPasswords; i++ {
		createAppPassword(t, admin, srv, "app")
	}
	if res := send(t, admin, "POST", srv.URL+"/api/me/app-passwords", map[string]string{"name": "too many"}); res.StatusCode != 409 {
		t.Errorf("21st app password: %d", res.StatusCode)
	}

	// Nobody manages the app passwords of others, admins included.
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("anna login: %d", res.StatusCode)
	}
	res = send(t, anna, "GET", srv.URL+"/api/me/app-passwords", nil)
	var annas struct{ Items []appPassword }
	_ = json.NewDecoder(res.Body).Decode(&annas)
	if len(annas.Items) != 0 {
		t.Errorf("anna sees %d app passwords", len(annas.Items))
	}
	if res := send(t, anna, "DELETE", srv.URL+"/api/me/app-passwords/"+itoa(p.ID), nil); res.StatusCode != 404 {
		t.Errorf("anna revokes jens's: %d", res.StatusCode)
	}
	if _, body := rest(t, srv, "ping", q); !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("still works after anna's attempt: %s", body)
	}

	// Revoking stops the app at once.
	if res := send(t, admin, "DELETE", srv.URL+"/api/me/app-passwords/"+itoa(p.ID), nil); res.StatusCode != 204 {
		t.Fatalf("revoke: %d", res.StatusCode)
	}
	if _, body := rest(t, srv, "ping", q); !strings.Contains(body, `"code":40`) {
		t.Errorf("ping after revoking: %s", body)
	}
	if res := send(t, admin, "DELETE", srv.URL+"/api/me/app-passwords/"+itoa(p.ID), nil); res.StatusCode != 404 {
		t.Errorf("revoke twice: %d", res.StatusCode)
	}
	if res := send(t, admin, "DELETE", srv.URL+"/api/me/app-passwords/abc", nil); res.StatusCode != 400 {
		t.Errorf("bad id: %d", res.StatusCode)
	}
}

func TestSubsonicOverHTTP(t *testing.T) {
	srv, pool := setupWith(t, withSubsonic)
	loginAdmin(t, srv)
	p := createAppPassword(t, client, srv, "Feishin")
	q := url.Values{"apiKey": {p.Secret}, "v": {"1.16.1"}, "c": {"test"}, "f": {"json"}}

	var albums struct {
		R struct {
			List struct {
				Album []struct{ ID, Name, CoverArt string } `json:"album"`
			} `json:"albumList2"`
		} `json:"subsonic-response"`
	}
	_, body := rest(t, srv, "getAlbumList2", mergeQ(q, "type", "alphabeticalByName"))
	if err := json.Unmarshal([]byte(body), &albums); err != nil || len(albums.R.List.Album) != 5 {
		t.Fatalf("albums: %v %s", err, body)
	}
	var sigur string
	for _, a := range albums.R.List.Album {
		if a.Name == "Album 3" {
			sigur = a.CoverArt
			if a.CoverArt == "" {
				t.Fatalf("album with folder image has no coverArt: %+v", a)
			}
		}
	}

	// Covers are the web app's: thumbnails as WebP, the original, with ETag revalidation.
	res, err := http.Get(srv.URL + "/rest/getCoverArt?" + mergeQ(q, "id", sigur, "size", "100").Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	img, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/webp" || len(img) < 100 || res.Header.Get("ETag") == "" || res.Header.Get("Cache-Control") != "private, max-age=86400" { // "v" is the protocol version here
		t.Errorf("thumbnail: %d %s %d bytes etag=%q", res.StatusCode, res.Header.Get("Content-Type"), len(img), res.Header.Get("ETag"))
	}
	req, _ := http.NewRequest("GET", srv.URL+"/rest/getCoverArt?"+mergeQ(q, "id", sigur, "size", "100").Encode(), nil)
	req.Header.Set("If-None-Match", res.Header.Get("ETag"))
	if res2, err := http.DefaultClient.Do(req); err != nil || res2.StatusCode != 304 {
		t.Errorf("revalidation: %v %v", res2, err)
	}
	res, err = http.Get(srv.URL + "/rest/getCoverArt?" + mergeQ(q, "id", sigur).Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("original cover: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	// An album whose image can't be read has no cover.
	var noCover int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM albums WHERE cover_path IS NULL LIMIT 1`).Scan(&noCover); err != nil {
		t.Fatal(err)
	}
	if res, _ := rest(t, srv, "getCoverArt", mergeQ(q, "id", "al-"+itoa(noCover))); res.StatusCode != 404 {
		t.Errorf("no cover: %d", res.StatusCode)
	}

	// Streams: original with range, and a transcode.
	var song struct {
		R struct {
			Songs struct {
				Song []struct{ ID string } `json:"song"`
			} `json:"randomSongs"`
		} `json:"subsonic-response"`
	}
	_, body = rest(t, srv, "getRandomSongs", mergeQ(q, "size", "1"))
	if err := json.Unmarshal([]byte(body), &song); err != nil || len(song.R.Songs.Song) != 1 {
		t.Fatalf("random song: %v %s", err, body)
	}
	id := song.R.Songs.Song[0].ID
	req, _ = http.NewRequest("GET", srv.URL+"/rest/stream?"+mergeQ(q, "id", id).Encode(), nil)
	req.Header.Set("Range", "bytes=0-9")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 206 {
		t.Errorf("range: %v %v", res, err)
	}
	if res, _ := rest(t, srv, "stream", mergeQ(q, "id", id, "format", "opus", "maxBitRate", "96")); res.Header.Get("Content-Type") != "audio/ogg" {
		t.Errorf("opus stream: %s", res.Header.Get("Content-Type"))
	}

	// Cross-site posts are blocked for the web API but not for /rest (it has no cookies).
	form := url.Values{"apiKey": {p.Secret}, "v": {"1.16.1"}, "c": {"web"}, "f": {"json"}}
	post, _ := http.NewRequest("POST", srv.URL+"/rest/ping", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", "https://feishin.example")
	post.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err = http.DefaultClient.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(b), `"status":"ok"`) || res.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("cross-origin form post: %d %s", res.StatusCode, b)
	}
	web, _ := http.NewRequest("POST", srv.URL+"/api/scan", nil)
	web.Header.Set("Sec-Fetch-Site", "cross-site")
	if res, err := client.Do(web); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site web API post: %v %v", res, err)
	}
}

func mergeQ(q url.Values, kv ...string) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Set(kv[i], kv[i+1])
	}
	return out
}

// TestSubsonicSharesStateWithWebApp checks that what a Subsonic app does shows
// in the web app (likes, history) and that the mixes and lyrics are wired up.
func TestSubsonicSharesStateWithWebApp(t *testing.T) {
	srv, _ := setupWith(t, withSubsonic)
	loginAdmin(t, srv)
	p := createAppPassword(t, client, srv, "Symfonium")
	q := url.Values{"apiKey": {p.Secret}, "v": {"1.16.1"}, "c": {"test"}, "f": {"json"}}

	var songs struct {
		R struct {
			S struct {
				Song []struct{ ID, Title string } `json:"song"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	_, body := rest(t, srv, "search3", mergeQ(q, "query", "", "songCount", "1", "albumCount", "0", "artistCount", "0"))
	if err := json.Unmarshal([]byte(body), &songs); err != nil || len(songs.R.S.Song) != 1 {
		t.Fatalf("search3: %v %s", err, body)
	}
	id, title := songs.R.S.Song[0].ID, songs.R.S.Song[0].Title

	for _, call := range []string{"star", "scrobble"} {
		if _, body := rest(t, srv, call, mergeQ(q, "id", id)); !strings.Contains(body, `"status":"ok"`) {
			t.Fatalf("%s: %s", call, body)
		}
	}
	var liked, plays struct {
		Items []struct {
			Title string `json:"title"`
			Track struct {
				Title string `json:"title"`
			} `json:"track"`
		} `json:"items"`
	}
	getJSON(t, srv.URL+"/api/likes", &liked)
	getJSON(t, srv.URL+"/api/plays", &plays)
	if len(liked.Items) != 1 || liked.Items[0].Title != title || len(plays.Items) != 1 || plays.Items[0].Track.Title != title {
		t.Errorf("web app sees likes %+v and plays %+v for %q", liked, plays, title)
	}

	// The discovery radio answers getSimilarSongs: it starts with the song itself, as /api/radio does.
	var sim struct {
		R struct {
			S struct {
				Song []struct{ ID string } `json:"song"`
			} `json:"similarSongs"`
		} `json:"subsonic-response"`
	}
	_, body = rest(t, srv, "getSimilarSongs", mergeQ(q, "id", id, "count", "3"))
	if err := json.Unmarshal([]byte(body), &sim); err != nil || len(sim.R.S.Song) != 3 || sim.R.S.Song[0].ID != id {
		t.Errorf("getSimilarSongs: %v %s", err, body)
	}

	// The mixes of the discovery engine are playlists (maybe none yet), and lyrics answer.
	for _, call := range []string{"getPlaylists", "getLyricsBySongId", "getNowPlaying", "getStarred2", "getPlayQueue", "getBookmarks"} {
		if _, body := rest(t, srv, call, mergeQ(q, "id", id)); !strings.Contains(body, `"status":"ok"`) {
			t.Errorf("%s: %s", call, body)
		}
	}
}
