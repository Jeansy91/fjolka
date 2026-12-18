package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
)

type radioResponse struct {
	Seed    discovery.SeedInfo `json:"seed"`
	Context string             `json:"context"`
	Items   []struct {
		Track  library.Track    `json:"track"`
		Reason discovery.Reason `json:"reason"`
	} `json:"items"`
}

func TestRadio(t *testing.T) {
	srv, pool := setup(t)
	ctx := context.Background()

	// Not for anonymous visitors.
	anon := newClient(t)
	for _, p := range []string{"/api/radio?seed=track:1", "/api/radio/stations", "/api/radio/stations/liked"} {
		if res := send(t, anon, "GET", srv.URL+p, nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s anonymous: %d", p, res.StatusCode)
		}
	}
	loginAdmin(t, srv)

	byName := func(name string) (artist, track int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT ar.id, t.id FROM artists ar JOIN tracks t ON t.artist_id = ar.id WHERE ar.name = $1`, name).Scan(&artist, &track); err != nil {
			t.Fatal(err)
		}
		return
	}
	a1, t1 := byName("Artist 1")
	a2, t2 := byName("Artist 2")
	a3, t3 := byName("Sigur Rós")
	_, t4 := byName("Artist 4")
	_, t5 := byName("Artist 5")
	edge := func(from, to int64, score float64) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score)
			VALUES ($1, 'listenbrainz', $2::text, 'x', $3::bigint, $4)`, from, strconv.FormatInt(to, 10), to, score); err != nil {
			t.Fatal(err)
		}
	}
	edge(a1, a2, 1)
	edge(a1, a3, 0.5)

	url := func(q string) string { return srv.URL + "/api/radio?" + q }

	// Bad requests.
	for _, q := range []string{
		"", "seed=", "seed=album:1", "seed=track:abc", "seed=track:0", "seed=track", "seed=artist:-4",
		"seed=track:1&range=5", "seed=track:1&range=-1", "seed=track:1&range=x",
		"seed=track:1&limit=0", "seed=track:1&limit=x", "seed=track:1&exclude=1,x", "seed=track:1&exclude=1,,2", "seed=track:1&exclude=0",
		"seed=track:1&after=x", "seed=track:1&exclude=" + strings.Repeat("1,", maxExclude) + "1",
	} {
		if res := get(t, url(q), nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: status %d", q, res.StatusCode)
		}
	}
	// Unknown seeds.
	for _, q := range []string{"seed=track:99999", "seed=artist:99999"} {
		if res := get(t, url(q), nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%q: status %d", q, res.StatusCode)
		}
	}
	// 500 excluded tracks are fine.
	ex := make([]string, maxExclude)
	for i := range ex {
		ex[i] = strconv.Itoa(100000 + i)
	}
	if res := get(t, url("seed=track:"+strconv.FormatInt(t1, 10)+"&exclude="+strings.Join(ex, ",")), nil); res.StatusCode != http.StatusOK {
		t.Errorf("500 excluded: %d", res.StatusCode)
	}

	// A song radio: starts with the seed, carries the context and track fields.
	var r radioResponse
	getJSON(t, url(fmt.Sprintf("seed=track:%d&range=2&limit=4", t1)), &r)
	if r.Context != fmt.Sprintf("radio:track:%d", t1) || r.Seed.Kind != "track" || r.Seed.ID != t1 || r.Seed.Title != "Song 1" || r.Seed.ArtistName != "Artist 1" {
		t.Errorf("seed/context: %+v %q", r.Seed, r.Context)
	}
	if len(r.Items) != 4 || r.Items[0].Track.ID != t1 || r.Items[0].Reason.Code != discovery.ReasonSeed {
		t.Fatalf("items: %+v", r.Items)
	}
	if tr := r.Items[1].Track; tr.Title == "" || tr.Artist.Name == "" || tr.Album.Name == "" || tr.Format == "" {
		t.Errorf("track fields: %+v", tr)
	}
	// The artist edge is the strongest signal: Artist 2 first, then Sigur Rós.
	if r.Items[1].Track.ID != t2 || r.Items[1].Reason.Code != discovery.ReasonSimilarArtist || r.Items[1].Reason.ArtistID != a1 || r.Items[1].Reason.ArtistName != "Artist 1" ||
		r.Items[2].Track.ID != t3 {
		t.Errorf("order/reasons: %+v", r.Items)
	}
	// Artist radio, exclusion, liked flag.
	if res := send(t, client, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, t2), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("like: %d", res.StatusCode)
	}
	r = radioResponse{}
	getJSON(t, url(fmt.Sprintf("seed=artist:%d&range=0&exclude=%d,%d", a1, t1, t3)), &r)
	if r.Context != fmt.Sprintf("radio:artist:%d", a1) || r.Seed.Name != "Artist 1" || r.Seed.Kind != "artist" {
		t.Errorf("artist seed: %+v %q", r.Seed, r.Context)
	}
	got := map[int64]bool{}
	for _, it := range r.Items {
		got[it.Track.ID] = true
		if it.Track.ID == t2 && !it.Track.Liked {
			t.Error("liked flag missing")
		}
	}
	if got[t1] || got[t3] || !got[t2] || !got[t4] || !got[t5] || len(r.Items) != 3 {
		t.Errorf("exclusion: %v", got)
	}

	// Skipped in this radio: the next batch leaves the artist out as long as there is something else.
	if res := send(t, client, "POST", srv.URL+"/api/plays", library.Play{TrackID: t2, StartedAt: time.Now().Add(-time.Minute), PlayedMS: 500, DurationMS: 100000,
		Skipped: true, Context: fmt.Sprintf("radio:artist:%d", a1)}); res.StatusCode != http.StatusNoContent {
		t.Fatalf("play: %d", res.StatusCode)
	}
	r = radioResponse{}
	getJSON(t, url(fmt.Sprintf("seed=artist:%d&range=2&limit=2", a1)), &r)
	for _, it := range r.Items {
		if it.Track.ID == t2 {
			t.Errorf("skipped track came back: %+v", r.Items)
		}
	}

	// Responses are never cached: every call may differ.
	if res := get(t, url(fmt.Sprintf("seed=artist:%d", a1)), nil); res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("cache control %q", res.Header.Get("Cache-Control"))
	}
}

func TestRadioStations(t *testing.T) {
	srv, pool := setup(t)
	ctx := context.Background()
	loginAdmin(t, srv)

	type stations struct {
		Top, Liked, Fresh []struct {
			Kind   string
			Artist library.Artist
			Reason discovery.StationReason
		}
	}
	var st stations
	getJSON(t, srv.URL+"/api/radio/stations", &st)
	if st.Top == nil || st.Liked == nil || st.Fresh == nil || len(st.Top)+len(st.Liked)+len(st.Fresh) != 0 {
		t.Errorf("fresh install: %+v", st)
	}

	id := func(name string) (artist, track int64) {
		if err := pool.QueryRow(ctx, `SELECT ar.id, t.id FROM artists ar JOIN tracks t ON t.artist_id = ar.id WHERE ar.name = $1`, name).Scan(&artist, &track); err != nil {
			t.Fatal(err)
		}
		return
	}
	a1, t1 := id("Artist 1")
	a2, t2 := id("Artist 2")
	a3, _ := id("Sigur Rós")
	a4, t4 := id("Artist 4")
	if _, err := pool.Exec(ctx, `INSERT INTO artist_info (artist_id, image_path, image_rev) VALUES ($1, 'x.png', 3)`, a1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score)
		VALUES ($1, 'lastfm', $2::text, 'x', $3::bigint, 1)`, a1, strconv.FormatInt(a3, 10), a3); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		send(t, client, "POST", srv.URL+"/api/plays", library.Play{TrackID: t1, StartedAt: time.Now().Add(-time.Duration(i+1) * time.Hour), PlayedMS: 90000, DurationMS: 100000})
	}
	send(t, client, "POST", srv.URL+"/api/plays", library.Play{TrackID: t4, PlayedMS: 100, DurationMS: 100000, Skipped: true})
	send(t, client, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, t2), nil)

	getJSON(t, srv.URL+"/api/radio/stations", &st)
	if len(st.Top) != 1 || st.Top[0].Kind != "artist" || st.Top[0].Artist.ID != a1 || !st.Top[0].Artist.HasImage || st.Top[0].Artist.ImageRev != 3 ||
		st.Top[0].Reason.Code != discovery.StationTopArtist || st.Top[0].Reason.PlayCount != 2 {
		t.Errorf("top: %+v", st.Top)
	}
	if len(st.Liked) != 1 || st.Liked[0].Artist.ID != a2 || st.Liked[0].Reason.Code != discovery.StationLikedSong || st.Liked[0].Reason.TrackTitle != "Song 2" {
		t.Errorf("liked: %+v", st.Liked)
	}
	if len(st.Fresh) != 1 || st.Fresh[0].Artist.ID != a3 || st.Fresh[0].Reason.Code != discovery.StationNew || st.Fresh[0].Reason.ArtistName != "Artist 1" {
		t.Errorf("fresh: %+v", st.Fresh)
	}
	_ = a4

	var page struct {
		Items []struct{ Artist library.Artist }
		More  bool
	}
	getJSON(t, srv.URL+"/api/radio/stations/liked?offset=0&limit=5", &page)
	if len(page.Items) != 1 || page.Items[0].Artist.ID != a2 || page.More {
		t.Errorf("liked page: %+v", page)
	}
	getJSON(t, srv.URL+"/api/radio/stations/liked?offset=1", &page)
	if len(page.Items) != 0 || page.More {
		t.Errorf("liked page past the end: %+v", page)
	}
	for _, q := range []string{"offset=-1", "limit=0", "limit=x"} {
		if res := send(t, client, "GET", srv.URL+"/api/radio/stations/liked?"+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d", q, res.StatusCode)
		}
	}

	// Other people's history is private.
	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	res := send(t, anna, "GET", srv.URL+"/api/radio/stations", nil)
	var raw stations
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil || len(raw.Top)+len(raw.Liked)+len(raw.Fresh) != 0 {
		t.Errorf("anna: %+v %v", raw, err)
	}
}
