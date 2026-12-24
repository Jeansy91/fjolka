package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
)

type mixList struct {
	Items []discovery.Mix `json:"items"`
}

// seedTastes adds two separate tastes (three related artists each, 12 songs
// per artist, played by the user) and one unplayed artist next to each.
func seedTastes(t *testing.T, pool *pgxpool.Pool, userID int64) {
	t.Helper()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	artist := func(name string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ($1, $1, $1, $1) RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) VALUES ($1, $2, $1, $1, $1)`, name+" LP", id)
		exec(`INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key, duration_ms)
		      SELECT '/seed/' || $1::text || '/' || i, 1, 1, $1::text || ' ' || i, (SELECT id FROM albums WHERE artist_id = $2), $2, 'mp3', $1::text || i, 180000
		        FROM generate_series(1, 12) i`, name, id)
		return id
	}
	edge := func(a, b int64) {
		exec(`INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score)
		      VALUES ($1, 'listenbrainz', $2::text, 'x', $3::bigint, 1)`, a, fmt.Sprint(b), b)
	}
	for _, prefix := range []string{"Rocker", "Jazzer"} {
		var ids []int64
		for i := range 3 {
			ids = append(ids, artist(fmt.Sprintf("%s %d", prefix, i)))
		}
		edge(ids[0], ids[1])
		edge(ids[1], ids[2])
		edge(ids[0], ids[2])
		near := artist(prefix + " Neighbour")
		for _, a := range ids {
			edge(a, near)
			exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
			      SELECT $1, t.id, 't', 'a', 'b', now() - (t.id % 5 || ' days')::interval, 1000, 1000, false
			        FROM tracks t WHERE t.artist_id = $2 AND t.title NOT LIKE '% 12'`, userID, a)
		}
	}
}

func userID(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = $1`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMixes(t *testing.T) {
	srv, pool := setup(t)
	anon := newClient(t)
	for _, c := range [][2]string{{"GET", "/api/mixes"}, {"POST", "/api/mixes/refresh"}, {"GET", "/api/mixes/1"}, {"GET", "/api/discover/fresh"}, {"GET", "/api/discover/rediscover"}} {
		if res := send(t, anon, c[0], srv.URL+c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], res.StatusCode)
		}
	}
	loginAdmin(t, srv)
	jens := userID(t, pool, "jens")

	// No history: no mixes, but a valid answer.
	var l mixList
	getJSON(t, srv.URL+"/api/mixes", &l)
	if l.Items == nil || len(l.Items) != 0 {
		t.Errorf("fresh install: %+v", l)
	}

	seedTastes(t, pool, jens)
	getJSON(t, srv.URL+"/api/mixes", &l)
	var daily, disc int
	for _, m := range l.Items {
		if m.Kind == discovery.MixDiscovery {
			disc++
		} else {
			daily++
		}
		if len(m.Artists) == 0 || m.Artists[0].Name == "" || len(m.Albums) == 0 || m.TrackCount < 15 || m.DurationMS <= 0 {
			t.Errorf("mix fields: %+v", m)
		}
	}
	if daily != 2 || disc != 1 || l.Items[len(l.Items)-1].Kind != discovery.MixDiscovery {
		t.Fatalf("mixes: %+v", l.Items)
	}
	if l.Items[0].Palette != 0 || l.Items[1].Palette != 1 || l.Items[2].Palette != 6 {
		t.Errorf("palettes: %d %d %d", l.Items[0].Palette, l.Items[1].Palette, l.Items[2].Palette)
	}

	// One mix with tracks and reasons.
	var d discovery.MixDetail
	getJSON(t, fmt.Sprintf("%s/api/mixes/%d", srv.URL, l.Items[0].ID), &d)
	if len(d.Tracks) != l.Items[0].TrackCount || d.Tracks[0].Track.Title == "" || d.Tracks[0].Reason.Code == "" {
		t.Errorf("detail: %d tracks, first %+v", len(d.Tracks), d.Tracks[0])
	}
	if res := get(t, srv.URL+"/api/mixes/999999", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown mix: %d", res.StatusCode)
	}
	if res := get(t, srv.URL+"/api/mixes/x", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d", res.StatusCode)
	}
	if res := get(t, srv.URL+"/api/mixes", nil); res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("cache control %q", res.Header.Get("Cache-Control"))
	}

	// Same day: the same mixes. Refresh and a new range make them anew under the
	// same IDs.
	var again mixList
	getJSON(t, srv.URL+"/api/mixes", &again)
	if again.Items[0].ID != l.Items[0].ID {
		t.Errorf("regenerated on the same day")
	}
	if res := send(t, client, "POST", srv.URL+"/api/mixes/refresh", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("refresh: %d", res.StatusCode)
	}
	getJSON(t, srv.URL+"/api/mixes", &again)
	if again.Items[0].ID != l.Items[0].ID || !again.Items[0].CreatedAt.After(l.Items[0].CreatedAt) {
		t.Errorf("refresh: %+v", again.Items[0])
	}
	before := again.Items[0].ID
	if res := send(t, client, "PATCH", srv.URL+"/api/me", map[string]int{"discoveryRange": 4}); res.StatusCode != http.StatusOK {
		t.Fatalf("patch range: %d", res.StatusCode)
	}
	getJSON(t, srv.URL+"/api/mixes", &again)
	if again.Items[0].ID != before || again.Items[0].RangeUsed != 4 {
		t.Errorf("range change: %+v", again.Items[0])
	}

	// Other people don't see or open them.
	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	main := client
	client = newClient(t)
	send(t, client, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	var annas mixList
	getJSON(t, srv.URL+"/api/mixes", &annas)
	if len(annas.Items) != 0 {
		t.Errorf("anna sees %d mixes", len(annas.Items))
	}
	if res := get(t, fmt.Sprintf("%s/api/mixes/%d", srv.URL, again.Items[0].ID), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("anna opens a mix of jens: %d", res.StatusCode)
	}
	client = main
}

func TestDiscoveryRangeOfTheUser(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	var me struct {
		DiscoveryRange int `json:"discoveryRange"`
	}
	getJSON(t, srv.URL+"/api/me", &me)
	if me.DiscoveryRange != 2 {
		t.Errorf("default range %d", me.DiscoveryRange)
	}
	for _, bad := range []int{-1, 5} {
		if res := send(t, client, "PATCH", srv.URL+"/api/me", map[string]int{"discoveryRange": bad}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("range %d: %d", bad, res.StatusCode)
		}
	}
	if res := send(t, client, "PATCH", srv.URL+"/api/me", map[string]int{"discoveryRange": 0}); res.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d", res.StatusCode)
	}
	getJSON(t, srv.URL+"/api/me", &me)
	if me.DiscoveryRange != 0 {
		t.Errorf("range after patch %d", me.DiscoveryRange)
	}
	// A patch without the field leaves it alone.
	send(t, client, "PATCH", srv.URL+"/api/me", map[string]string{"displayName": "Jens"})
	getJSON(t, srv.URL+"/api/me", &me)
	if me.DiscoveryRange != 0 {
		t.Errorf("range after other patch %d", me.DiscoveryRange)
	}
	// The radio uses it when no range is given: range 0 hides never played songs.
	var r radioResponse
	getJSON(t, srv.URL+"/api/radio?seed=artist:1&limit=3", &r)
	if len(r.Items) == 0 {
		t.Error("radio with the stored range is empty")
	}
}

func TestFreshAlbums(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	type fresh struct {
		Items []struct {
			Album  library.Album     `json:"album"`
			Reason *discovery.Reason `json:"reason"`
		} `json:"items"`
	}
	// Without history: random albums, no reason.
	var f fresh
	getJSON(t, srv.URL+"/api/discover/fresh?limit=3", &f)
	if len(f.Items) != 3 || f.Items[0].Reason != nil || f.Items[0].Album.Title == "" {
		t.Errorf("no history: %+v", f.Items)
	}
	if res := get(t, srv.URL+"/api/discover/fresh?limit=0", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("limit 0: %d", res.StatusCode)
	}

	// Played Artist 1; Artist 2 is similar and never played, Artist 4 is unrelated.
	ctx := context.Background()
	var a1, a2, t1 int64
	if err := pool.QueryRow(ctx, `SELECT ar.id, t.id FROM artists ar JOIN tracks t ON t.artist_id = ar.id WHERE ar.name = 'Artist 1'`).Scan(&a1, &t1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Artist 2'`).Scan(&a2); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score)
		VALUES ($1, 'lastfm', $2::text, 'x', $3::bigint, 1)`, a1, fmt.Sprint(a2), a2); err != nil {
		t.Fatal(err)
	}
	send(t, client, "POST", srv.URL+"/api/plays", library.Play{TrackID: t1, PlayedMS: 90000, DurationMS: 100000})
	getJSON(t, srv.URL+"/api/discover/fresh?limit=3", &f)
	if len(f.Items) != 3 || f.Items[0].Reason == nil || f.Items[0].Album.Artist.ID != a2 ||
		f.Items[0].Reason.Code != discovery.ReasonSimilarArtist || f.Items[0].Reason.ArtistName != "Artist 1" {
		t.Errorf("with history: %+v", f.Items[0])
	}
	if f.Items[1].Reason != nil {
		t.Errorf("filler has a reason: %+v", f.Items[1])
	}
}

func TestDiscoveryFetchSwitchOfTheUser(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	var me struct {
		DiscoveryFetch bool `json:"discoveryFetch"`
	}
	getJSON(t, srv.URL+"/api/me", &me)
	if !me.DiscoveryFetch {
		t.Error("the switch is on by default")
	}
	if res := send(t, client, "PATCH", srv.URL+"/api/me", map[string]bool{"discoveryFetch": false}); res.StatusCode != http.StatusOK {
		t.Fatalf("patch: %d", res.StatusCode)
	}
	getJSON(t, srv.URL+"/api/me", &me)
	if me.DiscoveryFetch {
		t.Error("switch after patch")
	}
	// A patch without the field leaves it alone.
	send(t, client, "PATCH", srv.URL+"/api/me", map[string]string{"displayName": "Jens"})
	getJSON(t, srv.URL+"/api/me", &me)
	if me.DiscoveryFetch {
		t.Error("switch after other patch")
	}
}

func TestRediscoverAlbums(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	type list struct {
		Items []discovery.Rediscovery `json:"items"`
	}
	var l list
	getJSON(t, srv.URL+"/api/discover/rediscover", &l)
	if l.Items == nil || len(l.Items) != 0 {
		t.Errorf("no history: %+v", l.Items)
	}
	for _, v := range []string{"0", "-1", "x"} {
		if res := get(t, srv.URL+"/api/discover/rediscover?limit="+v, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("limit %s: %d", v, res.StatusCode)
		}
	}

	seedTastes(t, pool, userID(t, pool, "jens"))
	if _, err := pool.Exec(context.Background(), `UPDATE plays SET started_at = started_at - interval '100 days'`); err != nil {
		t.Fatal(err)
	}
	res := get(t, srv.URL+"/api/discover/rediscover?limit=100", nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("status %d, cache %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	getJSON(t, srv.URL+"/api/discover/rediscover", &l)
	if len(l.Items) != 5 || l.Items[0].Album.Title == "" || l.Items[0].Plays != 11 || l.Items[0].LastPlayedAt == nil {
		t.Errorf("forgotten albums: %+v", l.Items)
	}
}
