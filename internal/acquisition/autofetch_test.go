package acquisition

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func pickID(i int) string { return fmt.Sprintf("d%07d-0000-4000-8000-000000000000", i) }

// weeklyPicks puts n picks (positions 0..n-1) on the person's list of the week of at.
func (d *dlEnv) weeklyPicks(t *testing.T, userID int64, at time.Time, n int) time.Time {
	t.Helper()
	week := weekStart(at)
	for i := range n {
		d.exec(t, `INSERT INTO weekly_picks (user_id, week, position, artist_mbid, artist_name, release_group_mbid, title, primary_type, first_release_date, via_name)
			VALUES ($1, $2::date, $3, $4::uuid, $5, $4::uuid, $6, 'Album', '2001', 'Radiohead')`,
			userID, week, i, pickID(i+int(week.Unix()/86400)*10), fmt.Sprintf("Artist %d", i), fmt.Sprintf("Album %d", i))
	}
	return week
}

func (d *dlEnv) discoveryWanted(t *testing.T, userID int64) []string {
	t.Helper()
	rows, err := d.pool.Query(context.Background(), `SELECT title FROM wanted_albums WHERE source = 'discovery' AND requested_by = $1 ORDER BY title`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func (d *dlEnv) freeAnna(t *testing.T) {
	t.Helper()
	never, zero := ApprovalNever, 0
	if err := d.svc.SetSettings(context.Background(), &never, &zero); err != nil {
		t.Fatal(err)
	}
}

func TestAutoFetchLoadsThreeAlbumsPerWeek(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	d.freeAnna(t)
	week := d.weeklyPicks(t, d.anna.ID, *d.now, 6)

	// Without Prowlarr and a download client nothing is loaded.
	if err := d.svc.autoFetch(ctx, d.anna.ID, week); err != nil {
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.anna.ID); len(got) != 0 {
		t.Fatalf("not configured: %v", got)
	}
	d.configure(t)

	// The first pick is in the library now, the second is wanted by somebody else already: both are skipped.
	d.libraryAlbum(t, "Artist 0", "", "Album 0", pickID(0+int(week.Unix()/86400)*10))
	d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, requested_by) VALUES ($1, 'Album 1', 'Artist 1', $2)`, pickID(1+int(week.Unix()/86400)*10), d.admin.ID)
	if err := d.svc.autoFetch(ctx, d.anna.ID, week); err != nil {
		t.Fatal(err)
	}
	want := []string{"Album 2", "Album 3", "Album 4"}
	if got := d.discoveryWanted(t, d.anna.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("first run: %v, want %v", got, want)
	}
	var primary, date, status string
	if err := d.pool.QueryRow(ctx, `SELECT primary_type, first_release_date, status FROM wanted_albums WHERE title = 'Album 2'`).Scan(&primary, &date, &status); err != nil || primary != "Album" || date != "2001" || status != "wanted" {
		t.Errorf("wanted row: %q %q %q %v", primary, date, status, err)
	}
	var requests int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM requests`).Scan(&requests); err != nil || requests != 0 {
		t.Errorf("auto-fetch made %d requests", requests)
	}

	// A rebuild of the list the same week doesn't load more.
	if err := d.svc.autoFetch(ctx, d.anna.ID, week); err != nil {
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.anna.ID); len(got) != 3 {
		t.Errorf("second run: %v", got)
	}

	// Next week brings three more.
	*d.now = d.now.Add(7 * 24 * time.Hour)
	d.exec(t, `UPDATE wanted_albums SET added_at = $1 WHERE source = 'discovery'`, d.now.Add(-6*24*time.Hour))
	next := d.weeklyPicks(t, d.anna.ID, *d.now, 5)
	d.exec(t, `UPDATE weekly_picks SET title = 'Next ' || title WHERE week = $1::date`, next)
	if err := d.svc.autoFetch(ctx, d.anna.ID, next); err != nil {
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.anna.ID); len(got) != 6 {
		t.Errorf("next week: %v", got)
	}
}

func TestAutoFetchNeedsNoLimitsAndTheSwitch(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	d.configure(t)
	week := d.weeklyPicks(t, d.anna.ID, *d.now, 4)
	count := func() int { return len(d.discoveryWanted(t, d.anna.ID)) }
	run := func() {
		t.Helper()
		if err := d.svc.autoFetch(ctx, d.anna.ID, week); err != nil {
			t.Fatal(err)
		}
	}
	info := func() Info {
		in, err := d.svc.Info(ctx, d.anna)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}

	// Default rules: requests need approval.
	run()
	if count() != 0 || info().AutoFetch {
		t.Fatalf("approval needed: %d, autoFetch %v", count(), info().AutoFetch)
	}
	// Approval is off but there is a weekly quota.
	never, five := ApprovalNever, 5
	if err := d.svc.SetSettings(ctx, &never, &five); err != nil {
		t.Fatal(err)
	}
	run()
	if count() != 0 || info().AutoFetch {
		t.Fatalf("quota: %d, autoFetch %v", count(), info().AutoFetch)
	}
	// A personal override of the person frees them from both.
	zero := 0
	d.exec(t, `UPDATE users SET request_approval = 'never', request_weekly_quota = 0 WHERE id = $1`, d.anna.ID)
	if !info().AutoFetch {
		t.Error("no limits: autoFetch should be on")
	}
	// The person's own switch.
	d.exec(t, `UPDATE users SET discovery_fetch = false WHERE id = $1`, d.anna.ID)
	run()
	if count() != 0 {
		t.Fatalf("switch off: %d", count())
	}
	if !info().AutoFetch {
		t.Error("eligibility does not depend on the switch")
	}
	d.exec(t, `UPDATE users SET discovery_fetch = true WHERE id = $1`, d.anna.ID)
	// Default rules free of limits are enough as well, and a person who doesn't exist is ignored.
	d.exec(t, `UPDATE users SET request_approval = NULL, request_weekly_quota = NULL WHERE id = $1`, d.anna.ID)
	if err := d.svc.SetSettings(ctx, &never, &zero); err != nil {
		t.Fatal(err)
	}
	if err := d.svc.autoFetch(ctx, 9999, week); err != nil {
		t.Fatal(err)
	}
	run()
	if count() != 3 {
		t.Fatalf("eligible: %d", count())
	}
}

func TestAutoFetchAdminAlwaysQualifies(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	d.configure(t) // default rules: members need approval, admins don't
	week := d.weeklyPicks(t, d.admin.ID, *d.now, 5)
	if err := d.svc.autoFetch(ctx, d.admin.ID, week); err != nil {
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.admin.ID); len(got) != 3 {
		t.Errorf("admin: %v", got)
	}
}

func TestBuildWeeklyLoadsNewMusic(t *testing.T) {
	d := newDLEnv(t)
	ctx := context.Background()
	d.freeAnna(t)
	d.configure(t)
	a := d.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	d.libraryTracks(t, a, "flac", 900)
	var tid, arID int64
	if err := d.pool.QueryRow(ctx, `SELECT t.id, t.artist_id FROM tracks t WHERE t.album_id = $1 LIMIT 1`, a).Scan(&tid, &arID); err != nil {
		t.Fatal(err)
	}
	d.exec(t, `INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'Radiohead', 'x', $3, 1, 1, false)`, d.anna.ID, tid, *d.now)
	for i := range 5 {
		mbid := fmt.Sprintf("7%07d-1111-4111-8111-111111111111", i)
		d.exec(t, `INSERT INTO artist_similarity (artist_id, source, similar_key, similar_mbid, similar_name, score) VALUES ($1, 'listenbrainz', $2::text, $2::uuid, $3, 0.9)`, arID, mbid, fmt.Sprint("Match ", i))
		d.exec(t, `INSERT INTO catalog_artists (mbid, name, discography_fetched_at) VALUES ($1::uuid, $1::text, now())`, mbid)
		d.catalogGroup(t, fmt.Sprintf("8%07d-2222-4222-8222-222222222222", i), mbid, fmt.Sprint("Match ", i), fmt.Sprint("Record ", i), "Album", "2001", nil, 0)
	}
	if err := d.svc.BuildWeekly(ctx, d.anna.ID); err != nil {
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.anna.ID); len(got) != autoFetchPerWeek {
		t.Fatalf("after the list was made: %v", got)
	}
	// The list shows them as wanted.
	w, err := d.svc.Weekly(ctx, d.anna.ID)
	if err != nil {
		t.Fatal(err)
	}
	wanted := 0
	for _, it := range w.Items {
		if it.Status == StatusWanted {
			wanted++
		}
	}
	if wanted != autoFetchPerWeek {
		t.Errorf("weekly status: %+v", w.Items)
	}
	if err := d.svc.BuildWeekly(ctx, d.anna.ID); err != nil { // rebuild
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.anna.ID); len(got) != autoFetchPerWeek {
		t.Errorf("after a rebuild: %v", got)
	}
}

func TestArrivalsIncludeLoadedMusic(t *testing.T) {
	e := newEnv(t, true)
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by, source) VALUES ($1, 'OK Computer', 'Radiohead', 'imported', $2, 'discovery')`, okc, e.anna.ID)
	e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, imported_at) VALUES ($1, 'x', 'g', 'torrent', 'imported', $2)`, okc, e.now.Add(-24*time.Hour))
	got, err := e.svc.Arrivals(context.Background(), e.anna.ID)
	if err != nil || len(got) != 1 || got[0].Source != SourceDiscovery {
		t.Errorf("arrivals: %+v %v", got, err)
	}
}
