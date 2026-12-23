package api

import (
	"net/http"
	"testing"
)

func TestLeftoversAccess(t *testing.T) {
	srv, _, admin, anna := setupAcquisition(t, true)
	anon := newClient(t)
	routes := []struct{ method, path string }{
		{"GET", "/api/leftovers"}, {"POST", "/api/leftovers/scan"}, {"POST", "/api/leftovers/scan/stop"},
		{"GET", "/api/leftovers/items?view=fits"}, {"GET", "/api/leftovers/items/1"}, {"GET", "/api/leftovers/items/1/search"},
		{"POST", "/api/leftovers/items/1/match"}, {"POST", "/api/leftovers/import"}, {"POST", "/api/leftovers/trash"},
		{"POST", "/api/leftovers/restore"}, {"POST", "/api/leftovers/trash/empty"}, {"POST", "/api/leftovers/ignore"},
	}
	for _, c := range routes {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("member %s %s: %d", c.method, c.path, res.StatusCode)
		}
		if res := send(t, anon, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, res.StatusCode)
		}
	}
	// Without a downloads folder.
	code, o := call(t, admin, "GET", srv.URL+"/api/leftovers", nil)
	if code != 200 || o["state"] != "no_downloads_dir" || o["scan"] != nil {
		t.Errorf("overview: %d %v", code, o)
	}
	if code, res := call(t, admin, "POST", srv.URL+"/api/leftovers/scan", nil); code != 409 || res["code"] != "no_downloads_dir" {
		t.Errorf("scan: %d %v", code, res)
	}
	if code, res := call(t, admin, "GET", srv.URL+"/api/leftovers/items?view=fits", nil); code != 200 || len(items(res)) != 0 {
		t.Errorf("items: %d %v", code, res)
	}
	if code, _ := call(t, admin, "GET", srv.URL+"/api/leftovers/items?view=nope", nil); code != 400 {
		t.Errorf("bad view: %d", code)
	}
	if code, res := call(t, admin, "GET", srv.URL+"/api/leftovers/items/999", nil); code != 404 || res["code"] != "not_found" {
		t.Errorf("unknown item: %d %v", code, res)
	}
	if code, res := call(t, admin, "POST", srv.URL+"/api/leftovers/import", map[string]any{"view": "fits"}); code != 409 || res["code"] != "no_downloads_dir" {
		t.Errorf("import: %d %v", code, res)
	}
	if code, _ := call(t, admin, "POST", srv.URL+"/api/leftovers/ignore", map[string]any{"ids": []int{1}, "ignore": true}); code != 204 {
		t.Errorf("ignore: %d", code)
	}
}
