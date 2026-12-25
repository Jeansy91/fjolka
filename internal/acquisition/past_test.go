package acquisition

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPastAlbums(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	groups := []groupRef{
		gref("old", "Album", "2001-06-05"),
		gref("year", "Album", "2026"),
		gref("ep", "EP", "1998"),
		gref("live", "Album", "2001", "Live"),
		gref("compilation", "Album", "2002", "Compilation"),
		gref("single", "Single", "1999"),
		gref("undated", "Album", ""),
		gref("future", "Album", "2027-03-01"),
		gref("owned", "Album", "2003"),
		gref("late", "Album", "1995"),
		gref("event", "Album", "2026-12-01"),
	}
	owned := map[string]bool{titleKey("Owned (Deluxe Edition)"): true}
	known := []string{"old", "year", "ep", "owned"}
	events := []groupRef{gref("event", "Album", "2026-12-01")}
	for _, c := range []struct {
		name       string
		first, eps bool
		want       string
	}{
		{"first", true, false, "old,year,late,event"},
		{"first with EPs", true, true, "old,year,ep,late,event"},
		{"later: only late additions", false, false, "late"},
		{"later with EPs: known EPs stay out", false, true, "late"},
	} {
		if got := ids(pastAlbums(groups, known, events, c.first, c.eps, owned, now)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

const compAlbum = "19392450-e666-3926-a536-22c65f834433"

// catalogRows are the wanted albums as wantedMBIDs shows them.
func catalogRows(by int64, mbids ...string) string {
	out := make([]string, len(mbids))
	for i, m := range mbids {
		out[i] = m + ":catalog:" + itoa(by)
	}
	return strings.Join(out, " ")
}

func (e *env) check(t *testing.T) {
	t.Helper()
	if err := e.svc.CheckReleases(context.Background(), radiohead); err != nil {
		t.Fatal(err)
	}
}

func (e *env) monitored(t *testing.T) Monitored {
	t.Helper()
	list, err := e.svc.MonitoredArtists(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("monitored: %+v %v", list, err)
	}
	return list[0]
}

func TestPastRequestQueuesOlderAlbums(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.mb.addGroup(compAlbum, "The Best Of", "Album", `["Compilation"]`, "2008-06-02")
	e.mb.addGroup(futureAlb, "Next Spring", "Album", "", "2027-03-01")

	req, err := e.svc.CreateRequest(ctx, e.admin, KindArtist, radiohead, true)
	if err != nil || req.Status != RequestApproved || !req.Past {
		t.Fatalf("request: %+v %v", req, err)
	}
	if m := e.monitored(t); !m.MonitorPast || !m.PastPending {
		t.Errorf("monitored: %+v", m)
	}
	e.check(t)
	// Not the live album, the compilation, the single, the EP (setting off), the upcoming or the undated one.
	if got, want := e.wantedMBIDs(t), catalogRows(e.admin.ID, okc, kidA, amnesiac); got != want {
		t.Errorf("wanted: %s, want %s", got, want)
	}
	if m := e.monitored(t); !m.MonitorPast || m.PastPending {
		t.Errorf("monitored after check: %+v", m)
	}
	d, err := e.svc.Discography(ctx, radiohead, DiscographyOptions{})
	if err != nil || !d.Artist.MonitorPast {
		t.Errorf("artist: %+v %v", d.Artist, err)
	}

	// An album somebody removed isn't added again; a late addition of an old record is.
	if err := e.svc.RemoveWanted(ctx, kidA); err != nil {
		t.Fatal(err)
	}
	e.mb.addGroup(lateOld, "Archive Find", "Album", "", "2012-04-02")
	e.check(t)
	if got, want := e.wantedMBIDs(t), catalogRows(e.admin.ID, lateOld, okc, amnesiac); got != want {
		t.Errorf("second check: %s, want %s", got, want)
	}
}

func TestPastSkipsLibraryAndFollowsEPSetting(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	e.libraryAlbum(t, "Radiohead", radiohead, "Amnesiac (Collector's Edition)", "") // matched by title
	if _, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{AutoEPs: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.admin, KindArtist, radiohead, true); err != nil {
		t.Fatal(err)
	}
	e.check(t)
	if got, want := e.wantedMBIDs(t), catalogRows(e.admin.ID, ep, okc); got != want {
		t.Errorf("wanted: %s, want %s", got, want)
	}
}

func TestWithoutPastNothingIsQueued(t *testing.T) {
	e := newEnv(t, true)
	req, err := e.svc.CreateRequest(context.Background(), e.admin, KindArtist, radiohead, false)
	if err != nil || req.Past {
		t.Fatalf("request: %+v %v", req, err)
	}
	e.check(t)
	e.check(t)
	if got := e.wantedMBIDs(t); got != "" {
		t.Errorf("wanted: %s", got)
	}
	if m := e.monitored(t); m.MonitorPast || m.PastPending {
		t.Errorf("monitored: %+v", m)
	}
}

func TestSetMonitorPast(t *testing.T) {
	e := newEnv(t, true)
	e.svc.releasePause = 0
	ctx := context.Background()
	if err := e.svc.SetMonitorPast(ctx, radiohead, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("not monitored: %v", err)
	}
	e.monitor(t, radiohead, "Radiohead", true)
	e.check(t)

	// Checked just now, but the older albums are due right away, once.
	if err := e.svc.SetMonitorPast(ctx, radiohead, true); err != nil {
		t.Fatal(err)
	}
	e.svc.releasePass(ctx)
	if got, want := e.wantedMBIDs(t), catalogRows(e.admin.ID, okc, kidA, amnesiac); got != want {
		t.Fatalf("switched on: %s, want %s", got, want)
	}
	browses := e.mb.count("browse")
	e.svc.releasePass(ctx)
	if n := e.mb.count("browse"); n != browses {
		t.Errorf("checked again: %d, then %d browses", browses, n)
	}
	// Already on: nothing is queued again.
	if err := e.svc.SetMonitorPast(ctx, radiohead, true); err != nil {
		t.Fatal(err)
	}
	if m := e.monitored(t); m.PastPending {
		t.Errorf("on twice: %+v", m)
	}

	for _, off := range []func() error{
		func() error { return e.svc.SetMonitorPast(ctx, radiohead, false) },
		func() error { return e.svc.RemoveMonitored(ctx, radiohead) },
	} {
		e.exec(t, `DELETE FROM wanted_albums`)
		e.exec(t, `DELETE FROM requests`)
		e.exec(t, `UPDATE monitored_artists SET monitor_past = true, past_loaded_at = now()`)
		const (
			waiting, searching, failed = "aaaaaaaa-0000-4000-8000-000000000001", "aaaaaaaa-0000-4000-8000-000000000002", "aaaaaaaa-0000-4000-8000-000000000003"
			downloading, imported      = "bbbbbbbb-0000-4000-8000-000000000001", "bbbbbbbb-0000-4000-8000-000000000002"
			upgrade, asked, other      = "bbbbbbbb-0000-4000-8000-000000000003", "bbbbbbbb-0000-4000-8000-000000000004", "bbbbbbbb-0000-4000-8000-000000000005"
		)
		for _, w := range []struct {
			mbid, status, source string
			upgrade              bool
		}{
			{waiting, "wanted", "catalog", false}, {searching, "searching", "catalog", false}, {failed, "failed", "catalog", false},
			{downloading, "downloading", "catalog", false}, {imported, "imported", "catalog", false},
			{upgrade, "wanted", "catalog", true}, {asked, "wanted", "catalog", false}, {other, "wanted", "new_release", false},
		} {
			e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, status, source, upgrade) VALUES ($1, 'x', $2, $3, $4, $5)`,
				w.mbid, radiohead, w.status, w.source, w.upgrade)
		}
		e.exec(t, `INSERT INTO requests (user_id, kind, release_group_mbid, title, status) VALUES ($1, 'album', $2, 'x', 'approved')`, e.anna.ID, asked)
		if err := off(); err != nil {
			t.Fatal(err)
		}
		var left []string
		if err := e.pool.QueryRow(ctx, `SELECT array_agg(release_group_mbid::text ORDER BY release_group_mbid) FROM wanted_albums`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if got, want := strings.Join(left, ","), strings.Join([]string{downloading, imported, upgrade, asked, other}, ","); got != want {
			t.Errorf("left: %s, want %s", got, want)
		}
	}
}

func TestPastRequestWithQuotaWaitsForAdmin(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	never, quota := ApprovalNever, 5
	if err := e.svc.SetSettings(ctx, &never, &quota); err != nil {
		t.Fatal(err)
	}
	req, err := e.svc.CreateRequest(ctx, e.anna, KindArtist, radiohead, true)
	if err != nil || req.Status != RequestPending || !req.Past {
		t.Fatalf("with quota: %+v %v", req, err)
	}
	if req, err = e.svc.Decide(ctx, e.admin.ID, req.ID, true, ""); err != nil || !req.Past {
		t.Fatalf("approve: %+v %v", req, err)
	}
	if m := e.monitored(t); !m.MonitorPast || !m.PastPending {
		t.Errorf("monitored: %+v", m)
	}

	// Without a quota, or without past, "never" approves right away.
	for _, c := range []struct {
		quota int
		past  bool
	}{{0, true}, {5, false}} {
		e.exec(t, `DELETE FROM requests`)
		e.exec(t, `DELETE FROM monitored_artists`)
		if err := e.svc.SetSettings(ctx, &never, &c.quota); err != nil {
			t.Fatal(err)
		}
		req, err := e.svc.CreateRequest(ctx, e.anna, KindArtist, radiohead, c.past)
		if err != nil || req.Status != RequestApproved {
			t.Errorf("quota %d past %v: %+v %v", c.quota, c.past, req, err)
		}
		if m := e.monitored(t); m.MonitorPast != c.past {
			t.Errorf("quota %d past %v: %+v", c.quota, c.past, m)
		}
	}
}

func TestOlderAlbumsAreSearchedLast(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	add := func(mbid, source, date string, age time.Duration) {
		e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, source, first_release_date, added_at) VALUES ($1, 'x', $2, $3, $4)`,
			mbid, source, date, e.now.Add(-age))
	}
	add(okc, "catalog", "1997-05-21", time.Hour)
	add(amnesiac, "catalog", "2001-06-05", time.Hour)
	add(kidA, "catalog", "2000-10-02", time.Hour)
	add(newAlbum, "request", "1990", time.Minute) // added last, still first
	var order []string
	for {
		claimed, ok, err := e.svc.claimSearch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if err := e.svc.searchAlbum(ctx, claimed); err != nil {
			t.Fatal(err)
		}
		var mbid string
		if err := e.pool.QueryRow(ctx, `SELECT release_group_mbid::text FROM wanted_albums WHERE status_detail <> '' AND NOT release_group_mbid::text = ANY($1)`,
			nonNil(order)).Scan(&mbid); err != nil {
			t.Fatal(err)
		}
		order = append(order, mbid)
	}
	if got, want := strings.Join(order, ","), strings.Join([]string{newAlbum, amnesiac, kidA, okc}, ","); got != want {
		t.Errorf("order: %s, want %s", got, want)
	}
}

func TestApprovedWishTakesOverOlderAlbum(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	var wishes []Request
	for _, mbid := range []string{okc, kidA, amnesiac} {
		r, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, mbid, false)
		if err != nil || r.Status != RequestPending {
			t.Fatalf("wish: %+v %v", r, err)
		}
		wishes = append(wishes, r)
	}
	// Queued while the wishes wait: one waiting, one imported, one from another source.
	for _, w := range []struct{ mbid, status, source string }{
		{okc, "wanted", "catalog"}, {kidA, "imported", "catalog"}, {amnesiac, "wanted", "new_release"},
	} {
		e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, status, source, requested_by) VALUES ($1, 'x', $2, $3, $4)`,
			w.mbid, w.status, w.source, e.admin.ID)
	}
	// The imported one has arrived; one that left the library would be wished again.
	e.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	for _, r := range wishes {
		if _, err := e.svc.Decide(ctx, e.admin.ID, r.ID, true, ""); err != nil {
			t.Fatal(err)
		}
	}
	want := okc + ":request:" + itoa(e.anna.ID) + " " + kidA + ":catalog:" + itoa(e.admin.ID) + " " + amnesiac + ":new_release:" + itoa(e.admin.ID)
	if got := e.wantedMBIDs(t); got != want {
		t.Errorf("wanted: %s, want %s", got, want)
	}
}

func TestPlaylistTakesOverOlderAlbum(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	for _, w := range []struct{ mbid, status, source string }{
		{okc, "wanted", "catalog"}, {kidA, "imported", "catalog"}, {amnesiac, "wanted", "request"},
	} {
		e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, status, source, requested_by) VALUES ($1, 'x', $2, $3, $4)`,
			w.mbid, w.status, w.source, e.admin.ID)
	}
	on, err := e.svc.QueueAlbums(ctx, e.anna.ID, []Album{{MBID: okc, Title: "a"}, {MBID: kidA, Title: "b"}, {MBID: amnesiac, Title: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(on)
	if got, want := strings.Join(on, ","), okc+","+amnesiac; got != want {
		t.Errorf("on the way: %s, want %s", got, want)
	}
	want := okc + ":playlist:" + itoa(e.anna.ID) + " " + kidA + ":catalog:" + itoa(e.admin.ID) + " " + amnesiac + ":request:" + itoa(e.admin.ID)
	if got := e.wantedMBIDs(t); got != want {
		t.Errorf("wanted: %s, want %s", got, want)
	}
}

func TestSharedOlderAlbumIsHandedOver(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.monitor(t, radiohead, "Radiohead", true)
	e.monitor(t, otherMBID, "Other", true)
	e.exec(t, `UPDATE monitored_artists SET monitor_past = true, past_loaded_at = now()`)
	e.exec(t, `UPDATE monitored_artists SET added_by = $1 WHERE artist_mbid = $2`, e.anna.ID, otherMBID)
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_mbids) VALUES ($1, 'Shared', ARRAY[$2, $3]::uuid[])`, okc, radiohead, otherMBID)
	for _, mbid := range []string{okc, kidA} {
		e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, source, requested_by) VALUES ($1, 'x', $2, 'catalog', $3)`,
			mbid, radiohead, e.admin.ID)
	}

	if err := e.svc.SetMonitorPast(ctx, radiohead, false); err != nil {
		t.Fatal(err)
	}
	if got, want := e.wantedMBIDs(t), catalogRows(e.anna.ID, okc); got != want {
		t.Errorf("after the first: %s, want %s", got, want)
	}
	var artist string
	if err := e.pool.QueryRow(ctx, `SELECT artist_mbid::text FROM wanted_albums`).Scan(&artist); err != nil || artist != otherMBID {
		t.Errorf("artist: %s %v", artist, err)
	}
	if err := e.svc.RemoveMonitored(ctx, otherMBID); err != nil {
		t.Fatal(err)
	}
	if got := e.wantedMBIDs(t); got != "" {
		t.Errorf("after the second: %s", got)
	}
}
