package api

import (
	"log/slog"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/covercheck"
)

type historyJSON struct {
	Items []struct {
		AlbumID  int64
		Rev      int
		HasCover bool
		Kind     string
		Reviewed bool
		Issues   []covercheck.Issue
	}
	Next   string
	Total  int
	Counts struct{ Open, Done int }
}

func TestImportHistoryEndpoints(t *testing.T) {
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.CoverCheck = covercheck.New(covercheck.Options{Pool: pool, MusicDir: d.MusicDir, Log: log})
	})
	loginAdmin(t, srv)
	list := srv.URL + "/api/import-history"

	// Scanned albums are only listed on request.
	var h historyJSON
	getJSON(t, list, &h)
	if h.Items == nil || len(h.Items) != 0 || h.Total != 0 {
		t.Errorf("without added: %+v", h)
	}
	res := get(t, list+"?added=true&limit=2", nil)
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("list: %d %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	if err := jsonBody(res, &h); err != nil || len(h.Items) != 2 || h.Next == "" || h.Total != 5 || h.Counts.Open != 5 ||
		h.Items[0].Kind != "added" || h.Items[0].Issues == nil {
		t.Fatalf("page: %+v %v", h, err)
	}
	first := h.Items[0]
	var next historyJSON
	getJSON(t, list+"?added=true&limit=2&days=0&cursor="+h.Next, &next)
	if len(next.Items) != 2 || next.Items[0].AlbumID == first.AlbumID || next.Items[0].AlbumID == h.Items[1].AlbumID {
		t.Errorf("second page: %+v", next)
	}

	review := list + "/review"
	body := map[string]any{"items": []map[string]any{{"albumId": first.AlbumID, "rev": first.Rev}}, "reviewed": true}
	var answer struct{ Applied []int64 }
	res = send(t, client, "POST", review, body)
	if err := jsonBody(res, &answer); res.StatusCode != 200 || err != nil || len(answer.Applied) != 1 || answer.Applied[0] != first.AlbumID {
		t.Fatalf("review: %d %+v %v", res.StatusCode, answer, err)
	}
	var user string
	if err := pool.QueryRow(t.Context(), `SELECT u.username FROM cover_reviews r JOIN users u ON u.id = r.reviewed_by`).Scan(&user); err != nil || user != "jens" {
		t.Errorf("reviewed by %q %v", user, err)
	}
	getJSON(t, list+"?added=true&state=done", &h)
	if h.Total != 1 || h.Counts.Open != 4 || h.Counts.Done != 1 || !h.Items[0].Reviewed {
		t.Errorf("done: %+v", h)
	}

	for _, q := range []string{"state=bogus", "days=-1", "days=x", "days=99999999999", "added=yes", "cursor=!!"} {
		if res := get(t, list+"?"+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}
	many := make([]map[string]any, 501)
	for i := range many {
		many[i] = map[string]any{"albumId": i + 1, "rev": 0}
	}
	for name, bad := range map[string]any{
		"no items":    map[string]any{"items": []any{}, "reviewed": true},
		"too many":    map[string]any{"items": many, "reviewed": true},
		"no reviewed": map[string]any{"items": many[:1]},
		"unknown":     map[string]any{"items": many[:1], "reviewed": true, "x": 1},
	} {
		if res := send(t, client, "POST", review, bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	if res := send(t, client, "POST", review, map[string]any{"items": many[:500], "reviewed": false}); res.StatusCode != 200 {
		t.Errorf("500 items: %d", res.StatusCode)
	}

	// Only admins.
	anon := newClient(t)
	if res := send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	for _, c := range []struct{ method, url string }{{"GET", list}, {"POST", review}} {
		if res := send(t, anon, c.method, c.url, body); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s anonymous: %d", c.method, res.StatusCode)
		}
		if res := send(t, anna, c.method, c.url, body); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s as user: %d", c.method, res.StatusCode)
		}
	}
}
