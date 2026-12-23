package api

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/covercheck"
)

type flagJSON struct {
	AlbumID  int64
	Title    string
	Artist   string
	Status   string
	Severity *string
	Width    int
	Height   int
	Format   string
	Source   string
	File     string
	Error    string
	Issues   []struct {
		Code     string
		Severity string
		Value    float64
	}
}

func TestCoverCheckEndpoints(t *testing.T) {
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.CoverCheck = covercheck.New(covercheck.Options{Pool: pool, MusicDir: d.MusicDir, Log: log})
	})
	loginAdmin(t, srv)
	ctx := t.Context()
	id := func(title string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `SELECT id FROM albums WHERE title = $1`, title).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	good, broken, noCover := id("Album 3"), id("Album 1"), id("Album 2")
	album := func(id int64) string { return srv.URL + "/api/albums/" + itoa(id) + "/covercheck" }

	var st struct {
		Running  bool
		Progress struct{ Processed, Queued int }
		Counts   struct{ Flagged, Problems, Hints, Ignored, OK, Failed, Pending int }
		Issues   map[string]int
		Settings struct{ MinSize int }
		// PA detection is off without a retouch service.
		PaDetection bool
	}
	getJSON(t, srv.URL+"/api/covercheck/status", &st)
	if st.Running || st.Counts.Pending != 2 || st.Settings.MinSize != 500 || st.PaDetection || st.Issues == nil {
		t.Errorf("status: %+v", st)
	}
	if res := get(t, album(good), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("flag before the check: %d", res.StatusCode)
	}

	var started struct{ Started bool }
	res := send(t, client, "POST", srv.URL+"/api/covercheck/run", nil)
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("run: %d", res.StatusCode)
	}
	if err := jsonBody(res, &started); err != nil || !started.Started {
		t.Errorf("run answer: %+v %v", started, err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		getJSON(t, srv.URL+"/api/covercheck/status", &st)
		if !st.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the check did not finish")
		}
	}
	if st.Progress.Processed != 2 || st.Counts.Failed != 1 || st.Counts.Pending != 0 {
		t.Errorf("after the run: %+v", st)
	}

	var f flagJSON
	getJSON(t, album(good), &f)
	if f.AlbumID != good || f.Title != "Album 3" || f.Artist != "Sigur Rós" || f.Format != "png" || f.Width != 600 || f.Source != "local" {
		t.Errorf("flag: %+v", f)
	}
	var list struct {
		Total int
		Items []flagJSON
	}
	getJSON(t, srv.URL+"/api/covercheck/albums?status=failed", &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].AlbumID != broken || list.Items[0].Error == "" {
		t.Errorf("failed list: %+v", list)
	}
	if res := get(t, album(noCover), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("album without a cover: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", album(noCover), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("check of an album without a cover: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/albums/99999/covercheck", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown album: %d", res.StatusCode)
	}

	// The minimum size moves the album's result; the check is done on request.
	for _, n := range []int{199, 3001} {
		if res := send(t, client, "PUT", srv.URL+"/api/covercheck/settings", map[string]int{"minSize": n}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("min size %d: %d", n, res.StatusCode)
		}
	}
	if res := send(t, client, "PUT", srv.URL+"/api/covercheck/settings", map[string]any{"minSize": 900, "x": 1}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown field: %d", res.StatusCode)
	}
	var set struct{ MinSize int }
	res = send(t, client, "PUT", srv.URL+"/api/covercheck/settings", map[string]int{"minSize": 900})
	if err := jsonBody(res, &set); res.StatusCode != 200 || err != nil || set.MinSize != 900 {
		t.Fatalf("settings: %d %+v %v", res.StatusCode, set, err)
	}
	res = send(t, client, "POST", album(good), nil)
	if err := jsonBody(res, &f); res.StatusCode != 200 || err != nil || f.Status != "flagged" || f.Severity == nil || *f.Severity != "problem" ||
		len(f.Issues) != 1 || f.Issues[0].Code != "low_resolution" || f.Issues[0].Value != 600 {
		t.Fatalf("check: %d %+v %v", res.StatusCode, f, err)
	}
	getJSON(t, srv.URL+"/api/covercheck/albums?severity=problem&issue=low_resolution&limit=10", &list)
	if list.Total != 1 || list.Items[0].AlbumID != good || list.Items[0].File != "folder.png" {
		t.Errorf("flagged list: %+v", list)
	}
	for _, q := range []string{"status=bogus", "severity=bogus"} {
		if res := get(t, srv.URL+"/api/covercheck/albums?"+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}

	res = send(t, client, "POST", album(good)+"/ignore", nil)
	if err := jsonBody(res, &f); res.StatusCode != 200 || err != nil || f.Status != "ignored" {
		t.Fatalf("ignore: %d %+v %v", res.StatusCode, f, err)
	}
	getJSON(t, srv.URL+"/api/covercheck/status", &st)
	if st.Counts.Ignored != 1 || st.Counts.Flagged != 0 {
		t.Errorf("counts: %+v", st.Counts)
	}
	res = send(t, client, "POST", album(good)+"/unignore", nil)
	if err := jsonBody(res, &f); res.StatusCode != 200 || err != nil || f.Status != "flagged" {
		t.Fatalf("unignore: %d %+v %v", res.StatusCode, f, err)
	}
	if res := send(t, client, "POST", album(noCover)+"/ignore", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("ignore without a result: %d", res.StatusCode)
	}

	// Only admins.
	anon := newClient(t)
	if res := send(t, anon, "GET", srv.URL+"/api/covercheck/status", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/covercheck/status"}, {"POST", "/api/covercheck/run"}, {"PUT", "/api/covercheck/settings"},
		{"GET", "/api/covercheck/albums"}, {"GET", "/api/albums/1/covercheck"}, {"POST", "/api/albums/1/covercheck"},
		{"POST", "/api/albums/1/covercheck/ignore"}, {"POST", "/api/albums/1/covercheck/unignore"},
	} {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]int{"minSize": 500}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as user: %d", c.method, c.path, res.StatusCode)
		}
	}
}

func TestCoverCheckOff(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/covercheck/status"}, {"POST", "/api/covercheck/run"}, {"GET", "/api/covercheck/albums"},
		{"GET", "/api/albums/1/covercheck"}, {"POST", "/api/albums/1/covercheck"},
	} {
		if res := send(t, client, c.method, srv.URL+c.path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s while off: %d", c.method, c.path, res.StatusCode)
		}
	}
}
