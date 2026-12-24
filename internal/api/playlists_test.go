package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/playlists"
)

type playlistItems struct {
	Items []playlists.Playlist `json:"items"`
}

func decodeBody(t *testing.T, res *http.Response, v any) {
	t.Helper()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func trackIDsOf(t *testing.T, pool *pgxpool.Pool, n int) []int64 {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT id FROM tracks ORDER BY id LIMIT $1`, n)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func listed(t *testing.T, url string) []int64 {
	t.Helper()
	var d struct {
		Tracks []library.Track `json:"tracks"`
	}
	getJSON(t, url, &d)
	var ids []int64
	for _, tr := range d.Tracks {
		ids = append(ids, tr.ID)
	}
	return ids
}

func TestPlaylistsCRUDAndPositions(t *testing.T) {
	srv, pool := setup(t)
	anon := newClient(t)
	for _, c := range [][2]string{{"GET", "/api/playlists"}, {"POST", "/api/playlists"}, {"GET", "/api/playlists/1"}, {"GET", "/api/playlists/1/suggestions"}} {
		if res := send(t, anon, c[0], srv.URL+c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	ids := trackIDsOf(t, pool, 5)
	base := srv.URL + "/api/playlists"

	var l playlistItems
	getJSON(t, base, &l)
	if l.Items == nil || len(l.Items) != 0 {
		t.Errorf("fresh: %+v", l)
	}

	// Validation.
	for _, body := range []map[string]any{
		{"name": "  "}, {"name": strings.Repeat("x", 201)}, {"name": "x", "trackIds": []int64{999999}},
	} {
		if res := send(t, client, "POST", base, body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("create %v: %d", body, res.StatusCode)
		}
	}

	// Create with two songs.
	res := send(t, client, "POST", base, map[string]any{"name": " Road trip ", "trackIds": ids[:2]})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", res.StatusCode)
	}
	var p playlists.Playlist
	decodeBody(t, res, &p)
	if p.Name != "Road trip" || p.SongCount != 2 || !p.Blend || p.Public || !p.Own || p.DurationMS <= 0 || p.Owner != "jens" {
		t.Fatalf("created: %+v", p)
	}
	one := fmt.Sprintf("%s/%d", base, p.ID)

	// Append, insert in the middle, insert with a position past the end.
	if res := send(t, client, "POST", one+"/tracks", map[string]any{"trackIds": ids[2:3]}); res.StatusCode != 200 {
		t.Fatalf("append: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", one+"/tracks", map[string]any{"trackIds": ids[3:4], "position": 1}); res.StatusCode != 200 {
		t.Fatalf("insert: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", one+"/tracks", map[string]any{"trackIds": ids[4:5], "position": 99}); res.StatusCode != 200 {
		t.Fatalf("insert past the end: %d", res.StatusCode)
	}
	want := []int64{ids[0], ids[3], ids[1], ids[2], ids[4]}
	if got := listed(t, one); !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	// The same song twice is fine.
	if res := send(t, client, "POST", one+"/tracks", map[string]any{"trackIds": ids[:1], "position": 0}); res.StatusCode != 200 {
		t.Fatalf("duplicate: %d", res.StatusCode)
	}
	for _, body := range []map[string]any{{"trackIds": []int64{}}, {"trackIds": []int64{999999}}, {"trackIds": ids[:1], "position": -1}} {
		if res := send(t, client, "POST", one+"/tracks", body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("add %v: %d", body, res.StatusCode)
		}
	}

	// Remove: positions stay gap-free; a stale index is a conflict.
	if res := send(t, client, "DELETE", one+"/tracks/0?trackId="+fmt.Sprint(ids[1]), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("stale remove: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", one+"/tracks/0?trackId="+fmt.Sprint(ids[0]), nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("remove: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", one+"/tracks/2", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("remove 2: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", one+"/tracks/50", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("remove past the end: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", one+"/tracks/x", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("remove x: %d", res.StatusCode)
	}
	want = []int64{ids[0], ids[3], ids[2], ids[4]}
	if got := listed(t, one); !slices.Equal(got, want) {
		t.Errorf("after removing %v, want %v", got, want)
	}
	var pos []int
	rows, _ := pool.Query(context.Background(), `SELECT position FROM playlist_tracks WHERE playlist_id = $1 ORDER BY position`, p.ID)
	for rows.Next() {
		var x int
		_ = rows.Scan(&x)
		pos = append(pos, x)
	}
	rows.Close()
	if !slices.Equal(pos, []int{0, 1, 2, 3}) {
		t.Errorf("positions %v", pos)
	}

	// Patch.
	res = send(t, client, "PATCH", one, map[string]any{"name": "Roadtrip", "comment": "for the car", "blend": false, "public": true})
	if res.StatusCode != 200 {
		t.Fatalf("patch: %d", res.StatusCode)
	}
	decodeBody(t, res, &p)
	if p.Name != "Roadtrip" || p.Comment != "for the car" || p.Blend || !p.Public || p.SongCount != 4 {
		t.Errorf("patched: %+v", p)
	}
	if res := send(t, client, "PATCH", one, map[string]any{"name": ""}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("empty name: %d", res.StatusCode)
	}
	if res := send(t, client, "PATCH", one, map[string]any{"comment": strings.Repeat("x", 2001)}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("long comment: %d", res.StatusCode)
	}
	// A patch without fields changes nothing.
	send(t, client, "PATCH", one, map[string]any{})
	getJSON(t, base, &l)
	if len(l.Items) != 1 || l.Items[0].Name != "Roadtrip" || l.Items[0].SongCount != 4 || len(l.Items[0].Albums) == 0 {
		t.Errorf("list: %+v", l.Items)
	}

	// The playlist follows the library: a song that is gone leaves it.
	if _, err := pool.Exec(context.Background(), `DELETE FROM tracks WHERE id = $1`, ids[4]); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, one); len(got) != 3 {
		t.Errorf("after deleting a song: %v", got)
	}

	// Delete.
	if res := send(t, client, "DELETE", one, nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", res.StatusCode)
	}
	if res := get(t, one, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleted: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", one, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("delete twice: %d", res.StatusCode)
	}
	if res := get(t, base+"/x", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d", res.StatusCode)
	}
}

func TestPlaylistsOwnership(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	ids := trackIDsOf(t, pool, 2)
	base := srv.URL + "/api/playlists"
	mk := func(name string) int64 {
		var p playlists.Playlist
		decodeBody(t, send(t, client, "POST", base, map[string]any{"name": name, "trackIds": ids}), &p)
		return p.ID
	}
	private, public := mk("Private"), mk("Shared")
	send(t, client, "PATCH", fmt.Sprintf("%s/%d", base, public), map[string]any{"public": true})

	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	main := client
	client = newClient(t)
	defer func() { client = main }()
	send(t, client, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})

	var l playlistItems
	getJSON(t, base, &l)
	if len(l.Items) != 0 {
		t.Errorf("anna lists %d playlists", len(l.Items))
	}
	// The shared list has the public playlist of the other person only.
	getJSON(t, base+"/shared", &l)
	if len(l.Items) != 1 || l.Items[0].ID != public || l.Items[0].Own || l.Items[0].Owner != "jens" || !l.Items[0].Public {
		t.Errorf("anna's shared list: %+v", l.Items)
	}
	// A private playlist doesn't exist for others, a public one can be read.
	priv, pub := fmt.Sprintf("%s/%d", base, private), fmt.Sprintf("%s/%d", base, public)
	for _, u := range []string{priv, priv + "/suggestions"} {
		if res := get(t, u, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d", u, res.StatusCode)
		}
	}
	var d struct {
		playlists.Playlist
		Tracks []library.Track `json:"tracks"`
	}
	getJSON(t, pub, &d)
	if d.Own || d.Owner != "jens" || len(d.Tracks) != 2 {
		t.Errorf("public playlist: %+v", d)
	}
	// Writes: 404 for private ones, 403 for public ones.
	for _, c := range []struct {
		method, url string
		body        any
		want        int
	}{
		{"PATCH", priv, map[string]any{"name": "x"}, 404},
		{"DELETE", priv, nil, 404},
		{"POST", priv + "/tracks", map[string]any{"trackIds": ids[:1]}, 404},
		{"DELETE", priv + "/tracks/0", nil, 404},
		{"PATCH", pub, map[string]any{"name": "x"}, 403},
		{"DELETE", pub, nil, 403},
		{"POST", pub + "/tracks", map[string]any{"trackIds": ids[:1]}, 403},
		{"DELETE", pub + "/tracks/0", nil, 403},
	} {
		if res := send(t, client, c.method, c.url, c.body); res.StatusCode != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.url, res.StatusCode, c.want)
		}
	}
	// The patch is validated before the playlist is looked up, and a private
	// playlist of somebody else reads like one that doesn't exist.
	if res := send(t, client, "PATCH", priv, map[string]any{"name": ""}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("empty name on a foreign playlist: %d", res.StatusCode)
	}
	for _, u := range []string{priv, base + "/999999"} {
		var e struct {
			Error string `json:"error"`
		}
		res := send(t, client, "DELETE", u, nil)
		decodeBody(t, res, &e)
		if res.StatusCode != http.StatusNotFound || e.Error != "not found" {
			t.Errorf("DELETE %s: %d %q", u, res.StatusCode, e.Error)
		}
	}
	client = main
	// The owner doesn't see their own playlists in the shared list, and
	// toggling public takes the playlist out of it.
	getJSON(t, base+"/shared", &l)
	if len(l.Items) != 0 {
		t.Errorf("jens's shared list: %+v", l.Items)
	}
	if res := send(t, client, "PATCH", pub, map[string]any{"public": false}); res.StatusCode != http.StatusOK {
		t.Fatalf("unshare: %d", res.StatusCode)
	}
	client = newClient(t)
	send(t, client, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	getJSON(t, base+"/shared", &l)
	if len(l.Items) != 0 {
		t.Errorf("anna's shared list after unsharing: %+v", l.Items)
	}
	client = main
	send(t, client, "PATCH", pub, map[string]any{"public": true})
	getJSON(t, pub, &d)
	if d.Name != "Shared" || len(d.Tracks) != 2 {
		t.Errorf("the owner's playlist changed: %+v", d)
	}
}

func TestPlaylistBlendSetting(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	var me struct {
		PlaylistBlend int `json:"playlistBlend"`
	}
	getJSON(t, srv.URL+"/api/me", &me)
	if me.PlaylistBlend != 1 {
		t.Errorf("default %d", me.PlaylistBlend)
	}
	for _, bad := range []int{-1, 4} {
		if res := send(t, client, "PATCH", srv.URL+"/api/me", map[string]int{"playlistBlend": bad}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("blend %d: %d", bad, res.StatusCode)
		}
	}
	for _, v := range []int{0, 3} {
		if res := send(t, client, "PATCH", srv.URL+"/api/me", map[string]int{"playlistBlend": v}); res.StatusCode != http.StatusOK {
			t.Fatalf("patch %d: %d", v, res.StatusCode)
		}
		getJSON(t, srv.URL+"/api/me", &me)
		if me.PlaylistBlend != v {
			t.Errorf("blend after patch: %d, want %d", me.PlaylistBlend, v)
		}
	}
	// Other changes leave it alone, and the range is independent.
	send(t, client, "PATCH", srv.URL+"/api/me", map[string]int{"discoveryRange": 4})
	getJSON(t, srv.URL+"/api/me", &me)
	if me.PlaylistBlend != 3 {
		t.Errorf("blend after range patch: %d", me.PlaylistBlend)
	}
}

func TestPlaylistSuggestions(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	seedTastes(t, pool, userID(t, pool, "jens"))
	rows, err := pool.Query(context.Background(), `
		SELECT t.id FROM tracks t JOIN artists a ON a.id = t.artist_id WHERE a.name IN ('Rocker 0', 'Rocker 1') ORDER BY t.id LIMIT 10`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	var p playlists.Playlist
	decodeBody(t, send(t, client, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Rock", "trackIds": ids}), &p)
	url := fmt.Sprintf("%s/api/playlists/%d/suggestions", srv.URL, p.ID)

	var out struct {
		Items []discovery.Pick `json:"items"`
	}
	getJSON(t, url+"?count=8", &out)
	if len(out.Items) == 0 || len(out.Items) > 8 {
		t.Fatalf("%d suggestions", len(out.Items))
	}
	var shown []string
	for _, it := range out.Items {
		if slices.Contains(ids, it.Track.ID) {
			t.Errorf("%q is in the playlist", it.Track.Title)
		}
		if it.Reason.Code == "" || strings.HasPrefix(it.Track.Artist.Name, "Jazzer") {
			t.Errorf("suggestion %q by %q: %+v", it.Track.Title, it.Track.Artist.Name, it.Reason)
		}
		shown = append(shown, fmt.Sprint(it.Track.ID))
	}
	var next struct {
		Items []discovery.Pick `json:"items"`
	}
	getJSON(t, url+"?count=8&exclude="+strings.Join(shown, ","), &next)
	for _, it := range next.Items {
		if slices.Contains(shown, fmt.Sprint(it.Track.ID)) {
			t.Errorf("%q was excluded", it.Track.Title)
		}
	}
	for _, q := range []string{"?count=0", "?count=x", "?exclude=a", "?exclude=-1"} {
		if res := get(t, url+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}
	// The count is capped, an empty playlist gets no suggestions.
	getJSON(t, url+"?count=5000", &out)
	if len(out.Items) > 100 {
		t.Errorf("%d suggestions", len(out.Items))
	}
	var empty playlists.Playlist
	decodeBody(t, send(t, client, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Empty"}), &empty)
	getJSON(t, fmt.Sprintf("%s/api/playlists/%d/suggestions", srv.URL, empty.ID), &out)
	if out.Items == nil || len(out.Items) != 0 {
		t.Errorf("empty playlist: %+v", out.Items)
	}
}

func TestPlaylistsSearch(t *testing.T) {
	srv, pool := setup(t)
	base := srv.URL + "/api/playlists"
	if res := send(t, newClient(t), "GET", base+"/search?q=x", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	loginAdmin(t, srv)
	ids := trackIDsOf(t, pool, 2)
	mk := func(name string, public bool) {
		var p playlists.Playlist
		decodeBody(t, send(t, client, "POST", base, map[string]any{"name": name, "trackIds": ids}), &p)
		if public {
			send(t, client, "PATCH", fmt.Sprintf("%s/%d", base, p.ID), map[string]any{"public": true})
		}
	}
	mk("Weihnachten geheim", false)
	mk("Fröhliche Weihnachten", true)

	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	main := client
	client = newClient(t)
	defer func() { client = main }()
	send(t, client, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	mk("Weihnachten bei Anna", false)
	mk("Sommer", false)

	var l struct {
		playlistItems
		Total int `json:"total"`
	}
	search := func(query string) string {
		t.Helper()
		getJSON(t, base+"/search?"+query, &l)
		names := make([]string, len(l.Items))
		for i, p := range l.Items {
			names[i] = p.Name
		}
		return strings.Join(names, ",")
	}
	// Own first; the private playlist of the other person never shows up.
	if got := search("q=weihnacht"); got != "Weihnachten bei Anna,Fröhliche Weihnachten" || l.Total != 2 {
		t.Errorf("%q %d", got, l.Total)
	}
	if p := l.Items[1]; p.Own || p.Owner != "jens" || p.SongCount != 2 {
		t.Errorf("shared hit %+v", p)
	}
	// Every word, without accents.
	if got := search("q=WEIHNACHT+frohlich"); got != "Fröhliche Weihnachten" || l.Total != 1 {
		t.Errorf("%q %d", got, l.Total)
	}
	if got := search("q=weihnacht&limit=1"); got != "Weihnachten bei Anna" || l.Total != 2 {
		t.Errorf("limit: %q %d", got, l.Total)
	}
	for _, q := range []string{"q=geheim", "q=", "q=%20", "q=%25"} {
		if got := search(q); got != "" || l.Total != 0 || l.Items == nil {
			t.Errorf("%s: %q %d", q, got, l.Total)
		}
	}
	for _, q := range []string{"q=a&limit=0", "q=a&limit=x", "q=" + strings.Repeat("a", 201)} {
		if res := get(t, base+"/search?"+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}
}

func TestPlaylistDuplicates(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	ids := trackIDsOf(t, pool, 4)
	listedID, otherAlbum, fresh := ids[0], ids[1], ids[2]
	// Make the second song the same one as the first, on another album.
	if _, err := pool.Exec(context.Background(), `
		UPDATE tracks SET title = o.title || ' - Remastered 2011', artist_id = o.artist_id, duration_ms = o.duration_ms + 1000,
		       album_id = (SELECT id FROM albums WHERE id <> o.album_id ORDER BY id LIMIT 1)
		  FROM tracks o WHERE o.id = $1 AND tracks.id = $2`, listedID, otherAlbum); err != nil {
		t.Fatal(err)
	}
	var p playlists.Playlist
	decodeBody(t, send(t, client, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Mix", "trackIds": []int64{listedID}}), &p)
	one := fmt.Sprintf("%s/api/playlists/%d", srv.URL, p.ID)
	add := func(check bool, songs ...int64) *http.Response {
		return send(t, client, "POST", one+"/tracks", map[string]any{"trackIds": songs, "checkDuplicates": check})
	}

	for _, c := range []struct {
		songs, dups []int64
	}{
		{[]int64{listedID}, []int64{listedID}},
		{[]int64{otherAlbum}, []int64{otherAlbum}},
		{[]int64{fresh, otherAlbum, listedID}, []int64{otherAlbum, listedID}},
	} {
		res := add(true, c.songs...)
		var e struct {
			Error      string `json:"error"`
			Code       string `json:"code"`
			Duplicates []struct {
				TrackID  int64         `json:"trackId"`
				Existing library.Track `json:"existing"`
			} `json:"duplicates"`
		}
		decodeBody(t, res, &e)
		if res.StatusCode != http.StatusConflict || e.Code != "duplicates" || e.Error != "some songs are in the playlist already" {
			t.Fatalf("add %v: %d %+v", c.songs, res.StatusCode, e)
		}
		var got []int64
		for _, d := range e.Duplicates {
			got = append(got, d.TrackID)
			if d.Existing.ID != listedID || d.Existing.Title == "" || d.Existing.Artist.Name == "" {
				t.Errorf("add %v: existing %+v", c.songs, d.Existing)
			}
		}
		if !slices.Equal(got, c.dups) {
			t.Errorf("add %v: duplicates %v, want %v", c.songs, got, c.dups)
		}
		if l := listed(t, one); !slices.Equal(l, []int64{listedID}) {
			t.Fatalf("add %v changed the playlist: %v", c.songs, l)
		}
	}

	if res := add(true, fresh); res.StatusCode != http.StatusOK {
		t.Fatalf("new song: %d", res.StatusCode)
	}
	if res := add(false, otherAlbum, listedID); res.StatusCode != http.StatusOK {
		t.Fatalf("without the check: %d", res.StatusCode)
	}
	if l := listed(t, one); !slices.Equal(l, []int64{listedID, fresh, otherAlbum, listedID}) {
		t.Errorf("playlist %v", l)
	}
}

func TestFindPlaylistDuplicates(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	ids := trackIDsOf(t, pool, 4)
	listedID, otherAlbum, single, clean := ids[0], ids[1], ids[2], ids[3]
	// Make two songs the same one as the first, on other albums.
	for _, id := range []int64{otherAlbum, clean} {
		if _, err := pool.Exec(context.Background(), `
			UPDATE tracks SET title = o.title, artist_id = o.artist_id, duration_ms = o.duration_ms
			  FROM tracks o WHERE o.id = $1 AND tracks.id = $2`, listedID, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(context.Background(), `
		UPDATE albums SET title = title || ' (Clean Version)' WHERE id = (SELECT album_id FROM tracks WHERE id = $1)`, clean); err != nil {
		t.Fatal(err)
	}
	mk := func(name string, songs ...int64) string {
		var p playlists.Playlist
		decodeBody(t, send(t, client, "POST", srv.URL+"/api/playlists", map[string]any{"name": name, "trackIds": songs}), &p)
		return fmt.Sprintf("%s/api/playlists/%d", srv.URL, p.ID)
	}
	type groups struct {
		Items []playlists.DuplicateGroup `json:"items"`
	}
	find := func(url string) []string {
		t.Helper()
		var g groups
		getJSON(t, url+"/duplicates", &g)
		if g.Items == nil {
			t.Fatal("items is null")
		}
		out := []string{}
		for _, it := range g.Items {
			s := fmt.Sprintf("keep %d:", it.Keep)
			for _, e := range it.Entries {
				s += fmt.Sprintf(" %d=%d", e.Position, e.Track.ID)
			}
			out = append(out, s)
		}
		return out
	}

	if got := find(mk("Empty")); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
	// The clean edition comes first but is not the one to keep.
	one := mk("Mix", clean, single, listedID, otherAlbum, single)
	want := []string{
		fmt.Sprintf("keep 2: 0=%d 2=%d 3=%d", clean, listedID, otherAlbum),
		fmt.Sprintf("keep 1: 1=%d 4=%d", single, single),
	}
	if got := find(one); !slices.Equal(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}

	remove := func(url string, entries ...playlists.Entry) int {
		return send(t, client, "POST", url+"/tracks/remove", map[string]any{"entries": entries}).StatusCode
	}
	before := []int64{clean, single, listedID, otherAlbum, single}
	for _, c := range []struct {
		entries []playlists.Entry
		want    int
	}{
		{nil, http.StatusBadRequest},
		{[]playlists.Entry{{Position: -1, TrackID: clean}}, http.StatusBadRequest},
		{[]playlists.Entry{{Position: 0, TrackID: clean}, {Position: 0, TrackID: clean}}, http.StatusBadRequest},
		{[]playlists.Entry{{Position: 0, TrackID: clean}, {Position: 4, TrackID: listedID}}, http.StatusConflict},
		{[]playlists.Entry{{Position: 0, TrackID: clean}, {Position: 5, TrackID: single}}, http.StatusConflict},
	} {
		if got := remove(one, c.entries...); got != c.want {
			t.Errorf("remove %v: %d, want %d", c.entries, got, c.want)
		}
		if l := listed(t, one); !slices.Equal(l, before) {
			t.Fatalf("remove %v changed the playlist: %v", c.entries, l)
		}
	}

	res := send(t, client, "POST", one+"/tracks/remove", map[string]any{"entries": []playlists.Entry{
		{Position: 4, TrackID: single}, {Position: 0, TrackID: clean}, {Position: 3, TrackID: otherAlbum},
	}})
	var p playlists.Playlist
	decodeBody(t, res, &p)
	if res.StatusCode != http.StatusOK || p.SongCount != 2 {
		t.Fatalf("remove: %d %+v", res.StatusCode, p)
	}
	if l := listed(t, one); !slices.Equal(l, []int64{single, listedID}) {
		t.Errorf("playlist %v", l)
	}
	if got := find(one); len(got) != 0 {
		t.Errorf("after: %v", got)
	}

	// Only the owner may look or remove.
	private, public := mk("Private", single, single), mk("Shared", single, single)
	send(t, client, "PATCH", public, map[string]any{"public": true})
	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	main := client
	client = newClient(t)
	defer func() { client = main }()
	send(t, client, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	for url, status := range map[string]int{private: http.StatusNotFound, public: http.StatusForbidden} {
		if res := get(t, url+"/duplicates", nil); res.StatusCode != status {
			t.Errorf("find %s: %d, want %d", url, res.StatusCode, status)
		}
		if got := remove(url, playlists.Entry{Position: 0, TrackID: single}); got != status {
			t.Errorf("remove %s: %d, want %d", url, got, status)
		}
	}
}
