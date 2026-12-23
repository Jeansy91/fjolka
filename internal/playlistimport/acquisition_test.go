package playlistimport

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/settings"
)

// The tests here read what the acquisition module writes: wishes are made
// through its service, and later statuses are set on the rows it made, where
// the schema refuses words it doesn't know.

// wish asks for an album as a person would; an admin's wish is approved at once.
func (e *env) wish(user int64, admin bool, group string) acquisition.Request {
	e.t.Helper()
	// An album in the catalog needs no MusicBrainz.
	e.exec(`INSERT INTO catalog_release_groups (mbid, title) VALUES ($1, 'Album') ON CONFLICT DO NOTHING`, group)
	acq := acquisition.New(acquisition.Options{Pool: e.pool, Settings: settings.New(e.pool)})
	r, err := acq.CreateRequest(context.Background(), acquisition.Actor{ID: user, Admin: admin}, acquisition.KindAlbum, group, false)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func TestGroupStatesFollowAcquisition(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.wish(e.anna, false, rgN(1))
	e.wish(e.bob, true, rgN(2))
	// Requested, then wanted without the request being decided: wanted wins.
	e.wish(e.anna, false, rgN(3))
	acq := acquisition.New(acquisition.Options{Pool: e.pool, Settings: settings.New(e.pool)})
	if _, err := acq.QueueAlbums(ctx, e.bob, []acquisition.Album{{MBID: rgN(3), Title: "Album"}}); err != nil {
		t.Fatal(err)
	}
	// The library wins over a wish.
	e.wish(e.bob, true, rgN(4))
	e.song("Band", "Song", "Album", 1000, rgN(4), "")
	// A rejected request is nothing.
	if _, err := acq.Decide(ctx, e.bob, e.wish(e.anna, false, rgN(5)).ID, false, ""); err != nil {
		t.Fatal(err)
	}
	// A wanted album counts whatever its status is.
	e.wish(e.bob, true, rgN(6))
	e.exec(`UPDATE wanted_albums SET status = 'failed' WHERE release_group_mbid = $1`, rgN(6))

	states, err := e.svc.groupStates(ctx, []string{rgN(1), rgN(2), rgN(3), rgN(4), rgN(5), rgN(6), rgN(7)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for id, s := range states {
		got[id] = s.status
	}
	want := map[string]string{
		rgN(1): acquisition.StatusRequested, rgN(2): acquisition.StatusWanted, rgN(3): acquisition.StatusWanted,
		rgN(4): acquisition.StatusLibrary, rgN(6): acquisition.StatusWanted,
	}
	if !maps.Equal(got, want) {
		t.Errorf("states %v, want %v", got, want)
	}
}

func TestSyncWantedFollowsAcquisition(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// "" leaves the status as acquisition sets it.
	statuses := []string{"", "searching", "downloading", "imported", "failed"}
	imp := e.gapImport(2 * len(statuses))
	for i, status := range statuses {
		e.wish(e.bob, true, rgN(i+1))
		if status != "" {
			e.exec(`UPDATE wanted_albums SET status = $2 WHERE release_group_mbid = $1`, rgN(i+1), status)
		}
		// One missing and one queued row for each.
		e.setRow(imp.ID, i, `status = 'missing', release_group_mbid = $3::uuid`, rgN(i+1))
		e.setRow(imp.ID, len(statuses)+i, `status = 'queued', release_group_mbid = $3::uuid`, rgN(i+1))
	}
	if err := e.svc.syncWanted(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{StatusQueued, StatusQueued, StatusQueued, StatusMissing, StatusMissing}
	want = append(want, want...)
	if got := e.statuses(imp.ID); !slices.Equal(got, want) {
		t.Errorf("statuses %v, want %v", got, want)
	}
}

func TestGapsFollowAcquisition(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	cases := []struct{ wanted, download, want string }{
		// The download in progress counts, not a newer one that failed.
		{"", "queued", GapDownloading},
		{"", "downloading", GapDownloading},
		{"", "completed", GapImporting},
		{"", "importing", GapImporting},
		{"", "import_blocked", GapFailed},
		{"", "", GapWanted},
		{"searching", "", GapSearching},
		{"downloading", "", GapDownloading},
		{"imported", "", GapImporting},
		{"failed", "", GapFailed},
	}
	imp := e.gapImport(len(cases) + 1)
	for i, c := range cases {
		e.wish(e.bob, true, rgN(i+1))
		if c.wanted != "" {
			e.exec(`UPDATE wanted_albums SET status = $2 WHERE release_group_mbid = $1`, rgN(i+1), c.wanted)
		}
		if c.download != "" {
			e.exec(`INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, created_at) VALUES ($1, 'Album', 'a', 'torrent', $2, now() - interval '1 hour')`, rgN(i+1), c.download)
			e.exec(`INSERT INTO downloads (release_group_mbid, title, guid, protocol, status) VALUES ($1, 'Album', 'b', 'torrent', 'failed')`, rgN(i+1))
		}
		e.setRow(imp.ID, i, `status = 'queued', release_group_mbid = $3::uuid`, rgN(i+1))
	}
	e.wish(e.anna, false, rgN(99))
	e.setRow(imp.ID, len(cases), `status = 'missing', release_group_mbid = $3::uuid`, rgN(99))

	page, err := e.svc.Gaps(ctx, e.anna, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != len(cases)+1 {
		t.Fatalf("%+v", page)
	}
	for i, c := range cases {
		if got := page.Items[i].State; got != c.want {
			t.Errorf("wanted %q download %q: %s, want %s", c.wanted, c.download, got, c.want)
		}
	}
	if got := page.Items[len(cases)].State; got != GapRequested {
		t.Errorf("requested: %s", got)
	}
}
