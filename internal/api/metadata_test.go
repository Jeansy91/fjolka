package api

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/jeansy91/fjolka/internal/library"
)

func TestMetadataEndpoints(t *testing.T) {
	srv, pool := setup(t)
	loginAdmin(t, srv)
	ctx := context.Background()

	var st struct {
		Online, Running bool
		Albums, Artists struct{ Total, Matched, Unmatched, Pending int }
	}
	getJSON(t, srv.URL+"/api/metadata/status", &st)
	if st.Online || st.Running || st.Albums.Total != 5 || st.Albums.Pending != 5 || st.Artists.Total != 5 {
		t.Errorf("status: %+v", st)
	}

	// Online lookups are off in this setup.
	if res := send(t, client, "POST", srv.URL+"/api/metadata/match", map[string]bool{"retryUnmatched": true}); res.StatusCode != http.StatusConflict {
		t.Errorf("match while offline: %d", res.StatusCode)
	}
	if res := send(t, client, "POST", srv.URL+"/api/metadata/match", nil); res.StatusCode != http.StatusConflict {
		t.Errorf("match without body while offline: %d", res.StatusCode)
	}

	// IDs show up in the artist and album JSON.
	const rel, rg, art = "b4b0a0e5-1b2f-4a31-8d9d-1c1a8d9e0001", "b1392450-e666-3926-a536-22c65f834433", "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	var albumID, artistID int64
	if err := pool.QueryRow(ctx, `SELECT id, artist_id FROM albums ORDER BY id LIMIT 1`).Scan(&albumID, &artistID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE albums SET mbid = $2, release_group_mbid = $3 WHERE id = $1`, albumID, rel, rg); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE artists SET mbid = $2 WHERE id = $1`, artistID, art); err != nil {
		t.Fatal(err)
	}
	var album library.AlbumDetail
	getJSON(t, srv.URL+"/api/albums/"+strconv.FormatInt(albumID, 10), &album)
	if album.MBID == nil || *album.MBID != rel || album.ReleaseGroupMBID == nil || *album.ReleaseGroupMBID != rg {
		t.Errorf("album ids: %v %v", album.MBID, album.ReleaseGroupMBID)
	}
	var artist library.ArtistDetail
	getJSON(t, srv.URL+"/api/artists/"+strconv.FormatInt(artistID, 10), &artist)
	if artist.MBID == nil || *artist.MBID != art {
		t.Errorf("artist id: %v", artist.MBID)
	}
	if len(artist.Albums) == 0 || artist.Albums[0].MBID == nil {
		t.Errorf("artist's albums lack ids: %+v", artist.Albums)
	}
	var other library.AlbumDetail
	getJSON(t, srv.URL+"/api/albums/"+strconv.FormatInt(albumID+1, 10), &other)
	if other.MBID != nil {
		t.Errorf("album without id: %v", *other.MBID)
	}
}
