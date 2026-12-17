package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/similarity"
)

func TestSimilarArtistsOnArtistPage(t *testing.T) {
	srv, pool := setup(t)
	ctx := context.Background()
	loginAdmin(t, srv)

	id := func(name string) int64 {
		var n int64
		if err := pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = $1`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sigur, a1, a2, a4 := id("Sigur Rós"), id("Artist 1"), id("Artist 2"), id("Artist 4")
	if _, err := pool.Exec(ctx, `UPDATE artists SET mbid = '11111111-1111-4111-8111-111111111111' WHERE id = $1`, a1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO artist_info (artist_id, image_path, image_rev) VALUES ($1, 'x.png', 4)`, a1); err != nil {
		t.Fatal(err)
	}
	ins := func(source, key, name string, mbid *string, resolved *int64, score float64) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO artist_similarity (artist_id, source, similar_key, similar_mbid, similar_name, similar_artist_id, score)
			VALUES ($1, $2, $3, $4::uuid, $5, $6, $7)`, sigur, source, key, mbid, name, resolved, score); err != nil {
			t.Fatal(err)
		}
	}
	mum, bj := "5b7c3bdf-0d0b-4f3f-8bc2-8f4f5f1a8f6f", "87c5dedd-371d-4a53-9f7f-80522fb7f3cb"
	// Artist 1 from two sources, Artist 2 from one with a higher raw score, outsiders by MBID and by name.
	ins("listenbrainz", "11111111-1111-4111-8111-111111111111", "Artist One", &a1mbid, &a1, 0.6)
	ins("local", "artist 1", "Artist 1", nil, &a1, 0.5)
	ins("lastfm", "artist 2", "Artist 2", nil, &a2, 0.9)
	ins("listenbrainz", mum, "Múm", &mum, nil, 1)
	ins("lastfm", mum, "Múm", &mum, nil, 1)
	ins("lastfm", "bjork", "Björk", nil, nil, 0.8)
	ins("listenbrainz", bj, "Björk", &bj, nil, 0.3)
	// A resolved artist that left the library (no tracks, no albums) is shown as an outsider.
	if _, err := pool.Exec(ctx, `DELETE FROM tracks WHERE artist_id = $1`, a4); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM albums WHERE artist_id = $1`, a4); err != nil {
		t.Fatal(err)
	}
	ins("local", "artist 4", "Artist 4", nil, &a4, 1)

	var a library.ArtistDetail
	getJSON(t, fmt.Sprintf("%s/api/artists/%d", srv.URL, sigur), &a)
	var names []string
	for _, s := range a.Similar {
		names = append(names, s.Name)
	}
	// Library first: Artist 1 (1.0*0.6 + 0.7*0.5 = 0.95) before Artist 2 (0.81); then outsiders by score:
	// Múm (1.9), Björk (0.9*0.8 + 0.3 = 1.02), Artist 4 (0.7).
	if want := "Artist 1,Artist 2,Múm,Björk,Artist 4"; strings.Join(names, ",") != want {
		t.Fatalf("similar = %v, want %s", names, want)
	}
	first := a.Similar[0]
	if !first.InLibrary || first.ID == nil || *first.ID != a1 || !first.HasImage || first.ImageRev != 4 || first.MBID == nil ||
		strings.Join(first.Sources, ",") != "listenbrainz,local" {
		t.Errorf("first: %+v", first)
	}
	if o := a.Similar[2]; o.InLibrary || o.ID != nil || o.MBID == nil || *o.MBID != mum || strings.Join(o.Sources, ",") != "listenbrainz,lastfm" {
		t.Errorf("outsider: %+v", o)
	}
	if o := a.Similar[3]; o.InLibrary || o.MBID == nil || *o.MBID != bj || len(o.Sources) != 2 {
		t.Errorf("merged by name: %+v", o)
	}
	if o := a.Similar[4]; o.InLibrary || o.ID != nil {
		t.Errorf("artist that left the library: %+v", o)
	}

	// No data: an empty list, not null.
	var raw map[string]json.RawMessage
	getJSON(t, fmt.Sprintf("%s/api/artists/%d", srv.URL, a1), &raw)
	if string(raw["similar"]) != "[]" {
		t.Errorf("empty similar: %s", raw["similar"])
	}

	// At most twelve.
	for i := range 20 {
		if _, err := pool.Exec(ctx, `INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, score) VALUES ($1, 'local', $2, $2, 0.1)`,
			a2, fmt.Sprintf("other %02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	getJSON(t, fmt.Sprintf("%s/api/artists/%d", srv.URL, a2), &a)
	if len(a.Similar) != library.MaxSimilar {
		t.Errorf("limit: %d", len(a.Similar))
	}
}

var a1mbid = "11111111-1111-4111-8111-111111111111"

func TestDiscoveryEndpoints(t *testing.T) {
	var sim *similarity.Service
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		sim = similarity.New(similarity.Options{Pool: pool, Settings: settings.New(pool), LastfmKey: "", Online: false, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
		d.Similarity = sim
	})
	ctx := context.Background()

	anon := newClient(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/discovery/status"}, {"POST", "/api/discovery/sync"}, {"GET", "/api/settings/discovery"}, {"PUT", "/api/settings/discovery"},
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
		{"POST", "/api/discovery/sync"}, {"GET", "/api/settings/discovery"}, {"PUT", "/api/settings/discovery"},
	} {
		if res := send(t, anna, c.method, srv.URL+c.path, map[string]string{"lastfmKey": "abc"}); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as user: %d", c.method, c.path, res.StatusCode)
		}
	}

	// Users may read the status.
	var st struct {
		Online, Lastfm, Running bool
		Counts                  struct{ ArtistsTotal, ArtistsChecked, ArtistEdges, TrackEdges, PopularTracks int }
	}
	res := send(t, anna, "GET", srv.URL+"/api/discovery/status", nil)
	if res.StatusCode != 200 {
		t.Fatalf("status as user: %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	// Five artists with an album; none has an MBID and there is no Last.fm key, so none can be looked up.
	if st.Online || st.Lastfm || st.Running || st.Counts.ArtistsTotal != 0 || st.Counts.ArtistEdges != 0 {
		t.Errorf("status: %+v", st)
	}

	// The key is stored, never returned.
	var set map[string]any
	put := func(body any) {
		t.Helper()
		res := send(t, admin, "PUT", srv.URL+"/api/settings/discovery", body)
		if res.StatusCode != 200 {
			t.Fatalf("put settings: %d", res.StatusCode)
		}
		set = nil
		b, _ := io.ReadAll(res.Body)
		if strings.Contains(string(b), "secret") {
			t.Errorf("key in answer: %s", b)
		}
		if err := json.Unmarshal(b, &set); err != nil {
			t.Fatal(err)
		}
	}
	put(map[string]any{})
	if set["lastfm"] != false || set["online"] != false || len(set) != 2 {
		t.Errorf("settings: %v", set)
	}
	// Online lookups are off, the service has no Last.fm client: configured stays false, but the key is stored.
	put(map[string]string{"lastfmKey": " secret123 "})
	if k, _ := sim.LastfmKey(ctx); k != "secret123" {
		t.Errorf("stored key: %q", k)
	}
	put(map[string]any{}) // no field: unchanged
	if k, _ := sim.LastfmKey(ctx); k != "secret123" {
		t.Errorf("key changed by empty update: %q", k)
	}
	put(map[string]string{"lastfmKey": ""})
	if k, _ := sim.LastfmKey(ctx); k != "" {
		t.Errorf("key not removed: %q", k)
	}
	for _, bad := range []string{"has space", strings.Repeat("a", 200)} {
		if res := send(t, admin, "PUT", srv.URL+"/api/settings/discovery", map[string]string{"lastfmKey": bad}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("bad key %q: %d", bad, res.StatusCode)
		}
	}
	if res := send(t, admin, "PUT", srv.URL+"/api/settings/discovery", "nope"); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad body: %d", res.StatusCode)
	}

	// Sync runs the local part even offline; a second call while running conflicts.
	if res := send(t, admin, "POST", srv.URL+"/api/discovery/sync", nil); res.StatusCode != http.StatusAccepted {
		t.Fatalf("sync: %d", res.StatusCode)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		getJSON(t, srv.URL+"/api/discovery/status", &st)
		if !st.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var raw map[string]json.RawMessage
	getJSON(t, srv.URL+"/api/discovery/status", &raw)
	if _, ok := raw["finishedAt"]; !ok {
		t.Error("no finishedAt after the job")
	}
}

func TestDiscoveryWithoutService(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/discovery/status"}, {"POST", "/api/discovery/sync"}, {"GET", "/api/settings/discovery"}, {"PUT", "/api/settings/discovery"},
	} {
		if res := send(t, client, c.method, srv.URL+c.path, map[string]string{}); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s: %d", c.method, c.path, res.StatusCode)
		}
	}
}
