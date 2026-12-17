package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/retouch"
)

// retouchFake answers like the retouch service: a logo in the corner, and
// white paint where it is told to inpaint.
func retouchFake(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"ready":true,"model":"fake"}`))
	})
	mux.HandleFunc("POST /detect", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"width":600,"height":600,"boxes":[{"x":500,"y":540,"w":80,"h":40,"score":0.8}]}`))
	})
	mux.HandleFunc("POST /inpaint", func(w http.ResponseWriter, r *http.Request) {
		img, err := png.Decode(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"bad image"}`))
			return
		}
		q := r.URL.Query()
		var x, y, bw, bh int
		for k, p := range map[string]*int{"x": &x, "y": &y, "w": &bw, "h": &bh} {
			_ = json.Unmarshal([]byte(q.Get(k)), p)
		}
		if bw <= 0 || bh <= 0 || x+bw > 600 || y+bh > 600 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"box outside the image"}`))
			return
		}
		out := image.NewNRGBA(img.Bounds())
		draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
		draw.Draw(out, image.Rect(x, y, x+bw, y+bh), image.NewUniform(color.Black), image.Point{}, draw.Src)
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, out)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestRetouchEndpoints(t *testing.T) {
	fake := retouchFake(t)
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Retouch = retouch.New(retouch.Options{
			Pool: pool, Client: retouch.NewClient(fake.URL, nil), Dir: t.TempDir(), MusicDir: d.MusicDir, FFmpeg: "ffmpeg", Log: log,
		})
	})
	loginAdmin(t, srv)
	ctx := context.Background()
	var id int64
	if err := pool.QueryRow(ctx, `SELECT id FROM albums WHERE title = 'Album 3'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	base := srv.URL + "/api/albums/" + itoa(id)

	var st struct {
		Enabled, Available, Running bool
		Counts                      struct{ Ready, Pending int }
	}
	getJSON(t, srv.URL+"/api/retouch/status", &st)
	if !st.Enabled || !st.Available || st.Running || st.Counts.Pending == 0 {
		t.Errorf("status: %+v", st)
	}
	var p struct {
		Status    string
		Rev       int
		Retouched bool
		ImageURL  string
		Box       *struct{ X, Y, W, H int }
	}
	getJSON(t, base+"/retouch", &p)
	if p.Status != "unchecked" || p.Retouched {
		t.Errorf("initial: %+v", p)
	}
	post := func(path string, body any, into any) int {
		res := send(t, client, "POST", base+path, body)
		if into != nil && res.StatusCode == 200 {
			if err := jsonBody(res, into); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}
	if code := post("/retouch/detect", nil, &p); code != 200 || p.Status != "found" || p.Box == nil || p.Box.X != 500 {
		t.Fatalf("detect: %d %+v", code, p)
	}
	if code := post("/retouch/render", map[string]int{"x": 590, "y": 0, "w": 50, "h": 10}, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("box outside: %d", code)
	}
	if code := post("/retouch/render", map[string]any{"x": 500, "y": 540, "w": 80, "h": 40, "zzz": 1}, nil); code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", code)
	}
	if code := post("/retouch/accept", nil, nil); code != http.StatusConflict {
		t.Errorf("accept before render: %d", code)
	}
	if code := post("/retouch/render", map[string]int{"x": 500, "y": 540, "w": 80, "h": 40}, &p); code != 200 || p.Status != "ready" || p.ImageURL == "" {
		t.Fatalf("render: %d %+v", code, p)
	}

	// The preview is served; the normal cover is still the original.
	orig := get(t, base+"/cover?v=0", nil)
	origBody, _ := io.ReadAll(orig.Body)
	prev := get(t, srv.URL+p.ImageURL, nil)
	prevBody, _ := io.ReadAll(prev.Body)
	if prev.StatusCode != 200 || prev.Header.Get("Content-Type") != "image/png" || bytes.Equal(prevBody, origBody) {
		t.Errorf("preview: %d %s", prev.StatusCode, prev.Header.Get("Content-Type"))
	}
	if thumb := get(t, srv.URL+p.ImageURL+"&size=128", nil); thumb.StatusCode != 200 || thumb.Header.Get("Content-Type") != "image/webp" {
		t.Errorf("preview thumbnail: %d", thumb.StatusCode)
	}
	var list struct {
		Total int
		Items []struct {
			AlbumID int64
			Title   string
			Artist  string
			Status  string
			Rev     int
		}
	}
	getJSON(t, srv.URL+"/api/retouch/proposals?status=ready&limit=10", &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].AlbumID != id || list.Items[0].Artist != "Sigur Rós" {
		t.Errorf("proposals: %+v", list)
	}
	if res := get(t, srv.URL+"/api/retouch/proposals?status=bogus", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad status filter: %d", res.StatusCode)
	}

	// Apply.
	var album struct {
		CoverRev       int
		CoverRetouched bool
	}
	getJSON(t, base, &album)
	if album.CoverRetouched || album.CoverRev != 0 {
		t.Errorf("album before accept: %+v", album)
	}
	if code := post("/retouch/accept", nil, &p); code != 200 || p.Status != "accepted" || !p.Retouched {
		t.Fatalf("accept: %d %+v", code, p)
	}
	getJSON(t, base, &album)
	if !album.CoverRetouched || album.CoverRev != 1 {
		t.Errorf("album after accept: %+v", album)
	}
	cur := get(t, base+"/cover?v=1", nil)
	curBody, _ := io.ReadAll(cur.Body)
	if !bytes.Equal(curBody, prevBody) {
		t.Error("the cover is not the retouched image")
	}
	if thumb := get(t, base+"/cover?size=128&v=1", nil); thumb.StatusCode != 200 || thumb.Header.Get("Content-Type") != "image/webp" {
		t.Errorf("thumbnail of the retouched cover: %d", thumb.StatusCode)
	}
	if code := post("/retouch/detect", nil, nil); code != http.StatusConflict {
		t.Errorf("detect while retouched: %d", code)
	}

	// Restore the original.
	if code := post("/retouch/restore", nil, &p); code != 200 || p.Retouched || p.Status != "rejected" {
		t.Fatalf("restore: %d %+v", code, p)
	}
	getJSON(t, base, &album)
	if album.CoverRetouched || album.CoverRev != 2 {
		t.Errorf("album after restore: %+v", album)
	}
	back := get(t, base+"/cover?v=2", nil)
	backBody, _ := io.ReadAll(back.Body)
	if !bytes.Equal(backBody, origBody) {
		t.Error("the original cover is not served after restoring")
	}
	if code := post("/retouch/restore", nil, nil); code != http.StatusConflict {
		t.Errorf("restore twice: %d", code)
	}
	if res := send(t, client, "POST", srv.URL+"/api/albums/99999/retouch/detect", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown album: %d", res.StatusCode)
	}

	// The scan only proposes.
	if res := send(t, client, "POST", srv.URL+"/api/retouch/run", nil); res.StatusCode != http.StatusAccepted {
		t.Fatalf("run: %d", res.StatusCode)
	}

	// Permissions: anonymous 401, normal users 403.
	anon := newClient(t)
	if res := send(t, anon, "GET", srv.URL+"/api/retouch/status", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous status: %d", res.StatusCode)
	}
	if res := send(t, anon, "GET", base+"/retouch/image", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous image: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/retouch/status"}, {"POST", "/api/retouch/run"}, {"GET", "/api/retouch/proposals"}, {"GET", "/api/albums/1/retouch"},
		{"POST", "/api/albums/1/retouch/detect"}, {"POST", "/api/albums/1/retouch/render"}, {"POST", "/api/albums/1/retouch/accept"},
		{"POST", "/api/albums/1/retouch/reject"}, {"POST", "/api/albums/1/retouch/restore"},
	} {
		if res := send(t, anna, c.method, srv.URL+c.path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as user: %d", c.method, c.path, res.StatusCode)
		}
	}
}

func TestRetouchOff(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	var st struct{ Enabled, Available bool }
	getJSON(t, srv.URL+"/api/retouch/status", &st)
	if st.Enabled || st.Available {
		t.Errorf("status: %+v", st)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/retouch/run"}, {"GET", "/api/retouch/proposals"}, {"GET", "/api/albums/1/retouch"},
		{"POST", "/api/albums/1/retouch/detect"}, {"POST", "/api/albums/1/retouch/accept"}, {"GET", "/api/albums/1/retouch/image"},
	} {
		if res := send(t, client, c.method, srv.URL+c.path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s while off: %d", c.method, c.path, res.StatusCode)
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
