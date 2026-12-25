package acquisition

import (
	"context"
	"fmt"
	"testing"
)

// An album an admin deleted is not fetched by any automatic job; a person who
// asks for it gets it again.
func TestDeletedAlbumsAreOnlyFetchedOnRequest(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	d.freeAnna(t)
	d.configure(t)
	week := d.weeklyPicks(t, d.anna.ID, *d.now, 4)
	gone := pickID(0 + int(week.Unix()/86400)*10)
	d.exec(t, `INSERT INTO deleted_albums (release_group_mbid) VALUES ($1)`, gone)

	// The next pick takes its place.
	if err := d.svc.autoFetch(ctx, d.anna.ID, week); err != nil {
		t.Fatal(err)
	}
	if got, want := d.discoveryWanted(t, d.anna.ID), []string{"Album 1", "Album 2", "Album 3"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("auto fetch: %v, want %v", got, want)
	}
	a := Album{MBID: gone, Title: "Album 0", Artist: "Artist 0", PrimaryType: "Album"}
	if got, err := d.svc.QueueAlbums(ctx, d.anna.ID, []Album{a}); err != nil || len(got) != 0 {
		t.Errorf("playlist: %v %v", got, err)
	}
	if _, err := d.svc.CreateRequest(ctx, d.admin, KindAlbum, gone, false); err != nil {
		t.Fatal(err)
	}
	var wanted, deleted int
	if err := d.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM wanted_albums WHERE release_group_mbid = $1), (SELECT count(*) FROM deleted_albums)`, gone).Scan(&wanted, &deleted); err != nil {
		t.Fatal(err)
	}
	if wanted != 1 || deleted != 0 {
		t.Errorf("after the request: wanted %d, deleted %d", wanted, deleted)
	}
}

func TestDeletedAlbumsAreSkippedByReleaseChecks(t *testing.T) {
	e := newEnv(t, true)
	e.svc.releasePause = 0
	ctx := context.Background()
	e.exec(t, `INSERT INTO deleted_albums (release_group_mbid) VALUES ($1), ($2)`, kidA, newAlbum)

	// Older albums of a monitored artist.
	if _, err := e.svc.CreateRequest(ctx, e.admin, KindArtist, radiohead, true); err != nil {
		t.Fatal(err)
	}
	e.check(t)
	if got, want := e.wantedMBIDs(t), catalogRows(e.admin.ID, okc, amnesiac); got != want {
		t.Errorf("past: %s, want %s", got, want)
	}
	// A new release.
	e.mb.addGroup(newAlbum, "Fresh Album", "Album", "", "2026-12-20")
	*e.now = e.now.AddDate(0, 0, 7)
	e.check(t)
	if got, want := e.wantedMBIDs(t), catalogRows(e.admin.ID, okc, amnesiac); got != want {
		t.Errorf("new release: %s, want %s", got, want)
	}
}
