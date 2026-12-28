package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/cleanup"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/settings"
)

func TestCleanupEndpoints(t *testing.T) {
	var svc *cleanup.Service
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		tpl, _ := importer.ParseTemplate(importer.DefaultTemplate)
		var err error
		svc, err = cleanup.New(context.Background(), cleanup.Options{
			Pool: pool, LibraryDir: d.MusicDir, Log: log, Pause: -1,
			Config: func(context.Context) (cleanup.Config, error) {
				return cleanup.Config{Template: tpl, Policy: importer.DefaultTagPolicy(), Cover: importer.CoverEmbedded}, nil
			},
			Hold: d.Scanner.Hold, Settings: settings.New(pool),
		})
		if err != nil {
			t.Fatal(err)
		}
		d.Cleanup = svc
		// An orphaned lyrics file.
		if err := os.WriteFile(filepath.Join(d.MusicDir, "Artist 1", "Album", "99 Gone.lrc"), []byte("[00:01.00]x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	loginAdmin(t, srv)
	wait := func() {
		for range 200 {
			if svc.Running() == "" {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("job still running")
	}
	var st struct {
		Library string
		Running string
		Scan    *struct{ Status string }
		Counts  map[string]struct{ Pending, Applied int }
	}
	getJSON(t, srv.URL+"/api/cleanup", &st)
	if st.Library != "ok" || st.Scan != nil || st.Running != "" {
		t.Fatalf("status: %+v", st)
	}
	// Applying before a scan has nothing to apply.
	if res := send(t, client, "POST", srv.URL+"/api/cleanup/apply", map[string]any{"category": "orphans"}); res.StatusCode != http.StatusConflict {
		t.Errorf("apply without a plan: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/cleanup/scan", map[string]any{"checkCover": false}); res.StatusCode != http.StatusAccepted {
		t.Fatalf("scan: %d", res.StatusCode)
	}
	wait()
	getJSON(t, srv.URL+"/api/cleanup", &st)
	if st.Scan == nil || st.Scan.Status != "ready" || st.Counts["orphans"].Pending != 1 {
		t.Fatalf("after the scan: %+v", st)
	}
	for body, want := range map[string]int{`both`: http.StatusBadRequest, cleanup.KeepSource: http.StatusConflict} {
		res := send(t, client, "POST", srv.URL+"/api/cleanup/duplicates", map[string]any{"from": "a", "to": "b", "keep": body})
		if res.StatusCode != want {
			t.Errorf("keep %s: %d, want %d", body, res.StatusCode, want)
		}
	}
	for keep, want := range map[string]int{"both": http.StatusBadRequest, cleanup.KeepSource: http.StatusConflict} {
		res := send(t, client, "POST", srv.URL+"/api/cleanup/duplicates", map[string]any{"from": "a", "to": "b", "keep": keep})
		if res.StatusCode != want {
			t.Errorf("keep %s: %d, want %d", keep, res.StatusCode, want)
		}
	}
	// Exactly one of ids, from and to, or all.
	for _, c := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"all": true, "keep": cleanup.KeepRecommended}, http.StatusConflict},
		{map[string]any{"ids": []int64{1}, "keep": cleanup.KeepRecommended}, http.StatusConflict},
		{map[string]any{"keep": cleanup.KeepRecommended}, http.StatusBadRequest},
		{map[string]any{"all": false, "ids": []int64{}, "keep": cleanup.KeepSource}, http.StatusBadRequest},
		{map[string]any{"all": true, "ids": []int64{1}, "keep": cleanup.KeepSource}, http.StatusBadRequest},
		{map[string]any{"all": true, "from": "a", "keep": cleanup.KeepSource}, http.StatusBadRequest},
		{map[string]any{"ids": []int64{1}, "to": "b", "keep": cleanup.KeepSource}, http.StatusBadRequest},
		{map[string]any{"all": true, "keep": "both"}, http.StatusBadRequest},
	} {
		if res := send(t, client, "POST", srv.URL+"/api/cleanup/duplicates", c.body); res.StatusCode != c.want {
			t.Errorf("%v: %d, want %d", c.body, res.StatusCode, c.want)
		}
	}
	var list struct {
		Items []struct {
			ID   int64
			Path string
		}
		Total int
	}
	getJSON(t, srv.URL+"/api/cleanup/items?category=orphans", &list)
	if list.Total != 1 || list.Items[0].Path != "Artist 1/Album/99 Gone.lrc" {
		t.Fatalf("items: %+v", list)
	}
	if res := get(t, srv.URL+"/api/cleanup/items?category=nope", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad category: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/cleanup/apply", map[string]any{"category": "orphans"}); res.StatusCode != http.StatusAccepted {
		t.Fatalf("apply: %d", res.StatusCode)
	}
	wait()
	getJSON(t, srv.URL+"/api/cleanup", &st)
	if st.Counts["orphans"].Applied != 1 || st.Counts["orphans"].Pending != 0 {
		t.Errorf("after apply: %+v", st.Counts["orphans"])
	}
	if res := send(t, client, "POST", srv.URL+"/api/cleanup/undo", nil); res.StatusCode != http.StatusAccepted {
		t.Fatalf("undo: %d", res.StatusCode)
	}
	wait()
	if res := send(t, client, "POST", srv.URL+"/api/cleanup/trash/empty", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("empty trash: %d", res.StatusCode)
	}

	// Singles and EPs: each its own switch, EPs off at first.
	for _, c := range []struct {
		path string
		auto bool
	}{{"/api/cleanup/singles", true}, {"/api/cleanup/eps", false}} {
		if status, body := call(t, client, "GET", srv.URL+c.path, nil); status != 200 || body["auto"] != c.auto || body["removed"] == nil {
			t.Errorf("GET %s: %d %v", c.path, status, body)
		}
		if status, body := call(t, client, "PUT", srv.URL+c.path, map[string]any{"auto": !c.auto}); status != 200 || body["auto"] != !c.auto {
			t.Errorf("PUT %s: %d %v", c.path, status, body)
		}
		if res := send(t, client, "PUT", srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("PUT %s without auto: %d", c.path, res.StatusCode)
		}
		if res := send(t, client, "POST", srv.URL+c.path+"/999/restore", nil); res.StatusCode != http.StatusConflict {
			t.Errorf("restore at %s: %d", c.path, res.StatusCode)
		}
	}

	// Only admins.
	if res := send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	anon := newClient(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/cleanup"}, {"POST", "/api/cleanup/scan"}, {"POST", "/api/cleanup/scan/pause"}, {"POST", "/api/cleanup/scan/resume"},
		{"GET", "/api/cleanup/items?category=rename"}, {"POST", "/api/cleanup/ignore"}, {"POST", "/api/cleanup/apply"}, {"POST", "/api/cleanup/undo"},
		{"POST", "/api/cleanup/trash/empty"}, {"GET", "/api/cleanup/eps"}, {"PUT", "/api/cleanup/eps"}, {"POST", "/api/cleanup/eps/1/restore"},
	} {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as user: %d", c.method, c.path, res.StatusCode)
		}
		if res := send(t, anon, c.method, srv.URL+c.path, map[string]any{}); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c.method, c.path, res.StatusCode)
		}
	}
}

func TestCleanupOff(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	if res := send(t, client, "GET", srv.URL+"/api/cleanup", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("without a service: %d", res.StatusCode)
	}
}

func TestAlbumDeletionEndpoints(t *testing.T) {
	var pool *pgxpool.Pool
	srv, _ := setupWith(t, func(d *Deps, p *pgxpool.Pool, log *slog.Logger) {
		pool = p
		svc, err := cleanup.New(context.Background(), cleanup.Options{Pool: p, LibraryDir: d.MusicDir, Log: log, Pause: -1, Hold: d.Scanner.Hold})
		if err != nil {
			t.Fatal(err)
		}
		d.Cleanup = svc
	})
	loginAdmin(t, srv)
	var album int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM albums WHERE title = 'Album 2'`).Scan(&album); err != nil {
		t.Fatal(err)
	}
	if res := send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	path := fmt.Sprintf("%s/api/albums/%d", srv.URL, album)
	for _, c := range []struct{ method, url string }{
		{"GET", path + "/deletion"}, {"DELETE", path}, {"GET", srv.URL + "/api/cleanup/albums"}, {"POST", srv.URL + "/api/cleanup/albums/1/restore"},
	} {
		if res := send(t, anna, c.method, c.url, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("member %s %s: %d", c.method, c.url, res.StatusCode)
		}
	}
	var preview struct{ Tracks, Bytes, Playlists, Likes int }
	getJSON(t, path+"/deletion", &preview)
	if preview.Tracks != 1 || preview.Bytes <= 0 {
		t.Errorf("preview: %+v", preview)
	}
	if res := send(t, client, "DELETE", srv.URL+"/api/albums/999999", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown album: %d", res.StatusCode)
	}
	res := send(t, client, "DELETE", path, nil)
	var done struct {
		ID         int64 `json:"id"`
		ArtistGone bool  `json:"artistGone"`
	}
	if err := json.NewDecoder(res.Body).Decode(&done); err != nil || res.StatusCode != http.StatusOK || done.ID == 0 || !done.ArtistGone {
		t.Fatalf("delete: %d %+v %v", res.StatusCode, done, err)
	}
	var list struct {
		Removed []cleanup.DeletedAlbum `json:"removed"`
	}
	getJSON(t, srv.URL+"/api/cleanup/albums", &list)
	if len(list.Removed) != 1 || list.Removed[0].ID != done.ID || list.Removed[0].RemovedBy == "" {
		t.Fatalf("list: %+v", list)
	}
	res = send(t, client, "POST", fmt.Sprintf("%s/api/cleanup/albums/%d/restore", srv.URL, done.ID), nil)
	var back struct {
		AlbumID int64 `json:"albumId"`
	}
	if err := json.NewDecoder(res.Body).Decode(&back); err != nil || res.StatusCode != http.StatusOK || back.AlbumID != album {
		t.Fatalf("restore: %d %+v %v", res.StatusCode, back, err)
	}
	res = send(t, client, "POST", fmt.Sprintf("%s/api/cleanup/albums/%d/restore", srv.URL, done.ID), nil)
	if res.StatusCode != http.StatusConflict {
		t.Errorf("restore twice: %d", res.StatusCode)
	}
}
