package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/library"
)

func TestArtistInfoAndImage(t *testing.T) {
	dir := t.TempDir()
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.ArtistInfo = artistinfo.New(artistinfo.Options{Pool: pool, Dir: dir, Online: false, Log: log})
	})
	ctx := context.Background()
	const mbid = "87c5dedd-371d-4a53-9f7f-80522fb7f3cb"

	var withInfo, without int64
	if err := pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Sigur Rós'`).Scan(&withInfo); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Artist 1'`).Scan(&without); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE artists SET mbid = $2 WHERE id = $1`, withInfo, mbid); err != nil {
		t.Fatal(err)
	}
	// The picture is a real image so thumbnails can be made of it.
	img := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(img, testPNG(90), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO artist_info (artist_id, bio_en, bio_de, wikipedia_en_url, wikipedia_de_url, website, image_source, image_path, image_credit_url, image_rev)
		VALUES ($1, 'An English text.', NULL, 'https://en.wikipedia.org/wiki/Sigur_R%C3%B3s', NULL, 'https://sigur-ros.co.uk',
		        'wikipedia', 'photo.png', 'https://en.wikipedia.org/wiki/Sigur_R%C3%B3s', 3)`, withInfo); err != nil {
		t.Fatal(err)
	}

	// Every endpoint needs a session.
	client = newClient(t)
	if res := get(t, fmt.Sprintf("%s/api/artists/%d/image", srv.URL, withInfo), nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("image without login: %d", res.StatusCode)
	}
	loginAdmin(t, srv)

	var a library.ArtistDetail
	getJSON(t, fmt.Sprintf("%s/api/artists/%d", srv.URL, withInfo), &a)
	if a.Bio.EN == nil || *a.Bio.EN != "An English text." || a.Bio.DE != nil || a.WikipediaURL.EN == nil || a.WikipediaURL.DE != nil ||
		a.Website == nil || *a.Website != "https://sigur-ros.co.uk" || !a.HasImage || a.ImageRev != 3 ||
		a.ImageSource == nil || *a.ImageSource != "wikipedia" || a.ImageCreditURL == nil {
		t.Errorf("artist with info: %+v", a)
	}
	var plain library.ArtistDetail
	getJSON(t, fmt.Sprintf("%s/api/artists/%d", srv.URL, without), &plain)
	if plain.Bio.EN != nil || plain.Website != nil || plain.HasImage || plain.ImageRev != 0 || plain.ImageSource != nil {
		t.Errorf("artist without info: %+v", plain)
	}

	// Lists and search carry the same flags.
	var page library.Page[library.Artist]
	getJSON(t, srv.URL+"/api/artists?limit=50", &page)
	flags := map[int64]bool{}
	for _, it := range page.Items {
		flags[it.ID] = it.HasImage
	}
	if len(flags) != 5 || !flags[withInfo] || flags[without] {
		t.Errorf("list flags: %v", flags)
	}
	var found library.SearchResult
	getJSON(t, srv.URL+"/api/search?q=sigur", &found)
	if len(found.Artists) != 1 || !found.Artists[0].HasImage || found.Artists[0].ImageRev != 3 {
		t.Errorf("search: %+v", found.Artists)
	}

	// The image, as is and as thumbnail; the revision makes it immutable.
	base := fmt.Sprintf("%s/api/artists/%d/image", srv.URL, withInfo)
	res := get(t, base, nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || len(body) != len(testPNG(90)) ||
		res.Header.Get("Cache-Control") != "private, max-age=86400" {
		t.Errorf("image: %d %s %d %q", res.StatusCode, res.Header.Get("Content-Type"), len(body), res.Header.Get("Cache-Control"))
	}
	if res := get(t, base+"?v=3", nil); res.Header.Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Errorf("revisioned image cache: %q", res.Header.Get("Cache-Control"))
	}
	if thumb := get(t, base+"?size=128&v=3", nil); thumb.StatusCode != 200 || thumb.Header.Get("Content-Type") != "image/webp" {
		t.Errorf("thumbnail: %d %s", thumb.StatusCode, thumb.Header.Get("Content-Type"))
	}
	if res := get(t, base+"?size=100", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad size: %d", res.StatusCode)
	}
	if res := get(t, fmt.Sprintf("%s/api/artists/%d/image", srv.URL, without), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("artist without image: %d", res.StatusCode)
	}
	if res := get(t, srv.URL+"/api/artists/x/image", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d", res.StatusCode)
	}
	if err := os.Remove(img); err != nil {
		t.Fatal(err)
	}
	if res := get(t, base, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("file gone: %d", res.StatusCode)
	}

	// Progress is part of the metadata status; the job can't start while offline.
	var st struct {
		ArtistInfo struct {
			Online  bool
			Running bool
			Artists struct{ Eligible, WithBio, WithImage, Pending int }
		}
	}
	getJSON(t, srv.URL+"/api/metadata/status", &st)
	if a := st.ArtistInfo.Artists; st.ArtistInfo.Online || a.Eligible != 1 || a.WithBio != 1 || a.WithImage != 1 || a.Pending != 0 {
		t.Errorf("status: %+v", st.ArtistInfo)
	}
	if res := send(t, client, "POST", srv.URL+"/api/artistinfo/run", nil); res.StatusCode != http.StatusConflict {
		t.Errorf("run while offline: %d", res.StatusCode)
	}
}

func TestArtistInfoWithoutService(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	var id int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM artists LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO artist_info (artist_id, image_path) VALUES ($1, 'x.png')`, id); err != nil {
		t.Fatal(err)
	}
	if res := get(t, fmt.Sprintf("%s/api/artists/%d/image", srv.URL, id), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("image without service: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/artistinfo/run", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("run without service: %d", res.StatusCode)
	}
}
