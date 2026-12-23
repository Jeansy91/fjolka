package api

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
)

func TestCoverUpload(t *testing.T) {
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Artwork = artwork.New(artwork.Options{
			MusicDir: d.MusicDir,
			Pool:     pool, Settings: settings.New(pool), Dir: t.TempDir(), Online: false, Log: log,
			Finder: &artwork.Finder{MB: musicbrainz.New(musicbrainz.Options{}), CAA: artwork.NewCAA("", ""), Fanart: artwork.NewFanart("", "", "")},
		})
	})
	var id int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM albums WHERE title = 'Album 3'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("%s/api/albums/%d", srv.URL, id)
	upload := func(c *http.Client, url, field string, data []byte) (*http.Response, string) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		// Name and type header don't count, only the content.
		fw, _ := mw.CreateFormFile(field, "cover.txt")
		_, _ = fw.Write(data)
		_ = mw.Close()
		req, _ := http.NewRequest(http.MethodPost, url, &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var e struct {
			Code     string
			CoverRev int
			HasCover bool
		}
		_ = jsonBody(res, &e)
		if res.StatusCode == 200 {
			e.Code = fmt.Sprintf("rev %d %v", e.CoverRev, e.HasCover)
		}
		return res, e.Code
	}

	if res, _ := upload(newClient(t), base+"/cover/upload", "file", testPNG(7)); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	loginAdmin(t, srv)
	admin := client
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	if res, _ := upload(anna, base+"/cover/upload", "file", testPNG(7)); res.StatusCode != http.StatusForbidden {
		t.Errorf("not an admin: %d", res.StatusCode)
	}
	if res, _ := upload(admin, srv.URL+"/api/albums/99999/cover/upload", "file", testPNG(7)); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown album: %d", res.StatusCode)
	}
	if res, code := upload(admin, base+"/cover/upload", "file", []byte("<svg/>")); res.StatusCode != http.StatusUnsupportedMediaType || code != "unsupported_image" {
		t.Errorf("bad type: %d %s", res.StatusCode, code)
	}
	if res, code := upload(admin, base+"/cover/upload", "file", make([]byte, artwork.MaxUpload+1)); res.StatusCode != http.StatusRequestEntityTooLarge || code != "image_too_large" {
		t.Errorf("too large: %d %s", res.StatusCode, code)
	}
	var big bytes.Buffer
	_ = png.Encode(&big, image.NewGray(image.Rect(0, 0, 7100, 7100)))
	if res, code := upload(admin, base+"/cover/upload", "file", big.Bytes()); res.StatusCode != http.StatusRequestEntityTooLarge || code != "image_too_large" {
		t.Errorf("too many pixels: %d %s", res.StatusCode, code)
	}
	if res, _ := upload(admin, base+"/cover/upload", "other", testPNG(7)); res.StatusCode != http.StatusBadRequest {
		t.Errorf("no file: %d", res.StatusCode)
	}
	if res := get(t, base+"/cover/candidates/upload/preview", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("preview before: %d", res.StatusCode)
	}

	if res, state := upload(admin, base+"/cover/upload", "file", testPNG(7)); res.StatusCode != 200 || state != "rev 1 true" {
		t.Fatalf("upload: %d %s", res.StatusCode, state)
	}
	var l struct {
		Source     string
		Available  bool
		Candidates []struct {
			ID, Source, PreviewURL string
			Width                  int
			Current                bool
		}
	}
	getJSON(t, base+"/cover/candidates?source=upload", &l)
	if !l.Available || len(l.Candidates) != 1 || l.Candidates[0].ID != "upload" || !l.Candidates[0].Current || l.Candidates[0].Width != 16 ||
		!strings.HasSuffix(l.Candidates[0].PreviewURL, "/upload/preview?v=1") {
		t.Fatalf("list: %+v", l)
	}
	if res := get(t, srv.URL+l.Candidates[0].PreviewURL, nil); res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/") {
		t.Errorf("preview: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if res := send(t, admin, "PUT", base+"/cover", map[string]string{"candidate": "upload"}); res.StatusCode != 200 {
		t.Errorf("choose current upload: %d", res.StatusCode)
	}
	if res := get(t, base+"/cover?v=1", nil); res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("cover: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
}
