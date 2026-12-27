package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/discovery"
)

// seedGenres adds 12 artists with 3 songs each to the genre.
func seedGenres(t *testing.T, pool *pgxpool.Pool, genre string) {
	t.Helper()
	ctx := context.Background()
	for i := range 12 {
		name := fmt.Sprintf("%s %d", genre, i)
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ($1, $1, $1, $1) RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, genre, track_count) VALUES ($1, $2, $1, $1, $1, $3, 3)`, name+" LP", id, genre); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key, duration_ms)
			SELECT '/themes/' || $1::text || '/' || i, 1, 1, $1::text || ' ' || i, (SELECT id FROM albums WHERE artist_id = $2), $2, 'mp3', $1::text || i, 180000
			  FROM generate_series(1, 3) i`, name, id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThemesAPI(t *testing.T) {
	srv, pool := setup(t)
	anon := newClient(t)
	for _, c := range [][2]string{{"GET", "/api/themes"}, {"GET", "/api/themes/preview?q=metal"}, {"POST", "/api/themes"}, {"GET", "/api/themes/1"},
		{"POST", "/api/themes/1/refresh"}, {"PATCH", "/api/themes/1"}, {"DELETE", "/api/themes/1"}, {"POST", "/api/themes/1/keep"}, {"POST", "/api/themes/1/playlist"}} {
		if res := send(t, anon, c[0], srv.URL+c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	seedGenres(t, pool, "Metal")
	seedGenres(t, pool, "Kinderlieder")

	// The page: ready-made playlists, none of one's own yet, suggestions.
	var list struct {
		ForYou      []discovery.Theme `json:"forYou"`
		Mine        []discovery.Theme `json:"mine"`
		Suggestions []struct {
			Key    string `json:"key"`
			Name   string `json:"name"`
			NameDE string `json:"nameDe"`
			NameEN string `json:"nameEn"`
			Icon   string `json:"icon"`
		} `json:"suggestions"`
	}
	getJSON(t, srv.URL+"/api/themes", &list)
	if len(list.ForYou) != 2 || list.Mine == nil || len(list.Mine) != 0 || len(list.Suggestions) < 2 {
		t.Fatalf("themes: %+v", list)
	}
	if list.Suggestions[0].Key != "metal" || list.Suggestions[1].Key != "kinderlieder" || list.Suggestions[1].Name != "Children's songs" ||
		list.Suggestions[1].NameDE != "Kinderlieder" {
		t.Errorf("suggestions: %+v", list.Suggestions)
	}
	// The language follows Accept-Language (or ?lang=).
	var de struct {
		ForYou []discovery.Theme `json:"forYou"`
	}
	res := get(t, srv.URL+"/api/themes", map[string]string{"Accept-Language": "de-DE,de;q=0.9,en;q=0.8"})
	decodeBody(t, res, &de)
	names := map[string]bool{}
	for _, th := range de.ForYou {
		names[th.Name] = true
	}
	if !names["Kinderlieder"] || !names["Metal"] || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("German names: %v", names)
	}
	var forYou discovery.ThemeDetail
	getJSON(t, fmt.Sprintf("%s/api/themes/%d", srv.URL, list.ForYou[0].ID), &forYou)
	if forYou.Kind != "genre" || len(forYou.Tracks) != forYou.TrackCount || forYou.TrackCount < 15 || forYou.Tracks[0].Reason.Code == "" || forYou.Tracks[0].Track.Title == "" {
		t.Errorf("ready-made detail: %+v", forYou.Theme)
	}

	// Preview.
	var pv discovery.ThemePreview
	getJSON(t, srv.URL+"/api/themes/preview?q=Kinderlieder", &pv)
	if pv.TrackCount != 36 || pv.ArtistCount != 12 || pv.Name != "Children's songs" || pv.ThemeKey == nil || *pv.ThemeKey != "kinderlieder" || len(pv.Terms) != 1 {
		t.Errorf("preview: %+v", pv)
	}
	getJSON(t, srv.URL+"/api/themes/preview?q=polka&lang=de", &pv)
	if pv.TrackCount != 0 || pv.ThemeKey != nil || pv.Name != "Polka" || pv.Terms == nil {
		t.Errorf("preview of nothing: %+v", pv)
	}
	if res := get(t, srv.URL+"/api/themes/preview", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("preview without text: %d", res.StatusCode)
	}

	// Create.
	if res := send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": "Polka"}); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("no match: %d", res.StatusCode)
	} else {
		var e map[string]string
		decodeBody(t, res, &e)
		if e["error"] != "no_match" {
			t.Errorf("error body: %v", e)
		}
	}
	if res := send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": ""}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("empty: %d", res.StatusCode)
	}
	res = send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": "metal", "name": "Krach"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", res.StatusCode)
	}
	var created discovery.ThemeDetail
	decodeBody(t, res, &created)
	if created.Kind != "custom" || created.Name != "Krach" || created.Query != "metal" || created.TrackCount != 36 || len(created.Tracks) != 36 ||
		created.DurationMS != 36*180000 || len(created.Albums) == 0 || len(created.Terms) == 0 || created.RangeUsed != 2 {
		t.Errorf("created: %+v", created.Theme)
	}
	getJSON(t, srv.URL+"/api/themes", &list)
	if len(list.Mine) != 1 || list.Mine[0].ID != created.ID || list.Mine[0].TrackCount != 36 {
		t.Errorf("mine: %+v", list.Mine)
	}

	// Icons: automatic, chosen, changed and reset.
	if created.Icon != "hand-metal" || created.IconAuto != "hand-metal" || created.IconChosen || list.Suggestions[0].Icon != "hand-metal" {
		t.Errorf("automatic icon: %+v, suggestions %+v", created.Theme, list.Suggestions)
	}
	getJSON(t, srv.URL+"/api/themes/preview?q=Kinderlieder", &pv)
	if pv.Icon != "baby" {
		t.Errorf("preview icon: %q", pv.Icon)
	}
	if res := send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": "metal", "icon": "unicorn"}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown icon: %d", res.StatusCode)
	}
	var picked discovery.ThemeDetail
	res = send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": "metal", "icon": "skull"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create with icon: %d", res.StatusCode)
	}
	decodeBody(t, res, &picked)
	if picked.Icon != "skull" || picked.IconAuto != "hand-metal" || !picked.IconChosen {
		t.Errorf("created with icon: %+v", picked.Theme)
	}
	pickedURL := fmt.Sprintf("%s/api/themes/%d", srv.URL, picked.ID)
	for _, c := range []struct {
		icon, want string
		chosen     bool
	}{{"flame", "flame", true}, {"", "hand-metal", false}} {
		res = send(t, client, "PATCH", pickedURL, map[string]string{"icon": c.icon})
		if res.StatusCode != http.StatusOK {
			t.Fatalf("icon %q: %d", c.icon, res.StatusCode)
		}
		var th discovery.Theme
		decodeBody(t, res, &th)
		if th.Icon != c.want || th.IconChosen != c.chosen || th.Name != picked.Name {
			t.Errorf("icon %q: %+v", c.icon, th)
		}
	}
	for _, body := range []map[string]string{{}, {"icon": "unicorn"}, {"name": "x", "icon": "unicorn"}} {
		if res := send(t, client, "PATCH", pickedURL, body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("patch %v: %d", body, res.StatusCode)
		}
	}
	if res := send(t, client, "PATCH", fmt.Sprintf("%s/api/themes/%d", srv.URL, list.ForYou[0].ID), map[string]string{"icon": "sun"}); res.StatusCode != http.StatusConflict {
		t.Errorf("icon of a ready-made one: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", pickedURL, nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", res.StatusCode)
	}

	// Rename, refresh, details.
	if res := send(t, client, "PATCH", fmt.Sprintf("%s/api/themes/%d", srv.URL, created.ID), map[string]string{"name": "  Lärm  "}); res.StatusCode != http.StatusOK {
		t.Fatalf("rename: %d", res.StatusCode)
	} else {
		var th discovery.Theme
		decodeBody(t, res, &th)
		if th.Name != "Lärm" || th.ID != created.ID {
			t.Errorf("renamed: %+v", th)
		}
	}
	if res := send(t, client, "PATCH", fmt.Sprintf("%s/api/themes/%d", srv.URL, created.ID), map[string]string{"name": " "}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("empty name: %d", res.StatusCode)
	}
	if res := send(t, client, "PATCH", fmt.Sprintf("%s/api/themes/%d", srv.URL, list.ForYou[0].ID), map[string]string{"name": "x"}); res.StatusCode != http.StatusConflict {
		t.Errorf("rename ready-made: %d", res.StatusCode)
	}
	if res := send(t, client, "DELETE", fmt.Sprintf("%s/api/themes/%d", srv.URL, list.ForYou[0].ID), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("delete ready-made: %d", res.StatusCode)
	}
	var again discovery.ThemeDetail
	if res := send(t, client, "POST", fmt.Sprintf("%s/api/themes/%d/refresh", srv.URL, created.ID), nil); res.StatusCode != http.StatusOK {
		t.Fatalf("refresh: %d", res.StatusCode)
	} else {
		decodeBody(t, res, &again)
	}
	if again.ID != created.ID || again.Name != "Lärm" || len(again.Tracks) != 36 || !again.RefreshedAt.After(created.RefreshedAt) {
		t.Errorf("refreshed: %+v", again.Theme)
	}
	for _, c := range [][2]string{{"GET", "/api/themes/999999"}, {"POST", "/api/themes/999999/refresh"}, {"PATCH", "/api/themes/999999"}, {"DELETE", "/api/themes/999999"},
		{"POST", "/api/themes/999999/keep"}, {"POST", "/api/themes/999999/playlist"}} {
		if res := send(t, client, c[0], srv.URL+c[1], map[string]string{"name": "x"}); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s: %d", c[0], c[1], res.StatusCode)
		}
	}
	if res := get(t, srv.URL+"/api/themes/x", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d", res.StatusCode)
	}

	// Keep a ready-made playlist.
	res = send(t, client, "POST", fmt.Sprintf("%s/api/themes/%d/keep", srv.URL, list.ForYou[1].ID), nil)
	var kept discovery.Theme
	if res.StatusCode != http.StatusOK {
		t.Fatalf("keep: %d", res.StatusCode)
	}
	decodeBody(t, res, &kept)
	if kept.Kind != "custom" || kept.ID == list.ForYou[1].ID || kept.TrackCount != list.ForYou[1].TrackCount {
		t.Errorf("kept: %+v", kept)
	}
	if res := send(t, client, "POST", fmt.Sprintf("%s/api/themes/%d/keep", srv.URL, created.ID), nil); res.StatusCode != http.StatusConflict {
		t.Errorf("keep a custom theme: %d", res.StatusCode)
	}

	// Save as a playlist: with and without an empty body.
	for _, body := range []any{nil, map[string]string{"name": "Mein Krach"}} {
		res = send(t, client, "POST", fmt.Sprintf("%s/api/themes/%d/playlist", srv.URL, created.ID), body)
		var out struct {
			PlaylistID int64 `json:"playlistId"`
		}
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("snapshot: %d", res.StatusCode)
		}
		decodeBody(t, res, &out)
		var pl struct {
			Name   string `json:"name"`
			Tracks []struct {
				ID int64 `json:"id"`
			} `json:"tracks"`
		}
		getJSON(t, fmt.Sprintf("%s/api/playlists/%d", srv.URL, out.PlaylistID), &pl)
		want := "Lärm"
		if body != nil {
			want = "Mein Krach"
		}
		if pl.Name != want || len(pl.Tracks) != 36 || pl.Tracks[0].ID != again.Tracks[0].Track.ID {
			t.Errorf("snapshot playlist: %q with %d tracks", pl.Name, len(pl.Tracks))
		}
	}

	// Other people don't see or open them.
	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	main := client
	client = newClient(t)
	send(t, client, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	var annas struct {
		Mine []discovery.Theme `json:"mine"`
	}
	getJSON(t, srv.URL+"/api/themes", &annas)
	if len(annas.Mine) != 0 {
		t.Errorf("anna sees %d themes of jens", len(annas.Mine))
	}
	for _, c := range [][2]string{{"GET", ""}, {"POST", "/refresh"}, {"DELETE", ""}, {"POST", "/keep"}, {"POST", "/playlist"}} {
		if res := send(t, client, c[0], fmt.Sprintf("%s/api/themes/%d%s", srv.URL, created.ID, c[1]), nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("anna %s %s: %d", c[0], c[1], res.StatusCode)
		}
	}
	for _, body := range []map[string]string{{"name": "x"}, {"icon": "sun"}} {
		if res := send(t, client, "PATCH", fmt.Sprintf("%s/api/themes/%d", srv.URL, created.ID), body); res.StatusCode != http.StatusNotFound {
			t.Errorf("anna patches %v: %d", body, res.StatusCode)
		}
	}
	client = main

	// Delete.
	if res := send(t, client, "DELETE", fmt.Sprintf("%s/api/themes/%d", srv.URL, created.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", res.StatusCode)
	}
	if res := get(t, fmt.Sprintf("%s/api/themes/%d", srv.URL, created.ID), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleted: %d", res.StatusCode)
	}
}

func TestThemesLimit(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	seedGenres(t, pool, "Metal")
	for i := range discovery.MaxCustomThemes {
		if res := send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": "metal", "name": fmt.Sprint("m", i)}); res.StatusCode != http.StatusCreated {
			t.Fatalf("theme %d: %d", i, res.StatusCode)
		}
	}
	res := send(t, client, "POST", srv.URL+"/api/themes", map[string]string{"query": "metal"})
	var e map[string]string
	decodeBody(t, res, &e)
	if res.StatusCode != http.StatusConflict || e["error"] != "too_many_themes" {
		t.Errorf("31st theme: %d %v", res.StatusCode, e)
	}
}
