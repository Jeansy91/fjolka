package api

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/safehttp"
)

const deezerList = `{"id":4242,"title":"From Deezer","description":"d","public":true,"nb_tracks":3,"picture_xl":"https://cdn.example/p.jpg",
 "tracks":{"data":[
  {"id":1,"title":"Song 1","duration":1,"explicit_lyrics":false,"artist":{"name":"Artist 1"},"album":{"title":"Album 1"}},
  {"id":2,"title":"Song 9","duration":200,"explicit_lyrics":true,"artist":{"name":"Artist 9"},"album":{"title":"Album 9"}},
  {"id":3,"title":"Nothing","duration":200,"artist":{"name":"Nobody"},"album":{"title":"None"}}]}}`

const mbSong9 = `{"count":1,"recordings":[{"id":"bbbbbbbb-0000-4000-8000-000000000009","score":100,"title":"Song 9","length":200000,
 "artist-credit":[{"name":"Artist 9","artist":{"id":"aaaaaaaa-0000-4000-8000-000000000009","name":"Artist 9"}}],
 "releases":[{"id":"00000000-0000-4000-8000-000000000001","title":"Album 9","status":"Official","date":"2001-01-01",
  "release-group":{"id":"99999999-9999-4999-8999-999999999999","title":"Album 9","primary-type":"Album"}}]}]}`

func importServer(t *testing.T) (*httptest.Server, *playlistimport.Service, *pgxpool.Pool) {
	t.Helper()
	safehttp.AllowLoopback = true
	t.Cleanup(func() { safehttp.AllowLoopback = false })
	deezer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist/4242":
			_, _ = io.WriteString(w, deezerList)
		case "/search/playlist":
			_, _ = io.WriteString(w, `{"data":[{"id":4242,"title":"Christmas","public":true,"nb_tracks":3,"picture_medium":"https://cdn.example/m.jpg","user":{"id":77,"name":"Jane"}}],"total":1}`)
		case "/user/77":
			_, _ = io.WriteString(w, `{"id":77,"name":"Jane"}`)
		case "/user/77/playlists":
			_, _ = io.WriteString(w, `{"data":[{"id":4242,"title":"From Deezer","nb_tracks":3,"public":true}],"total":1}`)
		case "/user/77/tracks":
			_, _ = io.WriteString(w, `{"data":[{"id":1,"title":"Song 1","duration":1,"artist":{"name":"Artist 1"},"album":{"title":"Album 1"},"time_add":1700000000}],"total":1}`)
		case "/user/88":
			_, _ = io.WriteString(w, `{"id":88,"name":"Hidden"}`)
		case "/user/88/playlists", "/user/88/tracks":
			_, _ = io.WriteString(w, `{"error":{"type":"OAuthException","message":"permission","code":200}}`)
		case "/playlist/404":
			_, _ = io.WriteString(w, `{"error":{"type":"DataException","message":"no data","code":800}}`)
		case "/playlist/429":
			_, _ = io.WriteString(w, `{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(deezer.Close)
	mb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("query"), `"Song 9"`) {
			_, _ = io.WriteString(w, mbSong9)
			return
		}
		_, _ = io.WriteString(w, `{"count":0,"recordings":[]}`)
	}))
	t.Cleanup(mb.Close)
	var svc *playlistimport.Service
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		svc = playlistimport.New(playlistimport.Options{
			Pool: pool, Playlists: d.Playlists, MB: musicbrainz.New(musicbrainz.Options{BaseURL: mb.URL}), Online: true, Log: log,
			Registry: playlistimport.DefaultRegistry(playlistimport.ProviderOptions{DeezerURL: deezer.URL}), DeepEvery: -1,
		})
		d.PlaylistImport = svc
	})
	return srv, svc, pool
}

type jsonObj = map[string]any

func decodeObj(t *testing.T, res *http.Response) jsonObj {
	t.Helper()
	var v jsonObj
	decodeBody(t, res, &v)
	return v
}

func upload(t *testing.T, url, filename, content string, fields map[string]string) *http.Response {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	if filename != "" {
		fw, _ := mw.CreateFormFile("file", filename)
		_, _ = io.WriteString(fw, content)
	}
	_ = mw.Close()
	req, _ := http.NewRequest("POST", url, &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestPlaylistImportAPI(t *testing.T) {
	srv, svc, pool := importServer(t)
	anon := newClient(t)
	for _, c := range [][2]string{
		{"GET", "/api/playlist-import/providers"}, {"POST", "/api/playlist-import/preview"}, {"GET", "/api/playlist-import"}, {"POST", "/api/playlist-import"},
		{"GET", "/api/playlist-import/1"}, {"PATCH", "/api/playlist-import/1"}, {"DELETE", "/api/playlist-import/1"}, {"POST", "/api/playlist-import/1/sync"}, {"POST", "/api/playlist-import/1/search"},
		{"GET", "/api/playlists/1/import"}, {"GET", "/api/playlist-import/gaps/1"},
		{"GET", "/api/playlist-import/gaps/1/0/candidates"}, {"PUT", "/api/playlist-import/gaps/1/0"},
	} {
		if res := send(t, anon, c[0], srv.URL+c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	base := srv.URL + "/api/playlist-import"

	// Providers.
	var prov struct {
		Items []struct {
			ID, Name, Example string
			File              bool
		} `json:"items"`
		CanFetch bool `json:"canFetch"`
		Online   bool `json:"online"`
	}
	getJSON(t, base+"/providers", &prov)
	var ids []string
	for _, p := range prov.Items {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "spotify,deezer,ytmusic,file" || prov.CanFetch || !prov.Online || prov.Items[0].Example == "" || !prov.Items[3].File {
		t.Errorf("providers %+v", prov)
	}

	// Preview reads without importing.
	res := send(t, client, "POST", base+"/preview", jsonObj{"url": "https://www.deezer.com/en/playlist/4242"})
	pv := decodeObj(t, res)
	if res.StatusCode != 200 || pv["provider"] != "deezer" || pv["providerName"] != "Deezer" || pv["name"] != "From Deezer" || pv["trackCount"] != 3.0 || pv["truncated"] != false {
		t.Errorf("preview %d %v", res.StatusCode, pv)
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM playlist_imports`).Scan(&n); err != nil || n != 0 {
		t.Errorf("preview imported something: %d", n)
	}

	// Errors have codes.
	for _, c := range []struct {
		url    string
		status int
		code   string
	}{
		{"https://example.org/whatever", 400, "unsupported_url"},
		{"", 400, "unsupported_url"},
		{"https://www.deezer.com/playlist/404", 404, "playlist_not_found"},
		{"https://www.deezer.com/playlist/429", 429, "rate_limited"},
		{"https://www.deezer.com/playlist/500", 502, "provider_unreachable"},
	} {
		res := send(t, client, "POST", base, jsonObj{"url": c.url})
		body := decodeObj(t, res)
		if res.StatusCode != c.status || body["code"] != c.code || body["error"] == "" {
			t.Errorf("%q: %d %v", c.url, res.StatusCode, body)
		}
	}

	// Import: the playlist exists at once, with what the library has.
	res = send(t, client, "POST", base, jsonObj{"url": "https://www.deezer.com/en/playlist/4242?utm=x", "name": "Mein Import", "sync": true, "fetch_missing": true})
	created := decodeObj(t, res)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d %v", res.StatusCode, created)
	}
	imp := created["import"].(jsonObj)
	pid := int64(created["playlistId"].(float64))
	counts := imp["counts"].(jsonObj)
	if imp["provider"] != "deezer" || imp["sync"] != true || imp["fetchMissing"] != true || imp["total"] != 3.0 || counts["matched"] != 1.0 || counts["pending"] != 2.0 ||
		imp["working"] != true || imp["canFetch"] != false || imp["sourceName"] != "From Deezer" || imp["sourceUrl"] != "https://www.deezer.com/playlist/4242" {
		t.Errorf("import %v", imp)
	}
	if got := listed(t, fmt.Sprintf("%s/api/playlists/%d", srv.URL, pid)); len(got) != 1 {
		t.Errorf("playlist songs %v", got)
	}
	importID := int64(imp["id"].(float64))

	// The background job looks up the rest.
	for i := 0; i < 5; i++ {
		svc.RunOnce(context.Background())
	}
	var detail struct {
		Name   string `json:"name"`
		Import *struct {
			ID           int64          `json:"id"`
			Provider     string         `json:"provider"`
			SourceURL    string         `json:"sourceUrl"`
			Sync         bool           `json:"sync"`
			Counts       map[string]int `json:"counts"`
			Working      bool           `json:"working"`
			MissingAlbum int            `json:"missingAlbums"`
		} `json:"import"`
	}
	getJSON(t, fmt.Sprintf("%s/api/playlists/%d", srv.URL, pid), &detail)
	if detail.Name != "Mein Import" || detail.Import == nil || detail.Import.ID != importID || detail.Import.Provider != "deezer" || !detail.Import.Sync ||
		detail.Import.Counts["matched"] != 1 || detail.Import.Counts["missing"] != 1 || detail.Import.Counts["notFound"] != 1 || detail.Import.Working || detail.Import.MissingAlbum != 1 {
		t.Errorf("playlist detail %+v", detail.Import)
	}
	var viaPlaylist jsonObj
	getJSON(t, fmt.Sprintf("%s/api/playlists/%d/import", srv.URL, pid), &viaPlaylist)
	if viaPlaylist["id"] != float64(importID) {
		t.Errorf("import of a playlist %v", viaPlaylist)
	}
	var plain struct {
		Import *jsonObj `json:"import"`
	}
	srvPlain := send(t, client, "POST", srv.URL+"/api/playlists", jsonObj{"name": "Plain"})
	var plainList jsonObj
	decodeBody(t, srvPlain, &plainList)
	getJSON(t, fmt.Sprintf("%s/api/playlists/%d", srv.URL, int64(plainList["id"].(float64))), &plain)
	if plain.Import != nil {
		t.Errorf("a playlist that was not imported has an import: %v", *plain.Import)
	}
	if res := get(t, fmt.Sprintf("%s/api/playlists/%d/import", srv.URL, int64(plainList["id"].(float64))), nil); res.StatusCode != 404 {
		t.Errorf("import of a plain playlist: %d", res.StatusCode)
	}

	// The list with the state of every song.
	var page struct {
		Import jsonObj `json:"import"`
		Tracks struct {
			Items []struct {
				Position     int      `json:"position"`
				Title        string   `json:"title"`
				Artists      []string `json:"artists"`
				Status       string   `json:"status"`
				SongID       *int64   `json:"songId"`
				ReleaseGroup *struct {
					MBID, Title, Artist, Type string
				} `json:"releaseGroup"`
			} `json:"items"`
			Total int `json:"total"`
		} `json:"tracks"`
	}
	getJSON(t, fmt.Sprintf("%s/%d", base, importID), &page)
	if page.Tracks.Total != 3 || len(page.Tracks.Items) != 3 || page.Tracks.Items[0].Status != "matched" || page.Tracks.Items[0].SongID == nil ||
		page.Tracks.Items[1].Status != "missing" || page.Tracks.Items[1].ReleaseGroup == nil || page.Tracks.Items[1].ReleaseGroup.MBID != "99999999-9999-4999-8999-999999999999" ||
		page.Tracks.Items[1].ReleaseGroup.Title != "Album 9" || page.Tracks.Items[1].ReleaseGroup.Type != "Album" || page.Tracks.Items[2].Status != "not_found" || page.Tracks.Items[2].ReleaseGroup != nil {
		t.Errorf("tracks %+v", page.Tracks)
	}
	getJSON(t, fmt.Sprintf("%s/%d?status=missing&limit=1&offset=0", base, importID), &page)
	if page.Tracks.Total != 1 || len(page.Tracks.Items) != 1 || page.Tracks.Items[0].Title != "Song 9" {
		t.Errorf("filtered %+v", page.Tracks)
	}
	getJSON(t, fmt.Sprintf("%s/%d?status=missing,not_found", base, importID), &page)
	if page.Tracks.Total != 2 || len(page.Tracks.Items) != 2 || page.Tracks.Items[1].Status != "not_found" {
		t.Errorf("several states %+v", page.Tracks)
	}
	if res := get(t, fmt.Sprintf("%s/%d?status=bogus", base, importID), nil); res.StatusCode != 400 {
		t.Errorf("bad status: %d", res.StatusCode)
	}
	if res := get(t, base+"/99999", nil); res.StatusCode != 404 {
		t.Errorf("unknown import: %d", res.StatusCode)
	}
	if res := get(t, base+"/abc", nil); res.StatusCode != 400 {
		t.Errorf("bad id: %d", res.StatusCode)
	}
	var gaps struct {
		Items []struct {
			Position     int      `json:"position"`
			Title        string   `json:"title"`
			Status       string   `json:"status"`
			State        string   `json:"state"`
			AfterSong    *int64   `json:"afterSong"`
			BeforeSong   *int64   `json:"beforeSong"`
			ReleaseGroup *jsonObj `json:"releaseGroup"`
		} `json:"items"`
		Total int `json:"total"`
	}
	getJSON(t, fmt.Sprintf("%s/gaps/%d", base, importID), &gaps)
	if gaps.Total != 2 || len(gaps.Items) != 2 || gaps.Items[0].Title != "Song 9" || gaps.Items[0].State != "missing" || gaps.Items[0].AfterSong == nil ||
		gaps.Items[0].BeforeSong != nil || gaps.Items[0].ReleaseGroup == nil || gaps.Items[1].State != "not_found" {
		t.Errorf("gaps %+v", gaps)
	}
	if res := get(t, base+"/gaps/99999", nil); res.StatusCode != 404 {
		t.Errorf("gaps of an unknown import: %d", res.StatusCode)
	}
	// The manual search of a gap.
	row := fmt.Sprintf("%s/gaps/%d/%d", base, importID, gaps.Items[0].Position)
	var cands struct {
		Query   string    `json:"query"`
		Library []jsonObj `json:"library"`
		MB      []jsonObj `json:"musicbrainz"`
	}
	getJSON(t, row+"/candidates?q=Song", &cands)
	if cands.Query != "Song" || cands.Library == nil || cands.MB == nil {
		t.Errorf("candidates %+v", cands)
	}
	if res := get(t, fmt.Sprintf("%s/gaps/99999/0/candidates", base), nil); res.StatusCode != 404 {
		t.Errorf("candidates of an unknown import: %d", res.StatusCode)
	}
	if res := get(t, fmt.Sprintf("%s/gaps/%d/-1/candidates", base, importID), nil); res.StatusCode != 400 {
		t.Errorf("candidates, bad position: %d", res.StatusCode)
	}
	for body, want := range map[string]int{
		`{}`: 400, `{"songId": 99999999}`: 404, `{"songId": 1, "recordingMbid": "x"}`: 400,
		`{"recordingMbid": "x", "releaseGroupMbid": "y"}`: 400,
	} {
		req, _ := http.NewRequest("PUT", row, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("PUT %s: %d, want %d", body, res.StatusCode, want)
		}
	}
	var list struct {
		Items []jsonObj `json:"items"`
	}
	getJSON(t, base, &list)
	if len(list.Items) != 1 {
		t.Errorf("list %v", list)
	}

	// Switches, and "match now".
	res = send(t, client, "PATCH", fmt.Sprintf("%s/%d", base, importID), jsonObj{"sync": false, "fetchMissing": false})
	upd := decodeObj(t, res)
	if res.StatusCode != 200 || upd["sync"] != false || upd["fetchMissing"] != false {
		t.Errorf("patch %d %v", res.StatusCode, upd)
	}
	res = send(t, client, "POST", fmt.Sprintf("%s/%d/sync", base, importID), nil)
	if body := decodeObj(t, res); res.StatusCode != 202 || body["working"] != true {
		t.Errorf("sync %d %v", res.StatusCode, body)
	}
	svc.RunOnce(context.Background())
	getJSON(t, fmt.Sprintf("%s/%d", base, importID), &page)
	if page.Import["working"] != false || page.Import["lastError"] != "" || page.Import["lastSyncedAt"] == nil {
		t.Errorf("after sync %v", page.Import)
	}

	// Searching again for what is missing; somebody else's import is not there.
	res = send(t, client, "POST", fmt.Sprintf("%s/%d/search", base, importID), nil)
	if body := decodeObj(t, res); res.StatusCode != 202 || body["id"] != float64(importID) || body["working"] != true {
		t.Errorf("search again %d %v", res.StatusCode, body)
	}
	var foreign int64
	if err := pool.QueryRow(context.Background(), `
		WITH u AS (INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('other', 'other', 'Other', 'x', 'user') RETURNING id)
		INSERT INTO playlist_imports (user_id, provider, like_songs) SELECT id, 'deezer', true FROM u RETURNING id`).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if res := send(t, client, "POST", fmt.Sprintf("%s/%d/search", base, foreign), nil); res.StatusCode != 404 {
		t.Errorf("search again in somebody else's import: %d", res.StatusCode)
	}

	// A CSV upload.
	res = upload(t, base, "Liste.csv", "Track Name,Artist Name(s),Duration (ms)\nSong 2,Artist 2,1000\nSong Z,Nobody,1000\n", map[string]string{"sync": "true"})
	created = decodeObj(t, res)
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %v", res.StatusCode, created)
	}
	fileImp := created["import"].(jsonObj)
	if fileImp["provider"] != "file" || fileImp["sourceName"] != "Liste" || fileImp["sync"] != false || fileImp["total"] != 2.0 || fileImp["fetchMissing"] != true {
		t.Errorf("file import %v", fileImp)
	}
	fileID := int64(fileImp["id"].(float64))
	for _, c := range []struct {
		name, file, content string
		status              int
		code                string
	}{
		{"no file", "", "", 400, "invalid_file"},
		{"not a playlist", "x.csv", "a,b\n1,2\n", 400, "invalid_file"},
		{"too large", "big.csv", "Title,Artist\n" + strings.Repeat("x", 3<<20), 413, "file_too_large"},
		{"only videos", "t.csv", "Video ID,Playlist Video Creation Timestamp\nabc,2020\n", 400, "invalid_file"},
	} {
		res := upload(t, base, c.file, c.content, nil)
		body := decodeObj(t, res)
		if res.StatusCode != c.status || body["code"] != c.code {
			t.Errorf("%s: %d %v", c.name, res.StatusCode, body)
		}
	}
	res = send(t, client, "PATCH", fmt.Sprintf("%s/%d", base, fileID), jsonObj{"sync": true})
	if body := decodeObj(t, res); res.StatusCode != 400 || body["code"] != "sync_unsupported" {
		t.Errorf("sync on a file: %d %v", res.StatusCode, body)
	}
	res = send(t, client, "POST", fmt.Sprintf("%s/%d/sync", base, fileID), nil)
	if body := decodeObj(t, res); res.StatusCode != 400 || body["code"] != "sync_unsupported" {
		t.Errorf("sync of a file: %d %v", res.StatusCode, body)
	}

	// Forget the source: the playlist stays.
	if res := send(t, client, "DELETE", fmt.Sprintf("%s/%d", base, fileID), nil); res.StatusCode != 204 {
		t.Errorf("detach: %d", res.StatusCode)
	}
	if res := get(t, fmt.Sprintf("%s/%d", base, fileID), nil); res.StatusCode != 404 {
		t.Errorf("detached import: %d", res.StatusCode)
	}
	// Deleting the playlist deletes the import.
	if res := send(t, client, "DELETE", fmt.Sprintf("%s/api/playlists/%d", srv.URL, pid), nil); res.StatusCode != 204 {
		t.Errorf("delete playlist: %d", res.StatusCode)
	}
	if res := get(t, fmt.Sprintf("%s/%d", base, importID), nil); res.StatusCode != 404 {
		t.Errorf("import of a deleted playlist: %d", res.StatusCode)
	}
}

func TestPlaylistImportRoutesAreOffWithoutService(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, p := range []string{"/api/playlist-import/providers", "/api/playlist-import", "/api/playlists/1/import"} {
		if res := get(t, srv.URL+p, nil); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
}

func TestPlaylistImportLibraryAPI(t *testing.T) {
	srv, _, pool := importServer(t)
	anon := newClient(t)
	for _, c := range [][2]string{{"GET", "/api/playlist-import/library/deezer"}, {"PUT", "/api/playlist-import/library/deezer"}, {"DELETE", "/api/playlist-import/library/deezer"}, {"POST", "/api/playlist-import/library/ytmusic/upload"}} {
		if res := send(t, anon, c[0], srv.URL+c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	base := srv.URL + "/api/playlist-import"
	var prov struct {
		Items []struct{ ID, Library string } `json:"items"`
	}
	getJSON(t, base+"/providers", &prov)
	modes := map[string]string{}
	for _, p := range prov.Items {
		modes[p.ID] = p.Library
	}
	if modes["spotify"] != "account" || modes["deezer"] != "profile" || modes["ytmusic"] != "archive" || modes["file"] != "" {
		t.Errorf("modes %v", modes)
	}
	// Nothing remembered yet.
	lib := jsonObj{}
	getJSON(t, base+"/library/deezer", &lib)
	if lib["connected"] != false || lib["mode"] != "profile" || len(lib["sources"].([]any)) != 0 {
		t.Errorf("empty library %v", lib)
	}
	// A private profile: a clear code.
	res := send(t, client, "PUT", base+"/library/deezer", jsonObj{"link": "https://www.deezer.com/de/profile/88"})
	if e := decodeObj(t, res); res.StatusCode != 403 || e["code"] != "profile_private" {
		t.Errorf("private: %d %v", res.StatusCode, e)
	}
	res = send(t, client, "PUT", base+"/library/deezer", jsonObj{"link": "https://example.org/profile/77"})
	if e := decodeObj(t, res); res.StatusCode != 400 || e["code"] != "unsupported_url" {
		t.Errorf("foreign link: %d %v", res.StatusCode, e)
	}
	res = send(t, client, "PUT", base+"/library/deezer", jsonObj{"link": "https://www.deezer.com/de/profile/77"})
	lib = decodeObj(t, res)
	srcs, _ := lib["sources"].([]any)
	if res.StatusCode != 200 || lib["account"] != "Jane" || lib["connected"] != true || len(srcs) != 2 {
		t.Fatalf("profile: %d %v", res.StatusCode, lib)
	}
	fav := srcs[0].(jsonObj)
	if fav["kind"] != "favorites" || fav["ref"] != "user:77:favorites" || fav["imported"] != false {
		t.Errorf("favorites %v", fav)
	}
	// Likes only: no playlist.
	res = send(t, client, "POST", base, jsonObj{"provider": "deezer", "ref": "user:77:favorites", "likeSongs": true, "alsoPlaylist": false, "sync": true})
	made := decodeObj(t, res)
	imp, _ := made["import"].(jsonObj)
	if res.StatusCode != 201 || made["playlistId"] != 0.0 || imp["likeSongs"] != true || imp["favorites"] != true || imp["sync"] != true {
		t.Fatalf("likes import: %d %v", res.StatusCode, made)
	}
	var playlists int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM playlists`).Scan(&playlists); err != nil || playlists != 0 {
		t.Errorf("playlists %d %v", playlists, err)
	}
	// It is listed, can be read, and marked in the library.
	var list struct {
		Items []jsonObj `json:"items"`
	}
	getJSON(t, base, &list)
	if len(list.Items) != 1 || list.Items[0]["playlistId"] != 0.0 {
		t.Errorf("list %v", list)
	}
	getJSON(t, base+"/library/deezer", &lib)
	if first := lib["sources"].([]any)[0].(jsonObj); first["imported"] != true || first["importId"] != imp["id"] {
		t.Errorf("imported mark %v", first)
	}
	if res = send(t, client, "POST", fmt.Sprintf("%s/%v/sync", base, imp["id"]), nil); res.StatusCode != 202 {
		t.Errorf("sync: %d", res.StatusCode)
	}
	if res = send(t, client, "DELETE", base+"/library/deezer", nil); res.StatusCode != 204 {
		t.Errorf("forget: %d", res.StatusCode)
	}
	if res = send(t, client, "GET", base+"/library/nonsense", nil); res.StatusCode != 400 {
		t.Errorf("unknown provider: %d", res.StatusCode)
	}

	// The Takeout upload.
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("Takeout/YouTube and YouTube Music/playlists/Liked music-videos.csv")
	_, _ = io.WriteString(w, "Video ID,Playlist Video Creation Timestamp\naaaaaaaaaa1,2024-01-02T10:00:00+00:00\n")
	_ = zw.Close()
	res = upload(t, base+"/library/ytmusic/upload", "takeout.zip", zb.String(), nil)
	lib = decodeObj(t, res)
	srcs, _ = lib["sources"].([]any)
	if res.StatusCode != 200 || lib["mode"] != "archive" || len(srcs) != 1 || srcs[0].(jsonObj)["kind"] != "favorites" || srcs[0].(jsonObj)["trackCount"] != 1.0 {
		t.Fatalf("upload: %d %v", res.StatusCode, lib)
	}
	res = upload(t, base+"/library/ytmusic/upload", "nothing.csv", "a,b\n1,2\n", nil)
	if e := decodeObj(t, res); res.StatusCode != 400 || e["code"] != "invalid_file" {
		t.Errorf("useless upload: %d %v", res.StatusCode, e)
	}
	if res = upload(t, base+"/library/ytmusic/upload", "", "", nil); res.StatusCode != 400 {
		t.Errorf("no file: %d", res.StatusCode)
	}
	if res = upload(t, base+"/library/deezer/upload", "x.csv", "a", nil); res.StatusCode != 400 {
		t.Errorf("upload to a provider without archives: %d", res.StatusCode)
	}
}

func TestPlaylistImportSearchAPI(t *testing.T) {
	srv, _, _ := importServer(t)
	base := srv.URL + "/api/playlist-import"
	if res := send(t, newClient(t), "GET", base+"/search/deezer?q=x", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	loginAdmin(t, srv)
	var prov struct {
		Items []struct{ ID, Search string } `json:"items"`
	}
	getJSON(t, base+"/providers", &prov)
	states := map[string]string{}
	for _, p := range prov.Items {
		states[p.ID] = p.Search
	}
	// No Spotify accounts on this server: it can't be searched.
	if states["deezer"] != "ready" || states["ytmusic"] != "ready" || states["spotify"] != "" || states["file"] != "" {
		t.Errorf("search states %v", states)
	}
	var found struct {
		Items []jsonObj `json:"items"`
	}
	getJSON(t, base+"/search/deezer?q=christmas", &found)
	want := jsonObj{"provider": "deezer", "providerName": "Deezer", "ref": "4242", "name": "Christmas", "owner": "Jane",
		"imageUrl": "https://cdn.example/m.jpg", "url": "https://www.deezer.com/playlist/4242", "trackCount": 3.0, "playlistId": 0.0}
	if len(found.Items) != 1 || !reflect.DeepEqual(found.Items[0], want) {
		t.Fatalf("%v", found.Items)
	}
	// The link of a result can be imported, and is then marked.
	res := send(t, client, "POST", base, jsonObj{"url": want["url"]})
	made := decodeObj(t, res)
	if res.StatusCode != 201 {
		t.Fatalf("import: %d %v", res.StatusCode, made)
	}
	getJSON(t, base+"/search/deezer?q=christmas", &found)
	if found.Items[0]["playlistId"] != made["playlistId"] {
		t.Errorf("mark %v", found.Items[0])
	}
	getJSON(t, base+"/search/deezer?q=%20", &found)
	if found.Items == nil || len(found.Items) != 0 {
		t.Errorf("blank: %v", found.Items)
	}
	for _, c := range []struct {
		path   string
		status int
		code   string
	}{
		{"/search/nonsense?q=x", 404, "search_unsupported"},
		{"/search/file?q=x", 404, "search_unsupported"},
		{"/search/spotify?q=x", 404, "search_unsupported"},
		{"/search/deezer?q=" + strings.Repeat("a", 201), 400, ""},
	} {
		res := get(t, base+c.path, nil)
		body := decodeObj(t, res)
		if res.StatusCode != c.status || (c.code != "" && body["code"] != c.code) {
			t.Errorf("%s: %d %v", c.path, res.StatusCode, body)
		}
	}
}
