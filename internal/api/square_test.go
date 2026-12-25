package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
)

func TestCoverSquare(t *testing.T) {
	var music string
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		music = d.MusicDir
		d.Artwork = artwork.New(artwork.Options{
			MusicDir: d.MusicDir,
			Pool:     pool, Settings: settings.New(pool), Dir: t.TempDir(), Online: false, Log: log,
			Finder: &artwork.Finder{MB: musicbrainz.New(musicbrainz.Options{}), CAA: artwork.NewCAA("", ""), Fanart: artwork.NewFanart("", "", "")},
		})
	})
	var wide bytes.Buffer
	_ = png.Encode(&wide, image.NewGray(image.Rect(0, 0, 30, 20)))
	local := filepath.Join(music, "wide.png")
	if err := os.WriteFile(local, wide.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var id, none int64
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `UPDATE albums SET cover_path = $1, art_path = NULL WHERE title = 'Album 3' RETURNING id`, local).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `UPDATE albums SET cover_path = NULL, art_path = NULL WHERE title = 'Album 4' RETURNING id`).Scan(&none); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE albums SET art_rev = 0 WHERE id = $1`, none); err != nil {
		t.Fatal(err)
	}
	var rev int
	if err := pool.QueryRow(ctx, `SELECT art_rev FROM albums WHERE id = $1`, id).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	url := func(id int64) string { return fmt.Sprintf("%s/api/albums/%d/cover/square", srv.URL, id) }
	crop := map[string]any{"mode": "crop", "x": 5, "y": 0, "size": 20, "rev": rev}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for key, val := range crop {
			m[key] = val
		}
		m[k] = v
		return m
	}

	if res := send(t, newClient(t), "POST", url(id), crop); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	loginAdmin(t, srv)
	admin := client
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	if res := send(t, anna, "POST", url(id), crop); res.StatusCode != http.StatusForbidden {
		t.Errorf("not an admin: %d", res.StatusCode)
	}

	answer := func(id int64, body any) (int, string, int) {
		res := send(t, admin, "POST", url(id), body)
		var a struct {
			Code     string
			CoverRev int
		}
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(res.Body)
		_ = json.Unmarshal(b.Bytes(), &a)
		return res.StatusCode, a.Code, a.CoverRev
	}
	for name, c := range map[string]struct {
		id     int64
		body   any
		status int
		code   string
	}{
		"unknown album": {99999, crop, http.StatusNotFound, ""},
		"no cover":      {none, with("rev", 0), http.StatusNotFound, ""},
		"outside":       {id, with("x", 11), http.StatusBadRequest, ""},
		"mode":          {id, with("mode", "round"), http.StatusBadRequest, ""},
		"stale":         {id, with("rev", rev+1), http.StatusConflict, "cover_changed"},
	} {
		status, code, _ := answer(c.id, c.body)
		if status != c.status || c.code != "" && code != c.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
	if status, _, got := answer(id, crop); status != http.StatusOK || got != rev+1 {
		t.Fatalf("crop: %d rev %d", status, got)
	}
	res := get(t, fmt.Sprintf("%s/api/albums/%d/cover?v=%d", srv.URL, id, rev+1), nil)
	cfg, _, err := image.DecodeConfig(res.Body)
	if err != nil || cfg.Width != 20 || cfg.Height != 20 {
		t.Errorf("cover: %d %dx%d %v", res.StatusCode, cfg.Width, cfg.Height, err)
	}
}
