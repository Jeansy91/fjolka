package api

import (
	"net/http"
	"testing"
)

func TestRadarAndUpgradeAccess(t *testing.T) {
	srv, pool, admin, anna := setupAcquisition(t, true)
	anon := newClient(t)
	paths := []struct{ method, path string }{
		{"GET", "/api/releases"}, {"GET", "/api/discover/radar"}, {"GET", "/api/discover/weekly"}, {"GET", "/api/arrivals"},
		{"GET", "/api/settings/releases"}, {"PUT", "/api/settings/releases"}, {"GET", "/api/albums/1/upgrade"}, {"POST", "/api/albums/1/upgrade"},
		{"GET", "/api/acquisition/skipped-eps"}, {"POST", "/api/acquisition/skipped-eps/" + acqOKC + "/load"},
	}
	for _, c := range paths {
		if res := send(t, anon, c.method, srv.URL+c.path, nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c.method, c.path, res.StatusCode)
		}
	}
	for _, c := range paths[4:] {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as member: %d", c.method, c.path, res.StatusCode)
		}
	}
	// Members read their own radar, weekly list and arrivals, and what monitored artists release.
	for _, p := range []string{"/api/releases", "/api/discover/radar", "/api/discover/weekly", "/api/arrivals"} {
		status, body := call(t, anna, "GET", srv.URL+p, nil)
		if status != 200 {
			t.Errorf("GET %s as member: %d", p, status)
		}
		if p != "/api/releases" && body["items"] == nil {
			t.Errorf("GET %s: no items: %v", p, body)
		}
	}
	if _, body := call(t, anna, "GET", srv.URL+"/api/discover/weekly", nil); body["pending"] != true {
		t.Errorf("weekly before the job ran: %v", body)
	}

	// Settings round trip and validation.
	if status, body := call(t, admin, "GET", srv.URL+"/api/settings/releases", nil); status != 200 || body["checkHours"] != float64(24) || body["autoEps"] != false || body["skipCoveredEps"] != true {
		t.Errorf("defaults: %d %v", status, body)
	}
	if status, body := call(t, admin, "PUT", srv.URL+"/api/settings/releases", map[string]any{"checkHours": 12, "autoEps": true, "skipCoveredEps": false}); status != 200 || body["checkHours"] != float64(12) || body["autoEps"] != true || body["skipCoveredEps"] != false {
		t.Errorf("update: %d %v", status, body)
	}
	if status, _ := call(t, admin, "PUT", srv.URL+"/api/settings/releases", map[string]any{"checkHours": 2}); status != 400 {
		t.Errorf("bad interval: %d", status)
	}
	// Skipped EPs: listed, loaded once.
	if _, err := pool.Exec(t.Context(), `INSERT INTO skipped_eps (release_group_mbid, title, artist_name, albums) VALUES ($1, 'An EP', 'A', '[{"id": 999999, "title": "Gone"}]')`, acqOKC); err != nil {
		t.Fatal(err)
	}
	status, list := call(t, admin, "GET", srv.URL+"/api/acquisition/skipped-eps", nil)
	if status != 200 || len(items(list)) != 1 {
		t.Fatalf("skipped: %d %v", status, list)
	}
	if ep := items(list)[0].(map[string]any); ep["mbid"] != acqOKC || ep["title"] != "An EP" || ep["artist"] != "A" || ep["skippedAt"] == nil ||
		ep["albums"].([]any)[0].(map[string]any)["id"] != float64(0) || ep["albums"].([]any)[0].(map[string]any)["title"] != "Gone" {
		t.Errorf("skipped: %v", ep)
	}
	for _, c := range []struct {
		id   string
		want int
	}{{acqOKC, 204}, {acqOKC, 404}, {"nope", 400}} {
		if res := send(t, admin, "POST", srv.URL+"/api/acquisition/skipped-eps/"+c.id+"/load", nil); res.StatusCode != c.want {
			t.Errorf("load %s: %d, want %d", c.id, res.StatusCode, c.want)
		}
	}
	// Upgrade of an unknown album, and of one without a release group.
	if status, _ := call(t, admin, "POST", srv.URL+"/api/albums/99999/upgrade", nil); status != 404 {
		t.Errorf("unknown album: %d", status)
	}
	// Profiles carry the upgrade flag.
	status, body := call(t, admin, "GET", srv.URL+"/api/quality-profiles", nil)
	if status != 200 || len(items(body)) == 0 {
		t.Fatalf("profiles: %d %v", status, body)
	}
	first := items(body)[0].(map[string]any)
	if first["upgrade"] != false {
		t.Errorf("upgrade default: %v", first)
	}
	if status, p := call(t, admin, "PATCH", srv.URL+"/api/quality-profiles/"+itoa(int64(first["id"].(float64))), map[string]any{"upgrade": true}); status != 200 || p["upgrade"] != true {
		t.Errorf("enable upgrades: %d %v", status, p)
	}
}
