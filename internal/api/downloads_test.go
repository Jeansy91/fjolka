package api

import (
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
	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/settings"
)

const (
	dlProwlarrKey = "prowlarr-secret-key-123" // gitleaks:allow (fake test credential)
	dlClientPass  = "qbit-secret-password-456"
)

// dlStubs are a Prowlarr and a qBittorrent that answer just enough.
type dlStubs struct {
	prowlarr, qbit *httptest.Server
	torrents       map[string]bool
}

func newDLStubs(t *testing.T) *dlStubs {
	s := &dlStubs{torrents: map[string]bool{}}
	var self string
	s.prowlarr = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			_, _ = w.Write([]byte("d8:announce3:foo4:infod6:lengthi1e4:name1:x12:piece lengthi16384e6:pieces20:01234567890123456789ee"))
			return
		}
		if r.Header.Get("X-Api-Key") != dlProwlarrKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/indexer":
			_, _ = w.Write([]byte(`[{"id":1,"name":"A","enable":true,"protocol":"torrent"}]`))
		case "/api/v1/search":
			_, _ = fmt.Fprintf(w, `[
				{"guid":"g1","title":"Radiohead - OK Computer (1997) [FLAC]","size":335544320,"indexerId":1,"indexer":"Fictional Tracker","protocol":"torrent","seeders":30,"leechers":2,
				 "publishDate":"2026-12-01T10:00:00Z","downloadUrl":"%s/dl/g1?apikey=%s","categories":[{"id":3040,"name":"Audio/Lossless"}]},
				{"guid":"g2","title":"Radiohead - Kid A (2000) [FLAC]","size":335544320,"indexerId":1,"indexer":"Fictional Tracker","protocol":"torrent","seeders":50,"downloadUrl":"%s/dl/g2?apikey=%s"}
			]`, self, dlProwlarrKey, self, dlProwlarrKey)
		default:
			http.NotFound(w, r)
		}
	}))
	self = s.prowlarr.URL
	s.qbit = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("SID"); err != nil && r.URL.Path != "/api/v2/auth/login" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/v2/auth/login":
			_ = r.ParseForm()
			if r.Form.Get("password") != dlClientPass {
				_, _ = w.Write([]byte("Fails."))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v4.6.5"))
		case "/api/v2/torrents/add":
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			_, _ = w.Write([]byte("[]"))
		case "/api/v2/torrents/delete":
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.prowlarr.Close)
	t.Cleanup(s.qbit.Close)
	return s
}

// setupDownloads starts a server with the acquisition service including a secret key.
func setupDownloads(t *testing.T) (*httptest.Server, *pgxpool.Pool, *http.Client, *http.Client, *dlStubs) {
	t.Helper()
	stubs := newDLStubs(t)
	mb := stubMusicBrainz(t)
	keys, err := auth.NewKeys("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	dd := t.TempDir()
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, _ *slog.Logger) {
		d.Acquisition = acquisition.New(acquisition.Options{
			Pool: pool, Settings: settings.New(pool), MB: musicbrainz.New(musicbrainz.Options{BaseURL: mb.URL, Retries: 1}),
			Online: true, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Keys: keys, SearchInterval: -1, MusicDir: t.TempDir(), DownloadsDirs: []string{dd},
		})
	})
	loginAdmin(t, srv)
	admin := client
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode != 201 && res.StatusCode != 200 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	return srv, pool, admin, anna, stubs
}

func TestDownloadsAccess(t *testing.T) {
	srv, _, _, anna, _ := setupDownloads(t)
	anon := newClient(t)
	mbid := acqOKC
	admin := []struct{ method, path string }{
		{"GET", "/api/settings/prowlarr"}, {"PUT", "/api/settings/prowlarr"}, {"POST", "/api/settings/prowlarr/test"},
		{"GET", "/api/download-clients"}, {"POST", "/api/download-clients"}, {"POST", "/api/download-clients/test"},
		{"PATCH", "/api/download-clients/1"}, {"DELETE", "/api/download-clients/1"},
		{"GET", "/api/quality-profiles"}, {"POST", "/api/quality-profiles"}, {"PATCH", "/api/quality-profiles/1"},
		{"DELETE", "/api/quality-profiles/1"}, {"POST", "/api/quality-profiles/1/default"},
		{"DELETE", "/api/downloads/1"}, {"POST", "/api/wanted/" + mbid + "/search"}, {"POST", "/api/wanted/" + mbid + "/grab"},
		{"POST", "/api/wanted/" + mbid + "/retry"}, {"PUT", "/api/wanted/" + mbid + "/profile"},
		{"GET", "/api/settings/import"}, {"PUT", "/api/settings/import"}, {"POST", "/api/settings/import/preview"}, {"GET", "/api/imports"},
		{"POST", "/api/downloads/1/import"}, {"POST", "/api/downloads/1/recheck"}, {"POST", "/api/downloads/1/discard"},
	}
	for _, c := range admin {
		if res := send(t, anon, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c.method, c.path, res.StatusCode)
		}
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as member: %d", c.method, c.path, res.StatusCode)
		}
	}
	if res := send(t, anon, "GET", srv.URL+"/api/downloads", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("downloads anonymous: %d", res.StatusCode)
	}
	if res := send(t, anna, "GET", srv.URL+"/api/downloads", nil); res.StatusCode != 200 {
		t.Errorf("downloads as member: %d", res.StatusCode)
	}
}

func TestDownloadSettingsNeverLeakSecrets(t *testing.T) {
	srv, _, admin, _, stubs := setupDownloads(t)

	status, cfg := call(t, admin, "PUT", srv.URL+"/api/settings/prowlarr", map[string]any{"url": stubs.prowlarr.URL, "apiKey": dlProwlarrKey})
	if status != 200 || cfg["apiKeySet"] != true || cfg["url"] != stubs.prowlarr.URL || cfg["enabled"] != true {
		t.Fatalf("put prowlarr: %d %v", status, cfg)
	}
	status, cfg = call(t, admin, "GET", srv.URL+"/api/settings/prowlarr", nil)
	if status != 200 || cfg["apiKeySet"] != true {
		t.Fatalf("get prowlarr: %d %v", status, cfg)
	}
	if _, has := cfg["apiKey"]; has {
		t.Errorf("config has an apiKey field: %v", cfg)
	}
	// Test with the saved key, with a wrong key.
	if status, res := call(t, admin, "POST", srv.URL+"/api/settings/prowlarr/test", map[string]any{}); status != 200 || res["ok"] != true || res["indexers"] != float64(1) {
		t.Errorf("test saved: %d %v", status, res)
	}
	if status, res := call(t, admin, "POST", srv.URL+"/api/settings/prowlarr/test", map[string]any{"apiKey": "wrong"}); status != 200 || res["ok"] != false || res["code"] != "unauthorized" {
		t.Errorf("test wrong key: %d %v", status, res)
	}
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/settings/prowlarr", map[string]any{"url": "ftp://x"}); status != 400 {
		t.Errorf("bad url: %d", status)
	}

	// Clients.
	status, c := call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{
		"kind": "qbittorrent", "name": "qBittorrent", "url": stubs.qbit.URL, "username": "admin", "secret": dlClientPass, "category": "fjolka"})
	if status != 201 || c["secretSet"] != true || c["id"] == nil {
		t.Fatalf("create client: %d %v", status, c)
	}
	id := int(c["id"].(float64))
	if _, has := c["secret"]; has {
		t.Errorf("client has a secret field: %v", c)
	}
	status, list := call(t, admin, "GET", srv.URL+"/api/download-clients", nil)
	if status != 200 || len(items(list)) != 1 {
		t.Fatalf("list clients: %d %v", status, list)
	}
	if status, upd := call(t, admin, "PATCH", fmt.Sprintf("%s/api/download-clients/%d", srv.URL, id), map[string]any{"name": "qb", "priority": 2}); status != 200 || upd["name"] != "qb" || upd["secretSet"] != true {
		t.Errorf("patch client: %d %v", status, upd)
	}
	// Test: with the saved secret (id only) and with a wrong one.
	if status, res := call(t, admin, "POST", srv.URL+"/api/download-clients/test", map[string]any{"id": id}); status != 200 || res["ok"] != true || res["version"] != "4.6.5" {
		t.Errorf("test saved client: %d %v", status, res)
	}
	if status, res := call(t, admin, "POST", srv.URL+"/api/download-clients/test", map[string]any{"id": id, "secret": "nope"}); status != 200 || res["ok"] != false || res["code"] != "unauthorized" {
		t.Errorf("test wrong secret: %d %v", status, res)
	}
	if status, _ := call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{"kind": "qbittorrent", "name": "QB", "url": stubs.qbit.URL}); status != 409 {
		t.Errorf("duplicate name: %d", status)
	}
	if status, _ := call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{"kind": "deluge", "name": "d", "url": stubs.qbit.URL}); status != 400 {
		t.Errorf("bad kind: %d", status)
	}

	// No response may contain a secret, whatever the endpoint.
	for _, p := range []string{"/api/settings/prowlarr", "/api/download-clients", "/api/quality-profiles", "/api/downloads", "/api/wanted", "/api/acquisition/info"} {
		res := send(t, admin, "GET", srv.URL+p, nil)
		b, _ := io.ReadAll(res.Body)
		if strings.Contains(string(b), dlProwlarrKey) || strings.Contains(string(b), dlClientPass) {
			t.Errorf("GET %s leaks a secret: %s", p, b)
		}
	}
	if status, _ := call(t, admin, "DELETE", fmt.Sprintf("%s/api/download-clients/%d", srv.URL, id), nil); status != 204 {
		t.Errorf("delete: %d", status)
	}
	if status, _ := call(t, admin, "DELETE", fmt.Sprintf("%s/api/download-clients/%d", srv.URL, id), nil); status != 404 {
		t.Errorf("delete again: %d", status)
	}
}

func TestQualityProfileAPI(t *testing.T) {
	srv, _, admin, _, _ := setupDownloads(t)
	status, list := call(t, admin, "GET", srv.URL+"/api/quality-profiles", nil)
	if status != 200 || len(items(list)) != 2 {
		t.Fatalf("list: %d %v", status, list)
	}
	formats, _ := list["formats"].([]any)
	if len(formats) < 8 || formats[0].(map[string]any)["code"] != "flac24" {
		t.Errorf("formats: %v", formats)
	}
	if got := formats[1].(map[string]any)["maxAlbumBytes"]; got != float64(release.MaxAlbumBytes(release.FLAC)) || got == float64(0) {
		t.Errorf("max album bytes: %v", got)
	}
	first := items(list)[0].(map[string]any)
	if first["maxSizePercent"] != float64(100) {
		t.Errorf("default size limit: %v", first["maxSizePercent"])
	}
	if first["default"] != true || first["name"] != "Verlustfrei bevorzugt" {
		t.Errorf("default profile: %v", first)
	}
	status, p := call(t, admin, "POST", srv.URL+"/api/quality-profiles", map[string]any{"name": "Unterwegs", "formats": []string{"mp3_v0", "mp3_320"}, "cutoff": "mp3_v0", "minSeeders": 2, "ignoredWords": []string{"MQA"}})
	if status != 201 || p["name"] != "Unterwegs" || p["default"] != false {
		t.Fatalf("create: %d %v", status, p)
	}
	id := int(p["id"].(float64))
	url := fmt.Sprintf("%s/api/quality-profiles/%d", srv.URL, id)
	if status, _ := call(t, admin, "POST", srv.URL+"/api/quality-profiles", map[string]any{"name": "Unterwegs", "formats": []string{"flac"}}); status != 409 {
		t.Errorf("duplicate: %d", status)
	}
	if status, e := call(t, admin, "POST", srv.URL+"/api/quality-profiles", map[string]any{"name": "x", "formats": []string{"wav"}}); status != 400 || e["error"] == nil {
		t.Errorf("unknown format: %d %v", status, e)
	}
	if status, u := call(t, admin, "PATCH", url, map[string]any{"formats": []string{"mp3_320", "aac_256"}, "cutoff": ""}); status != 200 || len(u["formats"].([]any)) != 2 {
		t.Errorf("patch: %d %v", status, u)
	}
	if status, u := call(t, admin, "PATCH", url, map[string]any{"maxSizePercent": 300}); status != 200 || u["maxSizePercent"] != float64(300) {
		t.Errorf("patch size limit: %d %v", status, u)
	}
	if status, u := call(t, admin, "PATCH", url, map[string]any{"minSeeders": 1}); status != 200 || u["maxSizePercent"] != float64(300) {
		t.Errorf("size limit after another patch: %d %v", status, u)
	}
	for _, n := range []int{-1, 49, 1001} {
		if status, e := call(t, admin, "PATCH", url, map[string]any{"maxSizePercent": n}); status != 400 || e["error"] == nil {
			t.Errorf("size limit %d: %d %v", n, status, e)
		}
	}
	if status, _ := call(t, admin, "PATCH", srv.URL+"/api/quality-profiles/999", map[string]any{"name": "x"}); status != 404 {
		t.Errorf("patch unknown: %d", status)
	}
	if status, _ := call(t, admin, "POST", url+"/default", nil); status != 204 {
		t.Errorf("make default: %d", status)
	}
	oldDefault := int(first["id"].(float64))
	if status, e := call(t, admin, "DELETE", url, nil); status != 409 || e["code"] != "default_profile" {
		t.Errorf("delete default: %d %v", status, e)
	}
	if status, _ := call(t, admin, "DELETE", fmt.Sprintf("%s/api/quality-profiles/%d", srv.URL, oldDefault), nil); status != 204 {
		t.Errorf("delete old default: %d", status)
	}
}

func TestSearchGrabAndStatusFlow(t *testing.T) {
	srv, pool, admin, anna, stubs := setupDownloads(t)
	// Anna wishes for OK Computer; as a member that waits for approval, so the admin approves.
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/settings/requests", map[string]any{"approval": "never"}); status != 200 {
		t.Fatalf("settings: %d", status)
	}
	if status, r := call(t, anna, "POST", srv.URL+"/api/requests", map[string]any{"kind": "album", "mbid": acqOKC}); status != 201 || r["status"] != "approved" {
		t.Fatalf("request: %d %v", status, r)
	}

	// Without setup, searching says so.
	if status, e := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/search", nil); status != 409 || e["code"] != "not_configured" {
		t.Errorf("search without setup: %d %v", status, e)
	}
	call(t, admin, "PUT", srv.URL+"/api/settings/prowlarr", map[string]any{"url": stubs.prowlarr.URL, "apiKey": dlProwlarrKey})
	if status, e := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/search", nil); status != 200 {
		t.Fatalf("search: %d %v", status, e)
	}
	call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{"kind": "qbittorrent", "name": "qb", "url": stubs.qbit.URL, "username": "admin", "secret": dlClientPass})

	status, res := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/search", nil)
	if status != 200 || len(items2(res, "results")) != 2 {
		t.Fatalf("search: %d %v", status, res)
	}
	top := items2(res, "results")[0].(map[string]any)
	if top["title"] != "Radiohead - OK Computer (1997) [FLAC]" || top["accepted"] != true || top["format"] != "flac" || top["score"] == nil || top["downloadUrl"] != nil {
		t.Errorf("top result: %v", top)
	}
	rejected := items2(res, "results")[1].(map[string]any)
	if rejected["accepted"] != false || len(rejected["rejections"].([]any)) == 0 || rejected["rejections"].([]any)[0].(map[string]any)["code"] != "wrong_album" {
		t.Errorf("rejected result: %v", rejected)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), dlProwlarrKey) || strings.Contains(string(b), "apikey") {
		t.Errorf("search response leaks the key: %s", b)
	}

	// Grab.
	status, d := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/grab", map[string]any{"indexerId": 1, "guid": "g1"})
	if status != 201 || d["status"] != "queued" || d["client"] != "qb" || d["title"] == nil {
		t.Fatalf("grab: %d %v", status, d)
	}
	if status, e := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/grab", map[string]any{"indexerId": 1, "guid": "g1"}); status != 409 || e["code"] != "download_active" {
		t.Errorf("grab twice: %d %v", status, e)
	}
	if status, e := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/grab", map[string]any{"indexerId": 1, "guid": "nope"}); status != 409 || e["code"] != "expired" {
		t.Errorf("grab unknown: %d %v", status, e)
	}

	// Members see the status of their wish, but no release, indexer or client.
	_, wanted := call(t, anna, "GET", srv.URL+"/api/wanted", nil)
	w := items(wanted)[0].(map[string]any)
	dl, _ := w["download"].(map[string]any)
	if w["status"] != "downloading" || dl == nil || dl["status"] != "queued" || dl["formatLabel"] != "FLAC" {
		t.Errorf("wanted as member: %v", w)
	}
	_, mine := call(t, anna, "GET", srv.URL+"/api/downloads", nil)
	md := items(mine)[0].(map[string]any)
	if md["album"] != "OK Computer" || md["status"] != "queued" || md["title"] != nil || md["client"] != nil || md["indexer"] != nil || md["error"] != nil {
		t.Errorf("download as member: %v", md)
	}
	_, all := call(t, admin, "GET", srv.URL+"/api/downloads", nil)
	ad := items(all)[0].(map[string]any)
	if ad["title"] != "Radiohead - OK Computer (1997) [FLAC]" || ad["client"] != "qb" || ad["indexer"] != "Fictional Tracker" {
		t.Errorf("download as admin: %v", ad)
	}
	// Somebody else's download isn't in a member's list.
	var other int64
	if err := pool.QueryRow(t.Context(), `SELECT id FROM users WHERE username = 'anna'`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wanted_albums SET requested_by = NULL`); err != nil {
		t.Fatal(err)
	}
	if _, mine := call(t, anna, "GET", srv.URL+"/api/downloads", nil); len(items(mine)) != 0 {
		t.Errorf("a member sees downloads of wishes of others: %v", mine)
	}

	// Cancel and retry.
	did := int(ad["id"].(float64))
	if status, _ := call(t, admin, "DELETE", fmt.Sprintf("%s/api/downloads/%d?files=1", srv.URL, did), nil); status != 204 {
		t.Errorf("cancel: %d", status)
	}
	if status, _ := call(t, admin, "DELETE", fmt.Sprintf("%s/api/downloads/%d", srv.URL, 9999), nil); status != 404 {
		t.Errorf("cancel unknown: %d", status)
	}
	_, wanted = call(t, admin, "GET", srv.URL+"/api/wanted", nil)
	w = items(wanted)[0].(map[string]any)
	if w["status"] != "failed" || w["detail"] != "cancelled" {
		t.Errorf("after cancel: %v", w)
	}
	if status, _ := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqOKC+"/retry", map[string]any{"clearBlocklist": true}); status != 204 {
		t.Errorf("retry: %d", status)
	}
	if status, _ := call(t, admin, "POST", srv.URL+"/api/wanted/"+acqKidA+"/retry", nil); status != 404 {
		t.Errorf("retry unknown: %d", status)
	}
	// An album's profile.
	_, profiles := call(t, admin, "GET", srv.URL+"/api/quality-profiles", nil)
	second := items(profiles)[1].(map[string]any)["id"]
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/wanted/"+acqOKC+"/profile", map[string]any{"profileId": second}); status != 204 {
		t.Errorf("set profile: %d", status)
	}
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/wanted/"+acqOKC+"/profile", map[string]any{"profileId": 999}); status != 404 {
		t.Errorf("unknown profile: %d", status)
	}
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/wanted/"+acqOKC+"/profile", map[string]any{"profileId": nil}); status != 204 {
		t.Errorf("default profile: %d", status)
	}
	_, info := call(t, anna, "GET", srv.URL+"/api/acquisition/info", nil)
	if info["downloadsConfigured"] != true {
		t.Errorf("info: %v", info)
	}
}

func items2(m map[string]any, key string) []any { v, _ := m[key].([]any); return v }

func TestImportAPI(t *testing.T) {
	srv, pool, admin, anna, _ := setupDownloads(t)

	status, cfg := call(t, admin, "GET", srv.URL+"/api/settings/import", nil)
	lib, _ := cfg["library"].(map[string]any)
	if status != 200 || cfg["modeTorrent"] != "copy" || cfg["modeUsenet"] != "move" || cfg["removeFromClient"] != false || cfg["clearHistory"] != false || cfg["deleteIncomplete"] != true || cfg["cover"] != "embedded" ||
		cfg["template"] != cfg["defaultTemplate"] || lib["status"] != "ok" || lib["path"] == "" {
		t.Fatalf("defaults: %d %v", status, cfg)
	}
	if dl, _ := cfg["downloads"].(map[string]any); dl["status"] != "ok" || len(dl["paths"].([]any)) != 1 {
		t.Errorf("downloads folders: %v", cfg["downloads"])
	}
	status, cfg = call(t, admin, "PUT", srv.URL+"/api/settings/import", map[string]any{"modeTorrent": "hardlink", "template": "{albumartist}/{album}/{track:02} {title}", "removeFromClient": true, "clearHistory": true, "deleteIncomplete": false, "cover": "both"})
	if status != 200 || cfg["cover"] != "both" || cfg["modeTorrent"] != "hardlink" || cfg["removeFromClient"] != true || cfg["clearHistory"] != true || cfg["deleteIncomplete"] != false || cfg["template"] != "{albumartist}/{album}/{track:02} {title}" {
		t.Fatalf("saved: %d %v", status, cfg)
	}
	for _, body := range []map[string]any{{"modeTorrent": "rm"}, {"template": "{bogus}/{title}"}, {"template": "/etc/{title}"}, {"cover": "sideways"}} {
		if status, e := call(t, admin, "PUT", srv.URL+"/api/settings/import", body); status != 400 || e["error"] == nil {
			t.Errorf("%v: %d %v", body, status, e)
		}
	}
	status, pv := call(t, admin, "POST", srv.URL+"/api/settings/import/preview", map[string]any{"template": "{albumartist}/{album} ({year})/{disc:?}{track:02} - {title}.{ext}"})
	if status != 200 || pv["ok"] != true || pv["single"] != "Radiohead/OK Computer (1997)/02 - Paranoid Android.flac" || !strings.HasPrefix(pv["multi"].(string), "Radiohead/OK Computer OKNOTOK (2017)/2-03") {
		t.Errorf("preview: %d %v", status, pv)
	}
	if status, pv := call(t, admin, "POST", srv.URL+"/api/settings/import/preview", map[string]any{"template": "{x}"}); status != 200 || pv["ok"] != false || pv["error"] == nil {
		t.Errorf("bad preview: %d %v", status, pv)
	}

	// A blocked import, as the importer leaves it.
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/settings/requests", map[string]any{"approval": "never"}); status != 200 {
		t.Fatal(status)
	}
	if status, r := call(t, anna, "POST", srv.URL+"/api/requests", map[string]any{"kind": "album", "mbid": acqOKC}); status != 201 {
		t.Fatalf("request: %d %v", status, r)
	}
	var id int64
	err := pool.QueryRow(t.Context(), `
		INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, progress, client_path, import_report)
		VALUES ($1, 'Radiohead - OK Computer [FLAC]', 'g', 'torrent', 'import_blocked', 1, '/secret/path',
		        '{"reasons":[{"code":"missing_tracks","n":1}],"files":11,"candidates":[{"mbid":"11111111-1111-4111-8111-111111111111","title":"OK Computer","artist":"Radiohead","tracks":12,"discs":1,"confidence":0.7,"missing":1,"extra":0,"best":true,"rows":[]}]}') RETURNING id`, acqOKC).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	status, list := call(t, admin, "GET", srv.URL+"/api/imports", nil)
	if status != 200 || len(items(list)) != 1 {
		t.Fatalf("imports: %d %v", status, list)
	}
	it := items(list)[0].(map[string]any)
	rep, _ := it["report"].(map[string]any)
	if it["album"] != "OK Computer" || it["status"] != "import_blocked" || rep["files"] != float64(11) || len(rep["candidates"].([]any)) != 1 {
		t.Errorf("import item: %v", it)
	}
	// Members see that the album is being imported; the details stay with the admin.
	_, mine := call(t, anna, "GET", srv.URL+"/api/downloads", nil)
	md := items(mine)[0].(map[string]any)
	if md["status"] != "import_blocked" || md["path"] != nil || md["report"] != nil || md["error"] != nil {
		t.Errorf("member view: %v", md)
	}
	_, wanted := call(t, anna, "GET", srv.URL+"/api/wanted", nil)
	if w := items(wanted)[0].(map[string]any); w["download"].(map[string]any)["status"] != "import_blocked" {
		t.Errorf("wanted: %v", w)
	}
	url := fmt.Sprintf("%s/api/downloads/%d", srv.URL, id)
	if status, e := call(t, admin, "POST", url+"/import", map[string]any{"releaseMbid": "nonsense"}); status != 400 {
		t.Errorf("bad release: %d %v", status, e)
	}
	if status, _ := call(t, admin, "POST", srv.URL+"/api/downloads/99999/recheck", nil); status != 404 {
		t.Errorf("unknown: %d", status)
	}
	if status, _ := call(t, admin, "POST", url+"/import", map[string]any{"releaseMbid": "11111111-1111-4111-8111-111111111111"}); status != 204 {
		t.Errorf("import with release: %d", status)
	}
	if status, e := call(t, admin, "POST", url+"/recheck", nil); status != 409 || e["code"] != "not_blocked" {
		t.Errorf("recheck of a queued import: %d %v", status, e)
	}
	if status, e := call(t, admin, "POST", url+"/discard", nil); status != 409 || e["code"] != "not_blocked" {
		t.Errorf("discard of a queued import: %d %v", status, e)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE downloads SET status = 'import_blocked' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if status, _ := call(t, admin, "POST", url+"/recheck", nil); status != 204 {
		t.Errorf("recheck: %d", status)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE downloads SET status = 'import_blocked' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if status, _ := call(t, admin, "POST", url+"/discard", nil); status != 204 {
		t.Errorf("discard: %d", status)
	}
	_, wanted = call(t, admin, "GET", srv.URL+"/api/wanted", nil)
	if w := items(wanted)[0].(map[string]any); w["status"] != "wanted" {
		t.Errorf("album after discard: %v", w)
	}
	// A client can have a path mapping; both halves are needed.
	_, info := call(t, admin, "GET", srv.URL+"/api/settings/import", nil)
	dd := info["downloads"].(map[string]any)["paths"].([]any)[0].(string)
	if status, e := call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{"kind": "qbittorrent", "name": "qb", "url": "http://qb:8080", "remotePath": "/downloads"}); status != 400 {
		t.Errorf("half a mapping: %d %v", status, e)
	}
	if status, e := call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{"kind": "qbittorrent", "name": "qb", "url": "http://qb:8080", "remotePath": "/downloads", "localPath": "/data/downloads"}); status != 400 || e["code"] != "outside_downloads" {
		t.Errorf("outside the downloads folder: %d %v", status, e)
	}
	status, c := call(t, admin, "POST", srv.URL+"/api/download-clients", map[string]any{"kind": "qbittorrent", "name": "qb", "url": "http://qb:8080", "remotePath": "/downloads", "localPath": dd + "/torrents"})
	if status != 201 || c["remotePath"] != "/downloads" || c["localPath"] != dd+"/torrents" {
		t.Errorf("mapping: %d %v", status, c)
	}
}
