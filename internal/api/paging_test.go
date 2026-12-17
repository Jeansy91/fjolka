package api

import (
	"context"
	"fmt"
	"testing"
)

// pageAll follows the next cursors of a list and returns all items and the number of pages.
func pageAll(t *testing.T, fetch func(cursor string) map[string]any) ([]any, int) {
	t.Helper()
	var all []any
	cursor, pages := "", 0
	for {
		page := fetch(cursor)
		pages++
		all = append(all, items(page)...)
		next, _ := page["next"].(string)
		if next == "" {
			return all, pages
		}
		if pages > 50 {
			t.Fatal("cursor never ends")
		}
		cursor = next
	}
}

func TestListPaging(t *testing.T) {
	srv, pool, admin, anna := setupAcquisition(t, true)
	ctx := context.Background()
	var annaID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE username = 'anna'`).Scan(&annaID); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 120 wanted albums: every 4th failed, every 3rd imported, the rest waiting.
	exec(`INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by, added_at)
		SELECT md5('w' || i)::uuid, 'Album ' || i, 'Artist', CASE WHEN i % 4 = 0 THEN 'failed' WHEN i % 3 = 0 THEN 'imported' ELSE 'wanted' END, $1,
		       now() - (i || ' minutes')::interval
		  FROM generate_series(1, 120) i`, annaID)
	exec(`INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, updated_at)
		SELECT md5('w' || i)::uuid, 'Rel ' || i, 'g' || i, 'torrent', CASE WHEN i % 4 = 0 THEN 'failed' WHEN i % 3 = 0 THEN 'imported' ELSE 'downloading' END, now() - (i || ' seconds')::interval
		  FROM generate_series(1, 120) i`)
	exec(`INSERT INTO monitored_artists (artist_mbid, name) SELECT md5('m' || i)::uuid, 'Artist ' || lpad(i::text, 3, '0') FROM generate_series(1, 75) i`)
	exec(`INSERT INTO requests (user_id, kind, release_group_mbid, title, status, created_at)
		SELECT $1, 'album', md5('r' || i)::uuid, 'Req ' || i, 'approved', now() - (i || ' minutes')::interval FROM generate_series(1, 130) i`, annaID)

	get := func(c interface{}, path string) map[string]any {
		t.Helper()
		cl := admin
		if c == "anna" {
			cl = anna
		}
		code, body := call(t, cl, "GET", srv.URL+path, nil)
		if code != 200 {
			t.Fatalf("GET %s: %d %v", path, code, body)
		}
		return body
	}
	unique := func(list []any, key string) int {
		seen := map[any]bool{}
		for _, it := range list {
			seen[it.(map[string]any)[key]] = true
		}
		return len(seen)
	}

	t.Run("wanted", func(t *testing.T) {
		all, pages := pageAll(t, func(cur string) map[string]any { return get("admin", "/api/wanted?limit=50&cursor="+cur) })
		if len(all) != 120 || pages != 3 || unique(all, "mbid") != 120 {
			t.Fatalf("got %d items (%d unique) in %d pages", len(all), unique(all, "mbid"), pages)
		}
		first := get("admin", "/api/wanted?limit=50")
		if first["total"] != float64(120) || len(items(first)) != 50 || first["next"] == "" {
			t.Fatalf("first page: total %v, %d items, next %v", first["total"], len(items(first)), first["next"])
		}
		// Without a limit everything comes at once, as before.
		if b := get("admin", "/api/wanted"); len(items(b)) != 120 || b["next"] != nil {
			t.Fatalf("unpaged: %d items, next %v", len(items(b)), b["next"])
		}
		for filter, want := range map[string]int{"failed": 30, "done": 30, "active": 60} {
			f := get("admin", "/api/wanted?limit=50&filter="+filter)
			if f["total"] != float64(want) {
				t.Errorf("filter %s: total %v, want %d", filter, f["total"], want)
			}
		}
		some := get("admin", fmt.Sprintf("/api/wanted?mbids=%s,%s", first["items"].([]any)[0].(map[string]any)["mbid"], first["items"].([]any)[1].(map[string]any)["mbid"]))
		if len(items(some)) != 2 {
			t.Fatalf("mbids filter: %d items", len(items(some)))
		}
	})

	t.Run("downloads", func(t *testing.T) {
		all, pages := pageAll(t, func(cur string) map[string]any { return get("admin", "/api/downloads?limit=50&cursor="+cur) })
		if len(all) != 120 || pages != 3 || unique(all, "id") != 120 {
			t.Fatalf("got %d items (%d unique) in %d pages", len(all), unique(all, "id"), pages)
		}
		// The default page stays 100 downloads.
		if b := get("admin", "/api/downloads"); len(items(b)) != 100 || b["total"] != float64(120) || b["next"] == "" {
			t.Fatalf("default: %d items, total %v", len(items(b)), b["total"])
		}
		if f := get("admin", "/api/downloads?filter=failed&limit=10"); len(items(f)) != 10 || f["total"] != float64(30) {
			t.Fatalf("failed: %d items, total %v", len(items(f)), f["total"])
		}
		if f := get("anna", "/api/downloads?filter=active&limit=50"); f["total"] != float64(60) {
			t.Fatalf("member active: total %v", f["total"])
		}
	})

	t.Run("monitored", func(t *testing.T) {
		all, pages := pageAll(t, func(cur string) map[string]any { return get("admin", "/api/monitored?limit=50&cursor="+cur) })
		if len(all) != 75 || pages != 2 || unique(all, "mbid") != 75 {
			t.Fatalf("got %d items in %d pages", len(all), pages)
		}
		if all[0].(map[string]any)["name"] != "Artist 001" {
			t.Fatalf("order: %v", all[0])
		}
		if b := get("admin", "/api/monitored"); len(items(b)) != 75 {
			t.Fatalf("unpaged: %d", len(items(b)))
		}
	})

	t.Run("requests", func(t *testing.T) {
		all, pages := pageAll(t, func(cur string) map[string]any { return get("anna", "/api/requests?limit=50&cursor="+cur) })
		if len(all) != 130 || pages != 3 || unique(all, "id") != 130 {
			t.Fatalf("got %d items in %d pages", len(all), pages)
		}
		if b := get("anna", "/api/requests"); len(items(b)) != 100 || b["total"] != float64(130) {
			t.Fatalf("default: %d items, total %v", len(items(b)), b["total"])
		}
	})

	t.Run("counts", func(t *testing.T) {
		c := get("admin", "/api/acquisition/counts")
		if c["wanted"] != float64(90) || c["monitored"] != float64(75) || c["blocked"] != float64(0) {
			t.Fatalf("admin counts: %v", c)
		}
		if c := get("anna", "/api/acquisition/counts"); c["pending"] != float64(0) || c["downloads"] != float64(120) {
			t.Fatalf("member counts: %v", c)
		}
	})

	t.Run("releases and arrivals", func(t *testing.T) {
		if p := get("anna", "/api/releases?kind=upcoming&limit=10"); p["total"] != float64(0) || len(items(p)) != 0 {
			t.Fatalf("releases: %v", p)
		}
		if p := get("anna", "/api/arrivals?limit=10"); p["total"] != float64(0) {
			t.Fatalf("arrivals: %v", p)
		}
	})

	t.Run("bad input", func(t *testing.T) {
		for _, path := range []string{"/api/wanted?cursor=%21%21", "/api/wanted?filter=nope", "/api/downloads?filter=nope", "/api/downloads?cursor=abc", "/api/monitored?cursor=x", "/api/releases?kind=nope", "/api/requests?cursor=!", "/api/wanted?mbids=nope"} {
			if code, _ := call(t, admin, "GET", srv.URL+path, nil); code != 400 {
				t.Errorf("GET %s: %d, want 400", path, code)
			}
		}
	})
}
