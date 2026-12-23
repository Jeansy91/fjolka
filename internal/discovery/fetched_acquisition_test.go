package discovery

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/settings"
)

// Wishes are made through the acquisition service, so that its statuses and
// sources are what freshFetched reads; later ones are set on its rows, where
// the schema refuses words it doesn't know.
func TestFreshFetchedFollowsAcquisition(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	acq := acquisition.New(acquisition.Options{Pool: f.pool, Settings: settings.New(f.pool)})
	wish := func(i int) (mbid string, trackID int64) {
		t.Helper()
		mbid = fmt.Sprintf("e%07d-0000-4000-8000-000000000000", i)
		// An album in the catalog needs no MusicBrainz.
		f.exec(`INSERT INTO catalog_release_groups (mbid, title) VALUES ($1, 'Album')`, mbid)
		if _, err := acq.CreateRequest(ctx, acquisition.Actor{ID: f.user, Admin: true}, acquisition.KindAlbum, mbid, false); err != nil {
			t.Fatal(err)
		}
		a := f.artist(fmt.Sprintf("Wished %d", i), "Rock", 2024)
		f.exec(`UPDATE albums SET release_group_mbid = $2::uuid WHERE artist_id = $1`, a, mbid)
		return mbid, f.tracks(a, fmt.Sprintf("Wished %d", i), 1)[0]
	}
	var want, not []int64
	for i, c := range []struct {
		status, source string // "" leaves what acquisition set
		fresh          bool
	}{
		{"imported", "", true}, // a request
		{"imported", "new_release", true},
		{"imported", "discovery", true},
		{"imported", "catalog", false},
		{"imported", "playlist", false},
		{"", "", false},
		{"searching", "", false},
		{"downloading", "", false},
		{"failed", "", false},
	} {
		mbid, track := wish(i)
		if c.status != "" {
			f.exec(`UPDATE wanted_albums SET status = $2 WHERE release_group_mbid = $1`, mbid, c.status)
		}
		if c.source != "" {
			f.exec(`UPDATE wanted_albums SET source = $2 WHERE release_group_mbid = $1`, mbid, c.source)
		}
		if c.fresh {
			want = append(want, track)
		} else {
			not = append(not, track)
		}
	}

	got, err := f.eng.freshFetched(ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range want {
		if _, ok := got[id]; !ok {
			t.Errorf("track %d should be fresh", id)
		}
	}
	for _, id := range not {
		if _, ok := got[id]; ok {
			t.Errorf("track %d should not be fresh", id)
		}
	}
}
