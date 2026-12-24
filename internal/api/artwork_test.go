package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
)

const (
	testRG    = "11111111-aaaa-4aaa-8aaa-000000000001"
	relDirty  = "22222222-aaaa-4aaa-8aaa-000000000001"
	relClean  = "22222222-aaaa-4aaa-8aaa-000000000002"
	imgPrefix = "/img/"
)

func testPNG(seed int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for x := 0; x < 16; x++ {
		for y := 0; y < 16; y++ {
			img.Set(x, y, color.RGBA{uint8(seed), uint8(x * 10), uint8(y * 10), 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// onlineFake plays MusicBrainz and the Cover Art Archive for one release group
// with a clean and an explicit edition.
func onlineFake(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ws/2/release":
			_, _ = fmt.Fprintf(w, `{"release-count":2,"releases":[
			 {"id":%q,"status":"Official","country":"US","date":"2017-04-14","disambiguation":"explicit, with Parental Advisory","cover-art-archive":{"front":true}},
			 {"id":%q,"status":"Official","country":"US","date":"2017-04-21","disambiguation":"clean, no Parental Advisory","cover-art-archive":{"front":true}}]}`, relDirty, relClean)
		case strings.HasPrefix(r.URL.Path, "/release/"):
			name := "dirty"
			if strings.HasSuffix(r.URL.Path, relClean) {
				name = "clean"
			}
			_, _ = fmt.Fprintf(w, `{"images":[{"approved":true,"front":true,"id":40830094287,"image":"%[1]s/img/%[2]s.png","thumbnails":{"250":"%[1]s/img/%[2]s-250.png","1200":"%[1]s/img/%[2]s-1200.png"}}]}`, srv.URL, name)
		case strings.HasPrefix(r.URL.Path, imgPrefix):
			seed := 40
			if strings.Contains(r.URL.Path, "clean") {
				seed = 200
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(testPNG(seed))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestArtworkEndpoints(t *testing.T) {
	fake := onlineFake(t)
	var svc *artwork.Service
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		svc = artwork.New(artwork.Options{
			MusicDir: d.MusicDir,
			Pool:     pool, Settings: settings.New(pool), Dir: t.TempDir(), Online: true, Log: log,
			Finder: &artwork.Finder{
				MB:     musicbrainz.New(musicbrainz.Options{BaseURL: fake.URL}),
				CAA:    artwork.NewCAA(fake.URL, "test"),
				Fanart: artwork.NewFanart("", "", "test"),
			},
		})
		d.Artwork = svc
	})
	loginAdmin(t, srv)
	ctx := context.Background()

	// Album 3 ("Sigur Rós") has a folder cover; give it a release group.
	var id int64
	if err := pool.QueryRow(ctx, `SELECT id FROM albums WHERE title = 'Album 3'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE albums SET release_group_mbid = $2, mbid = $3 WHERE id = $1`, id, testRG, relDirty); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("%s/api/albums/%d", srv.URL, id)

	// Settings: default is "clean"; values are validated.
	var st struct {
		Preference     string
		Fanart, Online bool
	}
	getJSON(t, srv.URL+"/api/settings/artwork", &st)
	if st.Preference != "clean" || st.Fanart || !st.Online {
		t.Errorf("settings: %+v", st)
	}
	if res := send(t, client, "PUT", srv.URL+"/api/settings/artwork", map[string]string{"preference": "bogus"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad preference: %d", res.StatusCode)
	}

	// Maximum cover size: default 0, validated, stored; preference stays.
	var capSet struct {
		Preference string
		MaxSize    int
	}
	getJSON(t, srv.URL+"/api/settings/artwork", &capSet)
	if capSet.MaxSize != 0 {
		t.Errorf("default max size: %+v", capSet)
	}
	for _, bad := range []map[string]any{{}, {"maxSize": 777}, {"maxSize": -1}} {
		if res := send(t, client, "PUT", srv.URL+"/api/settings/artwork", bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad settings %v: %d", bad, res.StatusCode)
		}
	}
	if res := send(t, client, "POST", srv.URL+"/api/artwork/shrink", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("shrink without a limit: %d", res.StatusCode)
	}
	msRes := send(t, client, "PUT", srv.URL+"/api/settings/artwork", map[string]any{"maxSize": 600})
	if err := jsonBody(msRes, &capSet); msRes.StatusCode != 200 || err != nil || capSet.MaxSize != 600 || capSet.Preference != "clean" {
		t.Errorf("set max size: %d %+v %v", msRes.StatusCode, capSet, err)
	}
	getJSON(t, srv.URL+"/api/settings/artwork", &capSet)
	if capSet.MaxSize != 600 {
		t.Errorf("max size not kept: %+v", capSet)
	}
	if res := send(t, client, "PUT", srv.URL+"/api/settings/artwork", map[string]any{"maxSize": 0}); res.StatusCode != 200 {
		t.Errorf("reset max size: %d", res.StatusCode)
	}

	// Candidates: without the logo first, then the local cover, then with it.
	var list struct {
		Mode       string
		Online     bool
		Candidates []struct {
			ID, Source, PreviewURL, ReleaseMbid, Country, Disambiguation string
			Clean                                                        *bool
			Current                                                      bool
			Width                                                        int
		}
	}
	getJSON(t, base+"/cover/candidates", &list)
	if list.Mode != "auto" || !list.Online || len(list.Candidates) != 3 {
		t.Fatalf("list: %+v", list)
	}
	c := list.Candidates
	if c[0].ReleaseMbid != relClean || c[0].Clean == nil || !*c[0].Clean || c[0].Source != "caa" || c[0].Country != "US" || c[0].Width != 16 || c[0].Current { // the real size, not the 1200 in the name
		t.Errorf("first: %+v", c[0])
	}
	if c[1].Source != "local" || !c[1].Current || c[1].Width != 600 {
		t.Errorf("local: %+v", c[1])
	}
	if c[2].ReleaseMbid != relDirty || c[2].Clean == nil || *c[2].Clean {
		t.Errorf("with logo: %+v", c[2])
	}
	// Previews come from this server.
	for _, cand := range c {
		res := get(t, srv.URL+cand.PreviewURL, nil)
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/") {
			t.Errorf("preview of %s: %d %s", cand.Source, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
	if res := get(t, base+"/cover/candidates/nope/preview", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown preview: %d", res.StatusCode)
	}

	// Albums start with revision 0 and the local cover.
	var album struct {
		HasCover bool
		CoverRev int
	}
	getJSON(t, base, &album)
	if !album.HasCover || album.CoverRev != 0 {
		t.Errorf("album before: %+v", album)
	}
	local := get(t, base+"/cover?v=0", nil)
	localETag := local.Header.Get("ETag")
	// With the revision it may be shown stale while it is checked.
	if local.StatusCode != 200 || local.Header.Get("Cache-Control") != "private, max-age=86400, stale-while-revalidate=31536000" {
		t.Errorf("local cover: %d %s", local.StatusCode, local.Header.Get("Cache-Control"))
	}
	for _, url := range []string{base + "/cover", base + "/cover/candidates/local/preview"} {
		if res := get(t, url, nil); res.StatusCode != 200 || res.Header.Get("Cache-Control") != "private, max-age=86400" {
			t.Errorf("unrevisioned %s: %d %s", url, res.StatusCode, res.Header.Get("Cache-Control"))
		}
	}

	// Pick the clean edition: the cover endpoint serves it, the revision changes.
	var pick struct {
		CoverRev int
		HasCover bool
	}
	res := send(t, client, "PUT", base+"/cover", map[string]string{"candidate": c[0].ID})
	if res.StatusCode != 200 {
		t.Fatalf("pick: %d", res.StatusCode)
	}
	if err := jsonBody(res, &pick); err != nil || pick.CoverRev != 1 || !pick.HasCover {
		t.Errorf("pick result: %+v %v", pick, err)
	}
	getJSON(t, base, &album)
	if album.CoverRev != 1 {
		t.Errorf("album after pick: %+v", album)
	}
	online := get(t, base+"/cover?v=1", nil)
	if online.StatusCode != 200 || online.Header.Get("Content-Type") != "image/png" || online.Header.Get("ETag") == localETag ||
		!strings.Contains(online.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("online cover: %d %s %v", online.StatusCode, online.Header.Get("Content-Type"), online.Header)
	}
	body, _ := io.ReadAll(online.Body)
	if !bytes.Equal(body, testPNG(200)) {
		t.Error("served image is not the clean edition")
	}
	if thumb := get(t, base+"/cover?size=128&v=1", nil); thumb.StatusCode != 200 || thumb.Header.Get("Content-Type") != "image/webp" {
		t.Errorf("thumbnail of online cover: %d %s", thumb.StatusCode, thumb.Header.Get("Content-Type"))
	}
	getJSON(t, base+"/cover/candidates", &list)
	if list.Mode != "manual" || !list.Candidates[0].Current || list.Candidates[1].Current {
		t.Errorf("list after pick: %+v", list)
	}

	// Local again, then automatic (preference "clean" picks the clean edition).
	res = send(t, client, "PUT", base+"/cover", map[string]string{"source": "local"})
	if res.StatusCode != 200 {
		t.Fatalf("local: %d", res.StatusCode)
	}
	if got := get(t, base+"/cover", nil); got.Header.Get("ETag") != localETag {
		t.Error("local cover not served after choosing it")
	}
	res = send(t, client, "PUT", base+"/cover", map[string]string{"source": "auto"})
	if res.StatusCode != 200 {
		t.Fatalf("auto: %d", res.StatusCode)
	}
	getJSON(t, base+"/cover/candidates", &list)
	if list.Mode != "auto" || !list.Candidates[0].Current {
		t.Errorf("list after auto: %+v", list)
	}
	for _, bad := range []map[string]string{{}, {"source": "weird"}} {
		if res := send(t, client, "PUT", base+"/cover", bad); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad body %v: %d", bad, res.StatusCode)
		}
	}
	if res := send(t, client, "PUT", base+"/cover", map[string]string{"candidate": "unknown"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown candidate: %d", res.StatusCode)
	}
	if res := send(t, client, "PUT", srv.URL+"/api/albums/99999/cover", map[string]string{"source": "auto"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown album: %d", res.StatusCode)
	}

	// Switching the preference to "local" drops the automatic choice again.
	res = send(t, client, "PUT", srv.URL+"/api/settings/artwork", map[string]string{"preference": "local"})
	if res.StatusCode != 200 {
		t.Fatalf("set preference: %d", res.StatusCode)
	}
	getJSON(t, srv.URL+"/api/settings/artwork", &st)
	if st.Preference != "local" {
		t.Errorf("preference: %+v", st)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var art *string
		if err := pool.QueryRow(ctx, `SELECT art_path FROM albums WHERE id = $1`, id).Scan(&art); err != nil {
			t.Fatal(err)
		}
		if art == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("automatic choice was not dropped")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The artwork job shows up in the metadata status.
	var ms struct {
		Artwork struct {
			Preference string
			Albums     struct{ Eligible, Online int }
		}
	}
	getJSON(t, srv.URL+"/api/metadata/status", &ms)
	if ms.Artwork.Preference != "local" || ms.Artwork.Albums.Eligible != 1 || ms.Artwork.Albums.Online != 0 {
		t.Errorf("status: %+v", ms)
	}
}

func jsonBody(res *http.Response, v any) error {
	return json.NewDecoder(res.Body).Decode(v)
}

func TestArtworkPermissions(t *testing.T) {
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Artwork = artwork.New(artwork.Options{MusicDir: d.MusicDir, Pool: pool, Settings: settings.New(pool), Online: false, Log: log,
			Finder: &artwork.Finder{MB: musicbrainz.New(musicbrainz.Options{}), CAA: artwork.NewCAA("", ""), Fanart: artwork.NewFanart("", "", "")}})
	})
	// Not signed in.
	anon := newClient(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/albums/1/cover/candidates"}, {"PUT", "/api/albums/1/cover"}, {"GET", "/api/settings/artwork"},
		{"PUT", "/api/settings/artwork"}, {"POST", "/api/artwork/run"}, {"GET", "/api/albums/1/cover/candidates/x/preview"},
	} {
		if res := send(t, anon, c.method, srv.URL+c.path, nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c.method, c.path, res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	admin := client
	if res := send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode != http.StatusCreated && res.StatusCode != 200 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	for _, c := range []struct{ method, path string }{
		{"PUT", "/api/albums/1/cover"}, {"GET", "/api/settings/artwork"}, {"PUT", "/api/settings/artwork"}, {"POST", "/api/artwork/run"},
	} {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]string{"source": "auto", "preference": "fill"}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as user: %d", c.method, c.path, res.StatusCode)
		}
	}
	// Candidates, their previews and retouch images are for admins (they can
	// trigger outbound fetches and show unaccepted proposals).
	for _, path := range []string{"/api/albums/1/cover/candidates", "/api/albums/1/cover/candidates/x/preview", "/api/albums/1/retouch/image"} {
		if res := send(t, anna, "GET", srv.URL+path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s as user: %d", path, res.StatusCode)
		}
	}
	// Online lookups are off: the job can't be started.
	if res := send(t, admin, "POST", srv.URL+"/api/artwork/run", nil); res.StatusCode != http.StatusConflict {
		t.Errorf("run while offline: %d", res.StatusCode)
	}
}

func TestArtworkCandidatesPerSource(t *testing.T) {
	// MusicBrainz and the Cover Art Archive are busy; Apple Music works.
	var fake *httptest.Server
	fake = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ws/2/release":
			http.Error(w, "busy", http.StatusServiceUnavailable)
		case strings.HasPrefix(r.URL.Path, "/release"):
			http.Error(w, "boom", http.StatusInternalServerError)
		case r.URL.Path == "/search":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = fmt.Fprintf(w, `{"resultCount":1,"results":[{"wrapperType":"collection","collectionType":"Album","collectionName":"Album 3",
			 "artistName":"Sigur Rós","artworkUrl100":"%s/img/apple/100x100bb.jpg","collectionExplicitness":"notExplicit","releaseDate":"2012-05-01T07:00:00Z"}]}`, fake.URL)
		case strings.HasPrefix(r.URL.Path, imgPrefix):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(testPNG(90))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fake.Close()
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Artwork = artwork.New(artwork.Options{
			MusicDir: d.MusicDir,
			Pool:     pool, Settings: settings.New(pool), Dir: t.TempDir(), Online: true, Log: log,
			Finder: &artwork.Finder{
				MB:     musicbrainz.New(musicbrainz.Options{BaseURL: fake.URL, Retries: 1, Backoff: time.Millisecond}),
				CAA:    artwork.NewCAA(fake.URL, "test"),
				Fanart: artwork.NewFanart("", "", "test"),
				Apple:  artwork.NewApple(fake.URL, "de", "test"),
			},
		})
	})
	loginAdmin(t, srv)
	ctx := context.Background()
	var id int64
	if err := pool.QueryRow(ctx, `SELECT id FROM albums WHERE title = 'Album 3'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE albums SET release_group_mbid = $2 WHERE id = $1`, id, testRG); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("%s/api/albums/%d/cover/candidates", srv.URL, id)

	type listJSON struct {
		Mode, Source, Reason string
		Online, Fanart       bool
		Apple, Available     bool
		Failed               []struct{ Source, Code string }
		Candidates           []struct {
			ID, Source, PreviewURL, Country string
			Clean                           *bool
		}
	}
	var l listJSON
	getJSON(t, base+"?source=local", &l)
	if l.Source != "local" || !l.Available || len(l.Candidates) != 1 || l.Candidates[0].ID != "local" || !l.Apple || l.Fanart {
		t.Errorf("local: %+v", l)
	}

	// The failing source answers with a code the web app can read.
	res := get(t, base+"?source=caa", nil)
	var e struct{ Error, Code string }
	if err := jsonBody(res, &e); err != nil || res.StatusCode != http.StatusServiceUnavailable || e.Code != "musicbrainz_busy" {
		t.Errorf("caa: %d %+v %v", res.StatusCode, e, err)
	}

	l = listJSON{}
	getJSON(t, base+"?source=apple", &l)
	if l.Source != "apple" || !l.Available || len(l.Candidates) != 1 || l.Candidates[0].Country != "DE" || !strings.HasPrefix(l.Candidates[0].ID, "apple-") {
		t.Fatalf("apple: %+v", l)
	}
	if pv := get(t, srv.URL+l.Candidates[0].PreviewURL, nil); pv.StatusCode != 200 || !strings.HasPrefix(pv.Header.Get("Content-Type"), "image/") {
		t.Errorf("apple preview: %d", pv.StatusCode)
	}

	l = listJSON{}
	getJSON(t, base+"?source=fanart", &l)
	if l.Available || l.Reason != "no_key" || len(l.Candidates) != 0 {
		t.Errorf("fanart: %+v", l)
	}
	if res := get(t, base+"?source=bogus", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bogus source: %d", res.StatusCode)
	}

	// Without ?source: what worked, plus the failed source.
	l = listJSON{}
	getJSON(t, base, &l)
	if len(l.Failed) != 1 || l.Failed[0].Source != "caa" || l.Failed[0].Code != "musicbrainz_busy" {
		t.Errorf("failed: %+v", l.Failed)
	}
	if len(l.Candidates) != 2 {
		t.Errorf("combined list: %+v", l.Candidates)
	}
}
