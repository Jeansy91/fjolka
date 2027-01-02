package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
)

const (
	acqArtist = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	acqOKC    = "b1392450-e666-3926-a536-22c65f834433"
	acqKidA   = "c1392450-e666-3926-a536-22c65f834433"
	acqAmn    = "d1392450-e666-3926-a536-22c65f834433"
)

// stubMusicBrainz serves one artist with three albums.
func stubMusicBrainz(t *testing.T) *httptest.Server {
	t.Helper()
	g := func(id, title, date string) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"primary-type":"Album","secondary-types":[],"first-release-date":%q,"score":95,
			"artist-credit":[{"name":"Radiohead","artist":{"id":%q,"name":"Radiohead"}}]}`, id, title, date, acqArtist)
	}
	groups := []string{g(acqOKC, "OK Computer", "1997-05-21"), g(acqKidA, "Kid A", "2000-10-02"), g(acqAmn, "Amnesiac", "2001-06-05")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/ws/2/artist" && q.Get("query") != "":
			fmt.Fprintf(w, `{"artists":[{"id":%q,"name":"Radiohead","type":"Group","score":100}]}`, acqArtist)
		case r.URL.Path == "/ws/2/release-group" && q.Get("query") != "":
			fmt.Fprintf(w, `{"release-groups":[%s]}`, strings.Join(groups, ","))
		case r.URL.Path == "/ws/2/release-group" && q.Get("artist") == acqArtist:
			fmt.Fprintf(w, `{"release-group-count":3,"release-groups":[%s]}`, strings.Join(groups, ","))
		case strings.HasPrefix(r.URL.Path, "/ws/2/release-group/"):
			for _, grp := range groups {
				if strings.Contains(grp, `"`+strings.TrimPrefix(r.URL.Path, "/ws/2/release-group/")+`"`) {
					_, _ = w.Write([]byte(grp))
					return
				}
			}
			http.NotFound(w, r)
		case r.URL.Path == "/ws/2/artist/"+acqArtist:
			fmt.Fprintf(w, `{"id":%q,"name":"Radiohead","type":"Group"}`, acqArtist)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// setupAcquisition starts a server with the acquisition service, an admin ("jens") and a member ("anna").
func setupAcquisition(t *testing.T, online bool) (*httptest.Server, *pgxpool.Pool, *http.Client, *http.Client) {
	t.Helper()
	mb := stubMusicBrainz(t)
	caa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, acqOKC+"/front-250") {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(caa.Close)
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, _ *slog.Logger) {
		d.Acquisition = acquisition.New(acquisition.Options{
			Pool: pool, Settings: settings.New(pool), MB: musicbrainz.New(musicbrainz.Options{BaseURL: mb.URL, Retries: 1}),
			Online: online, CoverArtURL: caa.URL, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	})
	loginAdmin(t, srv)
	admin := client
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode != http.StatusCreated && res.StatusCode != 200 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	return srv, pool, admin, anna
}

// call sends a request and decodes a JSON answer into a map (nil for an empty one).
func call(t *testing.T, c *http.Client, method, url string, body any) (int, map[string]any) {
	t.Helper()
	res := send(t, c, method, url, body)
	b, _ := io.ReadAll(res.Body)
	var out map[string]any
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, url, err, b)
		}
	}
	return res.StatusCode, out
}

func items(m map[string]any) []any { v, _ := m["items"].([]any); return v }

func TestAcquisitionAccess(t *testing.T) {
	srv, _, admin, anna := setupAcquisition(t, true)
	anon := newClient(t)
	id := "00000000-0000-4000-8000-000000000001"
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/acquisition/info"}, {"GET", "/api/acquisition/search?q=x"}, {"GET", "/api/acquisition/artists/" + id},
		{"GET", "/api/acquisition/cover/" + id}, {"GET", "/api/artists/1/missing"},
		{"GET", "/api/requests"}, {"POST", "/api/requests"}, {"DELETE", "/api/requests/1"}, {"GET", "/api/monitored"}, {"GET", "/api/wanted"},
		{"POST", "/api/requests/1/approve"}, {"POST", "/api/requests/1/reject"}, {"PATCH", "/api/monitored/" + id}, {"DELETE", "/api/monitored/" + id},
		{"DELETE", "/api/wanted/" + id}, {"GET", "/api/settings/requests"}, {"PUT", "/api/settings/requests"},
	} {
		if res := send(t, anon, c.method, srv.URL+c.path, nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c.method, c.path, res.StatusCode)
		}
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/requests/1/approve"}, {"POST", "/api/requests/1/reject"}, {"PATCH", "/api/monitored/" + id}, {"DELETE", "/api/monitored/" + id},
		{"DELETE", "/api/wanted/" + id}, {"GET", "/api/settings/requests"}, {"PUT", "/api/settings/requests"}, {"GET", "/api/requests?scope=all"},
	} {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as member: %d", c.method, c.path, res.StatusCode)
		}
	}
	// Members read what everybody may see.
	for _, p := range []string{"/api/acquisition/info", "/api/requests", "/api/monitored", "/api/wanted"} {
		if res := send(t, anna, "GET", srv.URL+p, nil); res.StatusCode != 200 {
			t.Errorf("GET %s as member: %d", p, res.StatusCode)
		}
	}
	_ = admin
}

func TestAcquisitionWithoutService(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/acquisition/info"}, {"GET", "/api/acquisition/search?q=x"}, {"GET", "/api/requests"}, {"POST", "/api/requests"},
		{"GET", "/api/monitored"}, {"GET", "/api/wanted"}, {"GET", "/api/settings/requests"}, {"GET", "/api/artists/1/missing"},
		{"GET", "/api/acquisition/cover/b1392450-e666-3926-a536-22c65f834433"},
	} {
		if res := send(t, client, c.method, srv.URL+c.path, map[string]string{}); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s: %d", c.method, c.path, res.StatusCode)
		}
	}
}

func TestAcquisitionSearchAndDiscography(t *testing.T) {
	srv, pool, _, anna := setupAcquisition(t, true)
	ctx := context.Background()
	// OK Computer is in the library under the artist's MBID.
	if _, err := pool.Exec(ctx, `UPDATE artists SET mbid = $1 WHERE name = 'Artist 1'`, acqArtist); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE albums SET release_group_mbid = $1, title = 'OK Computer' WHERE title = 'Album 1'`, acqOKC); err != nil {
		t.Fatal(err)
	}

	code, res := call(t, anna, "GET", srv.URL+"/api/acquisition/search?q=radiohead", nil)
	if code != 200 {
		t.Fatalf("search: %d %v", code, res)
	}
	artists, albums := res["artists"].([]any), res["albums"].([]any)
	a := artists[0].(map[string]any)
	if a["mbid"] != acqArtist || a["libraryId"] == nil || a["monitored"] != false {
		t.Errorf("artist: %v", a)
	}
	if len(albums) != 3 || albums[0].(map[string]any)["status"] != "library" || albums[1].(map[string]any)["status"] != "none" {
		t.Errorf("albums: %v", albums)
	}
	if code, _ := call(t, anna, "GET", srv.URL+"/api/acquisition/search?q="+strings.Repeat("a", 300), nil); code != 400 {
		t.Errorf("long query: %d", code)
	}
	if code, _ := call(t, anna, "GET", srv.URL+"/api/acquisition/search?q=radiohead&type=nope", nil); code != 400 {
		t.Errorf("unknown type: %d", code)
	}
	if _, res := call(t, anna, "GET", srv.URL+"/api/acquisition/search?q=", nil); len(res["artists"].([]any)) != 0 {
		t.Errorf("empty search: %v", res)
	}
	// Sources: this server has no Deezer.
	for query, want := range map[string]int{"source=musicbrainz": 200, "source=nope": 400, "source=deezer": 503} {
		code, res := call(t, anna, "GET", srv.URL+"/api/acquisition/search?q=radiohead&"+query, nil)
		if code != want || (code == 503 && res["code"] != "deezer_off") {
			t.Errorf("%s: %d %v", query, code, res)
		}
	}
	if code, res := call(t, anna, "GET", srv.URL+"/api/acquisition/resolve?kind=artist&artist=radiohead", nil); code != 200 || res["artist"].(map[string]any)["mbid"] != acqArtist {
		t.Errorf("resolve: %d %v", code, res)
	}
	for query, want := range map[string]int{"kind=artist&artist=Nobody": 404, "kind=artist": 400, "kind=album&artist=x": 400, "kind=song&artist=x": 400} {
		if code, res := call(t, anna, "GET", srv.URL+"/api/acquisition/resolve?"+query, nil); code != want {
			t.Errorf("%s: %d %v", query, code, res)
		}
	}

	code, d := call(t, anna, "GET", srv.URL+"/api/acquisition/artists/"+acqArtist, nil)
	if code != 200 {
		t.Fatalf("discography: %d", code)
	}
	groups := d["groups"].(map[string]any)
	albumsG := groups["albums"].([]any)
	if d["online"] != true || len(albumsG) != 3 || albumsG[0].(map[string]any)["title"] != "Amnesiac" || len(groups["eps"].([]any)) != 0 || groups["others"] == nil {
		t.Errorf("discography: %v", d)
	}
	if code, _ := call(t, anna, "GET", srv.URL+"/api/acquisition/artists/nope", nil); code != 400 {
		t.Errorf("bad id: %d", code)
	}
	if code, res := call(t, anna, "GET", srv.URL+"/api/acquisition/artists/11111111-1111-4111-8111-111111111111", nil); code != 404 || res["code"] != "not_found" {
		t.Errorf("unknown artist: %d %v", code, res)
	}

	// The missing albums of the library artist.
	var artistID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Artist 1'`).Scan(&artistID); err != nil {
		t.Fatal(err)
	}
	code, miss := call(t, anna, "GET", fmt.Sprintf("%s/api/artists/%d/missing", srv.URL, artistID), nil)
	if code != 200 || miss["available"] != true || miss["owned"] != float64(1) || len(miss["groups"].(map[string]any)["albums"].([]any)) != 2 {
		t.Errorf("missing: %d %v", code, miss)
	}
	var other int64
	_ = pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Artist 2'`).Scan(&other)
	if code, miss := call(t, anna, "GET", fmt.Sprintf("%s/api/artists/%d/missing", srv.URL, other), nil); code != 200 || miss["available"] != false {
		t.Errorf("no mbid: %d %v", code, miss)
	}
	if code, _ := call(t, anna, "GET", srv.URL+"/api/artists/99999/missing", nil); code != 404 {
		t.Errorf("unknown library artist: %d", code)
	}
	if code, _ := call(t, anna, "GET", srv.URL+"/api/artists/x/missing", nil); code != 400 {
		t.Errorf("bad library id: %d", code)
	}

	// Covers come through the server; none is a 404.
	res2 := send(t, anna, "GET", srv.URL+"/api/acquisition/cover/"+acqOKC+"?size=250", nil)
	if b, _ := io.ReadAll(res2.Body); res2.StatusCode != 200 || res2.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(string(b), "\x89PNG") ||
		res2.Header.Get("Cache-Control") != "private, max-age=86400, stale-while-revalidate=2592000" {
		t.Errorf("cover: %d %s %q", res2.StatusCode, res2.Header.Get("Content-Type"), b)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/acquisition/cover/"+acqKidA, nil); res.StatusCode != 404 {
		t.Errorf("missing cover: %d", res.StatusCode)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/acquisition/cover/nope", nil); res.StatusCode != 400 {
		t.Errorf("bad cover id: %d", res.StatusCode)
	}
}

func TestAcquisitionOffline(t *testing.T) {
	srv, _, _, anna := setupAcquisition(t, false)
	for _, p := range []string{"/api/acquisition/search?q=radiohead", "/api/acquisition/artists/" + acqArtist} {
		if code, res := call(t, anna, "GET", srv.URL+p, nil); code != http.StatusServiceUnavailable || res["code"] != "offline" {
			t.Errorf("GET %s: %d %v", p, code, res)
		}
	}
	if code, res := call(t, anna, "POST", srv.URL+"/api/requests", map[string]string{"kind": "album", "mbid": acqKidA}); code != http.StatusServiceUnavailable || res["code"] != "offline" {
		t.Errorf("request offline: %d %v", code, res)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/acquisition/cover/"+acqOKC, nil); res.StatusCode != 404 {
		t.Errorf("cover offline: %d", res.StatusCode)
	}
	if _, in := call(t, anna, "GET", srv.URL+"/api/acquisition/info", nil); in["online"] != false {
		t.Errorf("info: %v", in)
	}
}

func TestRequestsEndToEnd(t *testing.T) {
	srv, pool, admin, anna := setupAcquisition(t, true)
	ctx := context.Background()
	post := func(c *http.Client, kind, mbid string) (int, map[string]any) {
		return call(t, c, "POST", srv.URL+"/api/requests", map[string]string{"kind": kind, "mbid": mbid})
	}

	// A member's request waits.
	code, req := post(anna, "album", acqAmn)
	if code != http.StatusCreated || req["status"] != "pending" || req["title"] != "Amnesiac" || req["artist"] != "Radiohead" {
		t.Fatalf("create: %d %v", code, req)
	}
	id := int64(req["id"].(float64))
	if code, res := post(anna, "album", acqAmn); code != 409 || res["code"] != "already_requested" {
		t.Errorf("duplicate: %d %v", code, res)
	}
	if code, res := post(anna, "song", acqAmn); code != 400 || res["code"] != "bad_request" {
		t.Errorf("kind: %d %v", code, res)
	}
	if code, _ := post(anna, "album", "nope"); code != 400 {
		t.Errorf("id: %d", code)
	}
	if code, _ := call(t, anna, "POST", srv.URL+"/api/requests", "nope"); code != 400 {
		t.Errorf("body: %d", code)
	}

	// Own list; admins see everything with scope=all, a member's own list stays own.
	_, mine := call(t, anna, "GET", srv.URL+"/api/requests", nil)
	if len(items(mine)) != 1 {
		t.Errorf("own: %v", mine)
	}
	if _, adminOwn := call(t, admin, "GET", srv.URL+"/api/requests", nil); len(items(adminOwn)) != 0 {
		t.Errorf("admin own: %v", adminOwn)
	}
	_, all := call(t, admin, "GET", srv.URL+"/api/requests?scope=all&status=pending", nil)
	if len(items(all)) != 1 || items(all)[0].(map[string]any)["user"].(map[string]any)["name"] != "Anna" {
		t.Errorf("all: %v", all)
	}
	if code, _ := call(t, admin, "GET", srv.URL+"/api/requests?status=bogus", nil); code != 400 {
		t.Errorf("status filter: %d", code)
	}
	if _, in := call(t, admin, "GET", srv.URL+"/api/acquisition/info", nil); in["pending"] != float64(1) {
		t.Errorf("admin info: %v", in)
	}

	// Approve: the album is wanted.
	url := fmt.Sprintf("%s/api/requests/%d", srv.URL, id)
	code, dec := call(t, admin, "POST", url+"/approve", map[string]string{"note": "ok"})
	if code != 200 || dec["status"] != "approved" || dec["note"] != "ok" || dec["decidedBy"].(map[string]any)["name"] == nil {
		t.Fatalf("approve: %d %v", code, dec)
	}
	_, wanted := call(t, anna, "GET", srv.URL+"/api/wanted", nil)
	if len(items(wanted)) != 1 || items(wanted)[0].(map[string]any)["mbid"] != acqAmn || items(wanted)[0].(map[string]any)["status"] != "wanted" {
		t.Errorf("wanted: %v", wanted)
	}
	if code, res := call(t, admin, "POST", url+"/reject", nil); code != 409 || res["code"] != "not_pending" {
		t.Errorf("reject decided: %d %v", code, res)
	}
	if code, res := post(admin, "album", acqAmn); code != 409 || res["code"] != "already_wanted" {
		t.Errorf("wanted: %d %v", code, res)
	}
	if code, _ := call(t, admin, "POST", srv.URL+"/api/requests/99999/approve", nil); code != 404 {
		t.Errorf("unknown: %d", code)
	}
	if code, _ := call(t, admin, "POST", srv.URL+"/api/requests/x/approve", nil); code != 400 {
		t.Errorf("bad id: %d", code)
	}
	if code, _ := call(t, admin, "DELETE", srv.URL+"/api/wanted/"+acqAmn, nil); code != 204 {
		t.Errorf("remove wanted: %d", code)
	}
	if code, _ := call(t, admin, "DELETE", srv.URL+"/api/wanted/"+acqAmn, nil); code != 404 {
		t.Errorf("remove wanted twice: %d", code)
	}

	// Removing a decided wish works too, once; it leaves the list.
	if code, _ := call(t, anna, "DELETE", url, nil); code != 204 {
		t.Errorf("remove approved: %d", code)
	}
	if code, _ := call(t, anna, "DELETE", url, nil); code != 404 {
		t.Errorf("remove twice: %d", code)
	}
	if _, l := call(t, anna, "GET", srv.URL+"/api/requests", nil); len(items(l)) != 0 {
		t.Errorf("removed wish listed: %v", l)
	}
	// Admins can remove other people's wishes.
	_, r4 := post(anna, "album", acqKidA)
	if code, _ := call(t, admin, "DELETE", fmt.Sprintf("%s/api/requests/%d", srv.URL, int64(r4["id"].(float64))), nil); code != 204 {
		t.Errorf("admin removes foreign: %d", code)
	}

	// Withdraw your own; reject somebody else's.
	_, r2 := post(anna, "album", acqKidA)
	if code, _ := call(t, anna, "DELETE", fmt.Sprintf("%s/api/requests/%d", srv.URL, int64(r2["id"].(float64))), nil); code != 204 {
		t.Errorf("withdraw: %d", code)
	}
	_, r3 := post(anna, "album", acqKidA)
	if code, rej := call(t, admin, "POST", fmt.Sprintf("%s/api/requests/%d/reject", srv.URL, int64(r3["id"].(float64))), map[string]string{"note": "no"}); code != 200 || rej["status"] != "rejected" {
		t.Errorf("reject: %d %v", code, rej)
	}

	// "Remove finished": rejected wishes go, nothing else is asked for.
	if code, res := call(t, anna, "DELETE", srv.URL+"/api/requests", nil); code != 400 {
		t.Errorf("done without flag: %d %v", code, res)
	}
	if code, res := call(t, anna, "DELETE", srv.URL+"/api/requests?done=1", nil); code != 200 || res["removed"] != float64(1) {
		t.Errorf("remove finished: %d %v", code, res)
	}
	if _, l := call(t, anna, "GET", srv.URL+"/api/requests", nil); len(items(l)) != 0 {
		t.Errorf("after remove finished: %v", l)
	}

	// Artists: an admin's request is approved and monitors the artist.
	code, ar := post(admin, "artist", acqArtist)
	if code != 201 || ar["status"] != "approved" || ar["artist"] != "Radiohead" || ar["releaseGroupMbid"] != nil {
		t.Fatalf("artist request: %d %v", code, ar)
	}
	if code, res := post(anna, "artist", acqArtist); code != 409 || res["code"] != "already_monitored" {
		t.Errorf("monitored: %d %v", code, res)
	}
	_, mon := call(t, anna, "GET", srv.URL+"/api/monitored", nil)
	if len(items(mon)) != 1 || items(mon)[0].(map[string]any)["monitorNew"] != true {
		t.Errorf("monitored: %v", mon)
	}
	if code, _ := call(t, admin, "PATCH", srv.URL+"/api/monitored/"+acqArtist, map[string]any{"monitorNew": false}); code != 204 {
		t.Errorf("patch: %d", code)
	}
	if code, _ := call(t, admin, "PATCH", srv.URL+"/api/monitored/"+acqArtist, map[string]any{}); code != 400 {
		t.Errorf("patch without field: %d", code)
	}
	var on bool
	if err := pool.QueryRow(ctx, `SELECT monitor_new FROM monitored_artists`).Scan(&on); err != nil || on {
		t.Errorf("monitor_new: %v %v", on, err)
	}
	if code, _ := call(t, admin, "DELETE", srv.URL+"/api/monitored/"+acqArtist, nil); code != 204 {
		t.Errorf("remove monitored: %d", code)
	}
	if code, _ := call(t, admin, "DELETE", srv.URL+"/api/monitored/"+acqArtist, nil); code != 404 {
		t.Errorf("remove monitored twice: %d", code)
	}
}

func TestRequestRulesOverHTTP(t *testing.T) {
	srv, _, admin, anna := setupAcquisition(t, true)
	if code, st := call(t, admin, "GET", srv.URL+"/api/settings/requests", nil); code != 200 || st["approval"] != "always" || st["weeklyQuota"] != float64(0) {
		t.Fatalf("defaults: %d %v", code, st)
	}
	if code, st := call(t, admin, "PUT", srv.URL+"/api/settings/requests", map[string]any{"weeklyQuota": 1}); code != 200 || st["weeklyQuota"] != float64(1) || st["approval"] != "always" {
		t.Errorf("quota: %d %v", code, st)
	}
	for _, bad := range []map[string]any{{"approval": "maybe"}, {"weeklyQuota": -1}, {"weeklyQuota": 100000}} {
		if code, _ := call(t, admin, "PUT", srv.URL+"/api/settings/requests", bad); code != 400 {
			t.Errorf("bad settings %v: %d", bad, code)
		}
	}
	if code, _ := call(t, anna, "POST", srv.URL+"/api/requests", map[string]string{"kind": "album", "mbid": acqAmn}); code != 201 {
		t.Fatalf("first: %d", code)
	}
	code, res := call(t, anna, "POST", srv.URL+"/api/requests", map[string]string{"kind": "album", "mbid": acqKidA})
	if code != http.StatusTooManyRequests || res["code"] != "quota_exceeded" || res["limit"] != float64(1) || res["used"] != float64(1) || res["resetsAt"] == nil {
		t.Errorf("quota: %d %v", code, res)
	}
	_, in := call(t, anna, "GET", srv.URL+"/api/acquisition/info", nil)
	if in["used"] != float64(1) || in["remaining"] != float64(0) || in["weeklyQuota"] != float64(1) || in["approval"] != "always" {
		t.Errorf("info: %v", in)
	}
	// Admins have no quota; approval off approves members right away.
	if code, _ := call(t, admin, "POST", srv.URL+"/api/requests", map[string]string{"kind": "album", "mbid": acqKidA}); code != 201 {
		t.Errorf("admin: %d", code)
	}
	call(t, admin, "PUT", srv.URL+"/api/settings/requests", map[string]any{"approval": "never", "weeklyQuota": 0})
	if code, r := call(t, anna, "POST", srv.URL+"/api/requests", map[string]string{"kind": "artist", "mbid": acqArtist}); code != 201 || r["status"] != "approved" {
		t.Errorf("auto-approve: %d %v", code, r)
	}
}

func TestRequestUserOverridesOverHTTP(t *testing.T) {
	srv, _, admin, anna := setupAcquisition(t, true)
	_, me := call(t, anna, "GET", srv.URL+"/api/me", nil)
	annaID := int64(me["id"].(float64))
	url := fmt.Sprintf("%s/api/settings/requests/users/%d", srv.URL, annaID)

	// Admin only.
	if code, _ := call(t, anna, "GET", srv.URL+"/api/settings/requests/users", nil); code != 403 {
		t.Errorf("member list: %d", code)
	}
	if code, _ := call(t, anna, "PUT", url, map[string]any{"weeklyQuota": 100}); code != 403 {
		t.Errorf("member put: %d", code)
	}
	if code, _ := call(t, admin, "PUT", url, map[string]any{"weeklyQuota": -1}); code != 400 {
		t.Errorf("bad quota: %d", code)
	}
	if code, _ := call(t, admin, "PUT", url, map[string]any{"approval": "x"}); code != 400 {
		t.Errorf("bad approval: %d", code)
	}
	if code, _ := call(t, admin, "PUT", srv.URL+"/api/settings/requests/users/99999", map[string]any{}); code != 404 {
		t.Errorf("unknown: %d", code)
	}

	if code, res := call(t, admin, "PUT", url, map[string]any{"approval": "never", "weeklyQuota": 1}); code != 200 || res["approval"] != "never" || res["weeklyQuota"] != float64(1) {
		t.Fatalf("put: %d %v", code, res)
	}
	_, l := call(t, admin, "GET", srv.URL+"/api/settings/requests/users", nil)
	if len(items(l)) != 1 || items(l)[0].(map[string]any)["id"] != float64(annaID) {
		t.Errorf("list: %v", l)
	}
	_, in := call(t, anna, "GET", srv.URL+"/api/acquisition/info", nil)
	if in["approval"] != "never" || in["weeklyQuota"] != float64(1) || in["remaining"] != float64(1) {
		t.Errorf("info: %v", in)
	}
	if code, r := call(t, anna, "POST", srv.URL+"/api/requests", map[string]string{"kind": "album", "mbid": acqAmn}); code != 201 || r["status"] != "approved" {
		t.Errorf("auto-approved: %d %v", code, r)
	}
	code, res := call(t, anna, "POST", srv.URL+"/api/requests", map[string]string{"kind": "album", "mbid": acqKidA})
	if code != http.StatusTooManyRequests || res["limit"] != float64(1) || res["used"] != float64(1) || res["resetsAt"] == nil {
		t.Errorf("quota: %d %v", code, res)
	}
	// Back to the defaults.
	call(t, admin, "PUT", url, map[string]any{"approval": nil, "weeklyQuota": nil})
	_, in = call(t, anna, "GET", srv.URL+"/api/acquisition/info", nil)
	if in["approval"] != "always" || in["weeklyQuota"] != float64(0) {
		t.Errorf("reset info: %v", in)
	}
}

func TestMonitorPastOverHTTP(t *testing.T) {
	srv, _, admin, anna := setupAcquisition(t, true)
	code, req := call(t, admin, "POST", srv.URL+"/api/requests", map[string]any{"kind": "artist", "mbid": acqArtist, "past": true})
	if code != 201 || req["status"] != "approved" || req["past"] != true {
		t.Fatalf("request: %d %v", code, req)
	}
	state := func(past, pending, monitorNew bool) {
		t.Helper()
		_, l := call(t, anna, "GET", srv.URL+"/api/monitored", nil)
		if len(items(l)) != 1 {
			t.Fatalf("monitored: %v", l)
		}
		m := items(l)[0].(map[string]any)
		if m["monitorPast"] != past || m["pastPending"] != pending || m["monitorNew"] != monitorNew {
			t.Errorf("monitored: %v", m)
		}
	}
	state(true, true, true)
	if _, d := call(t, anna, "GET", srv.URL+"/api/acquisition/artists/"+acqArtist, nil); d["artist"].(map[string]any)["monitorPast"] != true {
		t.Errorf("artist: %v", d["artist"])
	}

	url := srv.URL + "/api/monitored/" + acqArtist
	if code, _ := call(t, anna, "PATCH", url, map[string]any{"monitorPast": false}); code != 403 {
		t.Errorf("member: %d", code)
	}
	for _, c := range []struct {
		body                      map[string]any
		past, pending, monitorNew bool
	}{
		{map[string]any{"monitorPast": false}, false, false, true},
		{map[string]any{"monitorNew": false}, false, false, false},
		{map[string]any{"monitorNew": true, "monitorPast": true}, true, true, true},
	} {
		if code, res := call(t, admin, "PATCH", url, c.body); code != 204 {
			t.Errorf("patch %v: %d %v", c.body, code, res)
		}
		state(c.past, c.pending, c.monitorNew)
	}
	for _, bad := range []map[string]any{{}, {"monitorPast": nil}, {"monitorPast": "yes"}} {
		if code, _ := call(t, admin, "PATCH", url, bad); code != 400 {
			t.Errorf("patch %v: %d", bad, code)
		}
	}
	if code, _ := call(t, admin, "PATCH", srv.URL+"/api/monitored/11111111-1111-4111-8111-111111111111", map[string]any{"monitorPast": true}); code != 404 {
		t.Errorf("unknown: %d", code)
	}
}

// The groups of the wishes page over HTTP: who is admin comes from the session.
func TestWantedGroupsOverHTTP(t *testing.T) {
	srv, pool, admin, anna := setupAcquisition(t, true)
	for _, sql := range []string{
		`INSERT INTO wanted_albums (release_group_mbid, title, status) VALUES
			('` + acqOKC + `', 'OK Computer', 'downloading'), ('` + acqKidA + `', 'Kid A', 'downloading'), ('` + acqAmn + `', 'Amnesiac', 'failed')`,
		`INSERT INTO downloads (release_group_mbid, title, guid, indexer, client_name, protocol, size, status, error) VALUES
			('` + acqOKC + `', 'Secret.Release', 'a', 'SecretIndexer', 'SecretClient', 'torrent', 1234, 'downloading', ''),
			('` + acqKidA + `', 'Secret.Blocked', 'b', 'SecretIndexer', 'SecretClient', 'torrent', 1234, 'import_blocked', 'missing_tracks')`,
	} {
		if _, err := pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		who                        string
		client                     *http.Client
		loading, searching, failed float64
	}{{"admin", admin, 1, 0, 1}, {"member", anna, 2, 0, 0}} {
		for filter, want := range map[string]float64{"loading": c.loading, "searching": c.searching} {
			code, m := call(t, c.client, "GET", srv.URL+"/api/wanted?limit=1&filter="+filter, nil)
			if code != 200 || m["total"] != want {
				t.Errorf("%s %s: %d %v", c.who, filter, code, m)
			}
		}
		_, m := call(t, c.client, "GET", srv.URL+"/api/wanted?filter=loading", nil)
		for _, it := range items(m) {
			d := it.(map[string]any)["download"].(map[string]any)
			for _, k := range []string{"title", "indexer", "client", "size", "error"} {
				v, ok := d[k]
				if c.who == "member" && ok {
					t.Errorf("member sees %s: %v", k, v)
				}
				if c.who == "admin" && k != "error" && !ok {
					t.Errorf("admin misses %s: %v", k, d)
				}
			}
		}
		if _, m := call(t, c.client, "GET", srv.URL+"/api/acquisition/counts", nil); m["failed"] != c.failed {
			t.Errorf("%s counts: %v", c.who, m)
		}
		if code, m := call(t, c.client, "GET", srv.URL+"/api/downloads?filter=past", nil); code != 200 {
			t.Errorf("%s past: %d %v", c.who, code, m)
		}
	}
}
