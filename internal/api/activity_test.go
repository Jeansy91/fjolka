package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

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
			TrackID: tr.ID, StartedAt: now.Add(time.Duration(i-3) * time.Minute), PlayedMS: 800, DurationMS: 1000, Context: "test",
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
