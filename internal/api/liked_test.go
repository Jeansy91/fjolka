package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/playlists"
)

func TestLikesWithoutPlaylist(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	ids := trackIDsOf(t, pool, 5)
	listedID, otherAlbum := ids[0], ids[1]
	// Make the second song the same one as the first, on another album.
	if _, err := pool.Exec(context.Background(), `
		UPDATE tracks SET title = o.title || ' - Remastered 2011', artist_id = o.artist_id, duration_ms = o.duration_ms + 1000,
		       album_id = (SELECT id FROM albums WHERE id <> o.album_id ORDER BY id LIMIT 1)
		  FROM tracks o WHERE o.id = $1 AND tracks.id = $2`, listedID, otherAlbum); err != nil {
		t.Fatal(err)
	}

	// filtered reads all pages of two songs each.
	filtered := func() []int64 {
		t.Helper()
		var out []int64
		cursor := ""
		for {
			var page library.Page[library.Track]
			getJSON(t, srv.URL+"/api/likes?playlist=none&limit=2&cursor="+cursor, &page)
			if page.Items == nil || len(page.Items) > 2 {
				t.Fatalf("page = %+v", page)
			}
			for _, tr := range page.Items {
				out = append(out, tr.ID)
			}
			if cursor = page.Next; cursor == "" {
				return out
			}
		}
	}
	check := func(step string, total int, want ...int64) {
		t.Helper()
		if got := filtered(); !slices.Equal(got, want) {
			t.Errorf("%s: filtered = %v, want %v", step, got, want)
		}
		var sum struct{ Total, WithoutPlaylist int }
		getJSON(t, srv.URL+"/api/likes/summary", &sum)
		if sum.Total != total || sum.WithoutPlaylist != len(want) {
			t.Errorf("%s: summary = %+v, want %d and %d", step, sum, total, len(want))
		}
	}

	check("nothing liked", 0)
	for _, id := range ids {
		if res := send(t, client, "PUT", fmt.Sprintf("%s/api/likes/%d", srv.URL, id), nil); res.StatusCode != http.StatusNoContent {
			t.Fatalf("like: %d", res.StatusCode)
		}
	}
	// Most recently liked first.
	check("no playlist", 5, ids[4], ids[3], ids[2], ids[1], ids[0])

	// Another person's public playlist does not count.
	admin := client
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	var theirs playlists.Playlist
	decodeBody(t, send(t, anna, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Anna", "trackIds": ids}), &theirs)
	if res := send(t, anna, "PATCH", fmt.Sprintf("%s/api/playlists/%d", srv.URL, theirs.ID), map[string]any{"public": true}); res.StatusCode != http.StatusOK {
		t.Fatalf("publish: %d", res.StatusCode)
	}
	check("public playlist of somebody else", 5, ids[4], ids[3], ids[2], ids[1], ids[0])

	// A playlist imported from the favorites of a service only mirrors the likes.
	var mirror playlists.Playlist
	decodeBody(t, send(t, admin, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Liked Songs", "trackIds": ids}), &mirror)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO playlist_imports (user_id, playlist_id, provider, like_songs, favorites)
		SELECT user_id, id, 'spotify', true, true FROM playlists WHERE id = $1`, mirror.ID); err != nil {
		t.Fatal(err)
	}
	check("imported favorites", 5, ids[4], ids[3], ids[2], ids[1], ids[0])

	// The song counts from either album, and also twice in two playlists.
	var mine playlists.Playlist
	decodeBody(t, send(t, admin, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Mix", "trackIds": []int64{otherAlbum, ids[3]}}), &mine)
	send(t, admin, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Again", "trackIds": []int64{ids[3]}})
	check("in own playlists", 5, ids[4], ids[2])

	var all library.Page[library.Track]
	getJSON(t, srv.URL+"/api/likes", &all)
	if len(all.Items) != 5 {
		t.Errorf("unfiltered = %d songs", len(all.Items))
	}

	// Removing it from the playlist brings both likes of the song back.
	if res := send(t, admin, "DELETE", fmt.Sprintf("%s/api/playlists/%d/tracks/0?trackId=%d", srv.URL, mine.ID, otherAlbum), nil); res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		t.Fatalf("remove: %d", res.StatusCode)
	}
	check("removed", 5, ids[4], ids[2], ids[1], ids[0])

	// Everything sorted: an empty list, not the unfiltered one.
	send(t, admin, "POST", srv.URL+"/api/playlists", map[string]any{"name": "Rest", "trackIds": ids})
	check("all sorted", 5)

	if res := send(t, admin, "GET", srv.URL+"/api/likes?playlist=some", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid filter: %d", res.StatusCode)
	}
}
