package playlistimport

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jeansy91/fjolka/internal/library"
)

func TestGapStateMapping(t *testing.T) {
	for _, c := range []struct {
		status, wanted, download string
		request                  bool
		want                     string
	}{
		{StatusPending, "", "", false, GapMatching},
		{StatusUnresolved, "", "", false, GapMatching},
		{StatusMatched, "", "", false, GapMatching},
		{StatusNotFound, "", "", false, GapNotFound},
		{StatusMissing, "", "", false, GapMissing},
		{StatusMissing, "", "", true, GapRequested},
		{StatusQueued, "wanted", "", false, GapWanted},
		{StatusQueued, "searching", "", false, GapSearching},
		{StatusQueued, "downloading", "queued", false, GapDownloading},
		{StatusQueued, "downloading", "downloading", false, GapDownloading},
		{StatusQueued, "downloading", "completed", false, GapImporting},
		{StatusQueued, "downloading", "importing", false, GapImporting},
		{StatusQueued, "downloading", "import_blocked", false, GapFailed},
		{StatusQueued, "imported", "imported", false, GapImporting},
		{StatusQueued, "failed", "failed", false, GapFailed},
		{StatusQueued, "wanted", "failed", false, GapWanted},
		{StatusMissing, "failed", "failed", true, GapRequested},
		{StatusMissing, "", "failed", false, GapFailed},
		{StatusQueued, "", "", false, GapMissing},
	} {
		if got := gapState(c.status, c.wanted, c.download, c.request); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// gapEnv makes an import of n songs (positions 0..n-1) and sets the rows by hand.
func (e *env) gapImport(n int) Import {
	e.t.Helper()
	var tracks []SourceTrack
	for i := 0; i < n; i++ {
		tracks = append(tracks, st(fmt.Sprintf("Song %d", i), "Band", 200))
	}
	return e.create(e.anna, Source{Name: "L", Tracks: tracks}, CreateOptions{})
}

func (e *env) setRow(importID int64, pos int, q string, args ...any) {
	e.t.Helper()
	args = append([]any{importID, pos}, args...)
	if _, err := e.pool.Exec(context.Background(), `UPDATE playlist_import_tracks SET `+q+` WHERE import_id = $1 AND position = $2`, args...); err != nil {
		e.t.Fatal(err)
	}
}

func TestGapsAnchors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	imp := e.gapImport(7)
	a := e.song("Band", "A", "Al", 200000, "", "")
	c := e.song("Band", "C", "Al", 200000, "", "")
	// 0 missing, 1 A in place, 2 removed, 3 not_found, 4 matched but not inserted, 5 C in place, 6 pending
	for pos, q := range map[int]string{0: `status = 'missing'`, 2: `status = 'removed'`, 3: `status = 'not_found'`, 6: `status = 'pending'`} {
		e.setRow(imp.ID, pos, q)
	}
	e.setRow(imp.ID, 1, `status = 'matched', inserted = true, song_id = $3`, a)
	e.setRow(imp.ID, 4, `status = 'matched', inserted = false, song_id = $3`, e.song("Band", "D", "Al", 200000, "", ""))
	e.setRow(imp.ID, 5, `status = 'matched', inserted = true, song_id = $3`, c)

	page, err := e.svc.Gaps(ctx, e.anna, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	type anchor struct {
		pos         int
		after, next *int64
		state       string
	}
	want := []anchor{{0, nil, &a, GapMissing}, {3, &a, &c, GapNotFound}, {4, &a, &c, GapMatching}, {6, &c, nil, GapMatching}}
	if page.Total != 4 || len(page.Items) != len(want) {
		t.Fatalf("%+v", page)
	}
	eq := func(x, y *int64) bool { return (x == nil && y == nil) || (x != nil && y != nil && *x == *y) }
	for i, w := range want {
		g := page.Items[i]
		if g.Position != w.pos || !eq(g.AfterSong, w.after) || !eq(g.BeforeSong, w.next) || g.State != w.state {
			t.Errorf("gap %d: %+v, want %+v", i, g, w)
		}
	}
	if page.Items[0].Title != "Song 0" || page.Items[0].Artists[0] != "Band" {
		t.Errorf("%+v", page.Items[0])
	}

	// Nobody else sees them.
	if _, err := e.svc.Gaps(ctx, e.bob, imp.ID); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("other person: %v", err)
	}
	if _, err := e.svc.Gaps(ctx, e.anna, imp.ID+99); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

func TestGapsStates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	imp := e.gapImport(6)
	rg := func(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-00000000010%d", i) }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 0 missing + pending request, 1 queued/wanted, 2 queued/searching, 3 queued/downloading 42 %, 4 queued/failed, 5 missing, no request
	for i := 0; i < 6; i++ {
		status := "queued"
		if i == 0 || i == 5 {
			status = "missing"
		}
		e.setRow(imp.ID, i, `status = $3, release_group_mbid = $4::uuid, rg_title = 'Album', rg_artist = 'Band', rg_type = 'Album'`, status, rg(i))
	}
	for i, w := range map[int]string{1: "wanted", 2: "searching", 3: "downloading", 4: "failed"} {
		exec(`INSERT INTO wanted_albums (release_group_mbid, title, status) VALUES ($1, 'Album', $2)`, rg(i), w)
	}
	exec(`INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, progress) VALUES ($1, 'Album', 'g', 'torrent', 'downloading', 0.42)`, rg(3))
	exec(`INSERT INTO requests (user_id, kind, release_group_mbid, title) VALUES ($1, 'album', $2, 'Album')`, e.anna, rg(0))
	// A request of somebody else doesn't count.
	exec(`INSERT INTO requests (user_id, kind, release_group_mbid, title) VALUES ($1, 'album', $2, 'Album')`, e.bob, rg(5))

	page, err := e.svc.Gaps(ctx, e.anna, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{GapRequested, GapWanted, GapSearching, GapDownloading, GapFailed, GapMissing}
	if len(page.Items) != len(want) {
		t.Fatalf("%+v", page)
	}
	for i, w := range want {
		if g := page.Items[i]; g.State != w || g.ReleaseGroup == nil || g.ReleaseGroup.MBID != rg(i) || g.ReleaseGroup.Title != "Album" {
			t.Errorf("gap %d: %+v, want %s", i, g, w)
		}
	}
	if p := page.Items[3].Progress; p != 0.42 {
		t.Errorf("progress %v", p)
	}
	if page.Items[2].Progress != 0 {
		t.Error("progress only while downloading")
	}

	// The download is done: importing; then the song arrives and the gap is gone.
	exec(`UPDATE downloads SET status = 'importing'`)
	page, _ = e.svc.Gaps(ctx, e.anna, imp.ID)
	if page.Items[3].State != GapImporting || page.Items[3].Progress != 0 {
		t.Errorf("%+v", page.Items[3])
	}
}
