package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

func TestDislikes(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	admin := client

	var albums library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?limit=2", &albums)
	var a1, a2 library.AlbumDetail
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[0].ID), &a1)
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[1].ID), &a2)
	t1, t2 := a1.Tracks[0], a2.Tracks[0]
	put := func(kind string, id int64, want int) {
		t.Helper()
		if res := send(t, admin, "PUT", fmt.Sprintf("%s/api/%s/%d", srv.URL, kind, id), nil); res.StatusCode != want {
			t.Fatalf("put %s %d: %d", kind, id, res.StatusCode)
		}
	}
	list := func(c *http.Client, path string) library.Page[library.Track] {
		t.Helper()
		var p library.Page[library.Track]
		if err := json.NewDecoder(send(t, c, "GET", srv.URL+path, nil).Body).Decode(&p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Disliking removes the like, liking removes the dislike.
	put("likes", t1.ID, http.StatusNoContent)
	put("dislikes", t1.ID, http.StatusNoContent)
	put("dislikes", t1.ID, http.StatusNoContent) // idempotent
	put("dislikes", 999999, http.StatusNotFound)
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, a1.ID), &a1)
	if a1.Tracks[0].Liked || !a1.Tracks[0].Disliked {
		t.Fatalf("after dislike: %+v", a1.Tracks[0])
	}
	if n := len(list(admin, "/api/likes").Items); n != 0 {
		t.Fatalf("likes = %d", n)
	}
	put("likes", t1.ID, http.StatusNoContent)
	if p := list(admin, "/api/likes"); len(p.Items) != 1 || !p.Items[0].Liked || p.Items[0].Disliked {
		t.Fatalf("after like: %+v", p)
	}
	if n := len(list(admin, "/api/dislikes").Items); n != 0 {
		t.Fatalf("dislikes = %d", n)
	}

	// Paging, newest first, as for likes.
	put("dislikes", t1.ID, http.StatusNoContent)
	put("dislikes", t2.ID, http.StatusNoContent)
	p := list(admin, "/api/dislikes?limit=1")
	if len(p.Items) != 1 || p.Items[0].ID != t2.ID || !p.Items[0].Disliked || p.Next == "" {
		t.Fatalf("page 1 = %+v", p)
	}
	if p = list(admin, "/api/dislikes?limit=1&cursor="+p.Next); len(p.Items) != 1 || p.Items[0].ID != t1.ID || p.Next != "" {
		t.Fatalf("page 2 = %+v", p)
	}

	// Dislikes are per user.
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	if n := len(list(anna, "/api/dislikes").Items); n != 0 {
		t.Fatalf("anna dislikes = %d", n)
	}

	if res := send(t, admin, "DELETE", fmt.Sprintf("%s/api/dislikes/%d", srv.URL, t2.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("undislike: %d", res.StatusCode)
	}
	if n := len(list(admin, "/api/dislikes").Items); n != 1 {
		t.Fatalf("after undislike = %d", n)
	}
}

func TestPlaysAndLikes(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	admin := client

	var albums library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?limit=2", &albums)
	var a1, a2 library.AlbumDetail
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[0].ID), &a1)
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[1].ID), &a2)
	t1, t2 := a1.Tracks[0], a2.Tracks[0]

	// Likes are per user and show up on tracks.
	if res := send(t, admin, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, t1.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("like: %d", res.StatusCode)
	}
	send(t, admin, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, t1.ID), nil) // idempotent
	send(t, admin, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, t2.ID), nil)
	if res := send(t, admin, "PUT", srv.URL+"/api/likes/999999", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("like missing track: %d", res.StatusCode)
	}
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, a1.ID), &a1)
	if !a1.Tracks[0].Liked {
		t.Error("liked flag missing on album track")
	}

	var liked library.Page[library.Track]
	getJSON(t, srv.URL+"/api/likes?limit=1", &liked)
	if len(liked.Items) != 1 || liked.Items[0].ID != t2.ID || liked.Next == "" {
		t.Fatalf("liked page 1 = %+v", liked)
	}
	next := liked.Next
	liked = library.Page[library.Track]{}
	getJSON(t, srv.URL+"/api/likes?limit=1&cursor="+next, &liked)
	if len(liked.Items) != 1 || liked.Items[0].ID != t1.ID || liked.Next != "" {
		t.Fatalf("liked page 2 = %+v", liked)
	}

	// Another user doesn't see admin's likes.
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	var annaLikes library.Page[library.Track]
	if err := json.NewDecoder(send(t, anna, "GET", srv.URL+"/api/likes", nil).Body).Decode(&annaLikes); err != nil || len(annaLikes.Items) != 0 {
		t.Fatalf("anna likes = %+v %v", annaLikes, err)
	}

	if res := send(t, admin, "DELETE", fmt.Sprintf("%s/api/likes/%d", srv.URL, t2.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("unlike: %d", res.StatusCode)
	}
	liked = library.Page[library.Track]{}
	getJSON(t, srv.URL+"/api/likes", &liked)
	if len(liked.Items) != 1 {
		t.Fatalf("after unlike = %+v", liked)
	}

	// Plays: history newest first, recent albums without repeats.
	now := time.Now()
	for i, tr := range []library.Track{t1, t2, t1} {
		res := send(t, admin, "POST", srv.URL+"/api/plays", library.Play{
			TrackID: tr.ID, StartedAt: now.Add(time.Duration(i-3) * time.Minute), PlayedMS: 800, DurationMS: 1000, Context: []string{"playlist:3", "", "liked"}[i],
		})
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("record play: %d", res.StatusCode)
		}
	}
	if res := send(t, admin, "POST", srv.URL+"/api/plays", library.Play{TrackID: 0}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("play without track: %d", res.StatusCode)
	}
	var hist library.Page[library.HistoryItem]
	getJSON(t, srv.URL+"/api/plays?limit=2", &hist)
	if len(hist.Items) != 2 || hist.Items[0].Track.ID != t1.ID || hist.Items[1].Track.ID != t2.ID || hist.Next == "" {
		t.Fatalf("history = %+v", hist)
	}
	if hist.Items[0].Context != "liked" || hist.Items[1].Context != "" {
		t.Errorf("history contexts = %q, %q", hist.Items[0].Context, hist.Items[1].Context)
	}
	next = hist.Next
	hist = library.Page[library.HistoryItem]{}
	getJSON(t, srv.URL+"/api/plays?limit=2&cursor="+next, &hist)
	if len(hist.Items) != 1 || hist.Next != "" {
		t.Fatalf("history page 2 = %+v", hist)
	}
	var recent struct{ Items []library.Album }
	getJSON(t, srv.URL+"/api/plays/albums", &recent)
	if len(recent.Items) != 2 || recent.Items[0].ID != a1.ID {
		t.Fatalf("recent albums = %+v", recent.Items)
	}

	// Artist page: admin's own top songs; anna has no plays, so she sees everyone's.
	var artist library.ArtistDetail
	getJSON(t, fmt.Sprintf("%s/api/artists/%d", srv.URL, t1.Artist.ID), &artist)
	if artist.TopScope != "you" || len(artist.TopTracks) != 1 || artist.TopTracks[0].ID != t1.ID || artist.TrackCount != 1 {
		t.Fatalf("artist = %+v", artist)
	}
	var annaArtist library.ArtistDetail
	if err := json.NewDecoder(send(t, anna, "GET", fmt.Sprintf("%s/api/artists/%d", srv.URL, t1.Artist.ID), nil).Body).Decode(&annaArtist); err != nil {
		t.Fatal(err)
	}
	if annaArtist.TopScope != "everyone" || len(annaArtist.TopTracks) != 1 {
		t.Fatalf("anna artist = %+v", annaArtist)
	}
	var all struct{ Items []library.Track }
	getJSON(t, fmt.Sprintf("%s/api/artists/%d/tracks", srv.URL, t1.Artist.ID), &all)
	if len(all.Items) != 1 {
		t.Fatalf("artist tracks = %+v", all.Items)
	}
	if artist.AppearsOn == nil || a1.MoreByArtist == nil {
		t.Error("lists should be empty arrays, not null")
	}
}

func TestTrackLookup(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	admin := client

	var albums library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?limit=2", &albums)
	var a1, a2 library.AlbumDetail
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[0].ID), &a1)
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[1].ID), &a2)
	t1, t2 := a1.Tracks[0].ID, a2.Tracks[0].ID
	send(t, admin, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, t1), nil)

	lookup := func(ids []int64) []library.Track {
		t.Helper()
		res := send(t, admin, "POST", srv.URL+"/api/tracks/lookup", map[string]any{"ids": ids})
		if res.StatusCode != http.StatusOK {
			t.Fatalf("lookup: %d", res.StatusCode)
		}
		var out struct{ Items []library.Track }
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if out.Items == nil {
			t.Fatal("items is null")
		}
		return out.Items
	}
	got := lookup([]int64{t2, 999999, t1, t2})
	if len(got) != 3 || got[0].ID != t2 || got[1].ID != t1 || got[2].ID != t2 || !got[1].Liked || got[0].Liked {
		t.Fatalf("lookup = %+v", got)
	}
	if got := lookup([]int64{}); len(got) != 0 {
		t.Errorf("empty = %+v", got)
	}
	// The most IDs allowed, with the longest ones readJSON has to take.
	many := make([]int64, maxLookupIDs)
	for i := range many {
		many[i] = 9_999_999_999
	}
	many[len(many)-1] = t1
	if got := lookup(many); len(got) != 1 {
		t.Errorf("5000 ids = %d tracks", len(got))
	}
	if res := send(t, admin, "POST", srv.URL+"/api/tracks/lookup", map[string]any{"ids": make([]int64, maxLookupIDs+1)}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("too many ids: %d", res.StatusCode)
	}
	if res := send(t, newClient(t), "POST", srv.URL+"/api/tracks/lookup", map[string]any{"ids": []int64{t1}}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM tracks WHERE id = $1`, t2); err != nil {
		t.Fatal(err)
	}
	if got := lookup([]int64{t2, t1}); len(got) != 1 || got[0].ID != t1 {
		t.Errorf("after delete = %+v", got)
	}
}

func TestPlayReportedTwice(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	admin := client

	var albums library.Page[library.Album]
	getJSON(t, srv.URL+"/api/albums?limit=1", &albums)
	var a library.AlbumDetail
	getJSON(t, fmt.Sprintf("%s/api/albums/%d", srv.URL, albums.Items[0].ID), &a)
	id := a.Tracks[0].ID

	report := func(c *http.Client, at time.Time, played int, skipped bool) {
		t.Helper()
		res := send(t, c, "POST", srv.URL+"/api/plays", library.Play{
			TrackID: id, StartedAt: at, PlayedMS: played, DurationMS: 1000, Skipped: skipped,
		})
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("record play: %d", res.StatusCode)
		}
	}
	check := func(wantRows, wantPlayed int, wantSkipped bool) {
		t.Helper()
		var rows, played int
		var skipped bool
		if err := pool.QueryRow(context.Background(), `
			SELECT count(*), max(played_ms), bool_or(skipped) FROM plays`).Scan(&rows, &played, &skipped); err != nil {
			t.Fatal(err)
		}
		if rows != wantRows || played != wantPlayed || skipped != wantSkipped {
			t.Fatalf("rows %d played %d skipped %v, want %d %d %v", rows, played, skipped, wantRows, wantPlayed, wantSkipped)
		}
	}

	// Sub-microsecond digits don't get in the way of matching.
	at := time.Now().Add(-time.Minute).Truncate(time.Second).Add(123456789 * time.Nanosecond)
	report(admin, at, 300, true)
	report(admin, at, 950, false)
	check(1, 950, false)
	report(admin, at, 100, true) // a late, shorter report changes nothing
	check(1, 950, false)

	// Another start time, or another person, is another play.
	report(admin, at.Add(time.Millisecond), 200, false)
	check(2, 950, false)
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	report(anna, at, 200, false)
	check(3, 950, false)

	// Reports arriving together still make one play.
	var wg sync.WaitGroup
	together := at.Add(time.Second)
	for range 8 {
		wg.Go(func() {
			res, err := admin.Post(srv.URL+"/api/plays", "application/json", strings.NewReader(
				fmt.Sprintf(`{"trackId":%d,"startedAt":%q,"playedMs":500,"durationMs":1000}`, id, together.Format(time.RFC3339Nano))))
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
		})
	}
	wg.Wait()
	check(4, 950, false)

	// A replaced start time never matches.
	report(admin, time.Time{}, 400, false)
	report(admin, time.Time{}, 400, false)
	check(6, 950, false)
}
