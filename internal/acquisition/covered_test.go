package acquisition

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/cleanup"
)

// epRelease is a release of an EP with its tracks, each 200 seconds long.
func epRelease(status string, titles ...string) string {
	tracks := make([]string, len(titles))
	for i, title := range titles {
		tracks[i] = fmt.Sprintf(`{"title":%q,"length":200000,"recording":{"id":"%08d-0000-4000-8000-000000000000"}}`, title, i+900)
	}
	return fmt.Sprintf(`{"id":"r","status":%q,%s,"media":[{"track-count":%d,"tracks":[%s]}]}`, status, credit(), len(tracks), strings.Join(tracks, ","))
}

// newCoveredEnv has an album with the songs One and Two in the library, and
// downloads set up.
func newCoveredEnv(t *testing.T) *dlEnv {
	t.Helper()
	d := newDLEnv(t)
	d.configure(t)
	c, err := cleanup.New(context.Background(), cleanup.Options{Pool: d.pool})
	if err != nil {
		t.Fatal(err)
	}
	d.svc.SetCoveredBy(c.CoveredBy)
	album := d.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	d.catalogGroup(t, okc, radiohead, "Radiohead", "OK Computer", "Album", "1997", nil, 0)
	d.exec(t, `INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, track_no, format, codec, duration_ms, search_key)
		SELECT '/music/' || n, 1, 1, (ARRAY['One', 'Two'])[n], al.id, al.artist_id, n, 'mp3', 'MP3', 201000, 'x'
		  FROM albums al, generate_series(1, 2) n WHERE al.id = $1`, album)
	return d
}

func (d *dlEnv) wantEP(t *testing.T, source string) {
	t.Helper()
	d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, source, added_at)
		VALUES ($1, 'An EP', $2, 'Radiohead', 'EP', $3, $4)`, ep, radiohead, source, *d.now)
}

// epState is the state of the wish for the EP ("" when there is none) and
// whether it is noted as skipped.
func (d *dlEnv) epState(t *testing.T) (wish string, skipped bool) {
	t.Helper()
	if err := d.pool.QueryRow(context.Background(), `SELECT
		coalesce((SELECT status || ' ' || status_detail || ' ' || search_attempts FROM wanted_albums WHERE release_group_mbid = $1), ''),
		EXISTS (SELECT 1 FROM skipped_eps WHERE release_group_mbid = $1)`, ep).Scan(&wish, &skipped); err != nil {
		t.Fatal(err)
	}
	return wish, skipped
}

func TestCoveredEPsAreNotDownloaded(t *testing.T) {
	const searched = "wanted no_results 1"
	on := epRelease("Official", "One", "Two")
	for _, c := range []struct {
		name     string
		source   string
		releases []string
		prepare  func(t *testing.T, d *dlEnv)
		wish     string // "" means it is skipped
		asked    int    // requests for the releases
	}{
		{"all songs on the album", SourceNewRelease, []string{on, on}, nil, "", 1},
		{"older EP", SourceCatalog, []string{on, epRelease("Promotion", "Other")}, nil, "", 1},
		{"for the mixes", SourceDiscovery, []string{on}, nil, "", 1},
		{"one song missing", SourceNewRelease, []string{epRelease("Official", "One", "Three")}, nil, searched, 1},
		{"an edition with a bonus track", SourceNewRelease, []string{on, epRelease("Official", "One", "Two", "Bonus")}, nil, searched, 1},
		{"no tracks", SourceNewRelease, []string{epRelease("Official")}, nil, searched, 1},
		{"no releases", SourceNewRelease, nil, nil, searched, 1},
		{"a request", SourceRequest, []string{on}, nil, searched, 0},
		{"a playlist", SourcePlaylist, []string{on}, nil, searched, 0},
		{"switched off", SourceNewRelease, []string{on}, func(t *testing.T, d *dlEnv) {
			off := false
			if _, err := d.svc.SetReleaseSettings(context.Background(), ReleaseInput{SkipCoveredEPs: &off}); err != nil {
				t.Fatal(err)
			}
		}, searched, 0},
		{"nothing of the artist", SourceNewRelease, []string{on}, func(t *testing.T, d *dlEnv) { d.exec(t, `DELETE FROM tracks`); d.exec(t, `DELETE FROM albums`) }, searched, 0},
		{"MusicBrainz down", SourceNewRelease, []string{on}, func(_ *testing.T, d *dlEnv) { d.mb.setDown(true) }, "wanted search_error 0", 0},
		{"an album is on its way", SourceNewRelease, []string{on}, func(t *testing.T, d *dlEnv) {
			d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, primary_type, status) VALUES ($1, 'Kid A', $2, 'Album', 'downloading')`, kidA, radiohead)
		}, "wanted waits_for_album 0", 0},
		{"the album is not found", SourceNewRelease, []string{on}, func(t *testing.T, d *dlEnv) {
			d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, primary_type, search_attempts, next_search_at) VALUES ($1, 'Kid A', $2, 'Album', 3, $3)`,
				kidA, radiohead, d.now.Add(time.Hour))
		}, "", 1},
		{"waited long enough", SourceNewRelease, []string{on}, func(t *testing.T, d *dlEnv) {
			d.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, primary_type, status) VALUES ($1, 'Kid A', $2, 'Album', 'downloading')`, kidA, radiohead)
			d.advance(8 * 24 * time.Hour)
		}, "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newCoveredEnv(t)
			d.mb.releases = map[string][]string{ep: c.releases}
			d.wantEP(t, c.source)
			if c.prepare != nil {
				c.prepare(t, d)
			}
			d.run(t)
			wish, skipped := d.epState(t)
			if wish != c.wish || skipped != (c.wish == "") || d.mb.count("releases") != c.asked {
				t.Errorf("wish %q, skipped %v, asked %d", wish, skipped, d.mb.count("releases"))
			}
		})
	}
}

// A skipped EP is listed with its albums, stays away from automatic jobs, and
// comes back when an admin loads it or somebody asks for it.
func TestSkippedEPs(t *testing.T) {
	d := newCoveredEnv(t)
	ctx := context.Background()
	d.mb.releases = map[string][]string{ep: {epRelease("Official", "Two", "One")}}
	skip := func() {
		t.Helper()
		d.wantEP(t, SourceNewRelease)
		d.run(t)
	}
	skip()
	list, err := d.svc.SkippedEPs(ctx)
	if err != nil || len(list) != 1 || list[0].MBID != ep || list[0].Title != "An EP" || list[0].Artist != "Radiohead" ||
		len(list[0].Albums) != 1 || list[0].Albums[0].Title != "OK Computer" || list[0].Albums[0].ID == 0 || list[0].SkippedAt.IsZero() {
		t.Fatalf("list: %+v %v", list, err)
	}

	// Older albums and new releases of a monitored artist.
	autoEPs := true
	if _, err := d.svc.SetReleaseSettings(ctx, ReleaseInput{AutoEPs: &autoEPs}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.svc.CreateRequest(ctx, d.admin, KindArtist, radiohead, true); err != nil {
		t.Fatal(err)
	}
	d.check(t)
	d.exec(t, `INSERT INTO release_events (release_group_mbid, artist_mbid, artist_name, title, primary_type, first_release_date)
		VALUES ($1, $2, 'Radiohead', 'An EP', 'EP', '2000-01-01') ON CONFLICT (release_group_mbid) DO UPDATE SET handled_at = NULL, first_release_date = '2000-01-01'`, ep, radiohead)
	if _, err := d.svc.handleReleaseEvents(ctx); err != nil {
		t.Fatal(err)
	}
	// A weekly list: the next pick takes its place.
	d.freeAnna(t)
	week := d.weeklyPicks(t, d.anna.ID, *d.now, 4)
	d.exec(t, `UPDATE weekly_picks SET release_group_mbid = $1 WHERE position = 0`, ep)
	if err := d.svc.autoFetch(ctx, d.anna.ID, week); err != nil {
		t.Fatal(err)
	}
	if got := d.discoveryWanted(t, d.anna.ID); len(got) != autoFetchPerWeek {
		t.Errorf("auto fetch: %v", got)
	}
	if wish, _ := d.epState(t); wish != "" {
		t.Fatalf("wanted again: %q", wish)
	}

	// Loading it anyway.
	if err := d.svc.LoadSkippedEP(ctx, d.admin.ID, ep); err != nil {
		t.Fatal(err)
	}
	if wish, skipped := d.epState(t); wish != "wanted  0" || skipped {
		t.Fatalf("loaded: %q %v", wish, skipped)
	}
	if err := d.svc.LoadSkippedEP(ctx, d.admin.ID, ep); !errors.Is(err, ErrNotFound) {
		t.Errorf("twice: %v", err)
	}
	d.exec(t, `DELETE FROM wanted_albums WHERE release_group_mbid <> $1`, ep)
	d.run(t)
	if wish, skipped := d.epState(t); wish != "wanted no_results 1" || skipped {
		t.Errorf("searched: %q %v", wish, skipped)
	}

	// A request for a skipped EP.
	d.exec(t, `DELETE FROM wanted_albums`)
	skip()
	if _, err := d.svc.CreateRequest(ctx, d.admin, KindAlbum, ep, false); err != nil {
		t.Fatal(err)
	}
	if wish, skipped := d.epState(t); wish != "wanted  0" || skipped {
		t.Errorf("requested: %q %v", wish, skipped)
	}
}

// Somebody who asks for an EP that is waiting to be loaded automatically takes
// it over, so it is not skipped.
func TestAskingForAWaitingEPTakesItOver(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	wish, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, ep, false)
	if err != nil {
		t.Fatal(err)
	}
	wanted := func() {
		t.Helper()
		e.exec(t, `DELETE FROM wanted_albums`)
		e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, primary_type, source, requested_by) VALUES ($1, 'x', 'EP', 'new_release', $2)`, ep, e.admin.ID)
	}
	wanted()
	if _, err := e.svc.Decide(ctx, e.admin.ID, wish.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if got, want := e.wantedMBIDs(t), ep+":request:"+itoa(e.anna.ID); got != want {
		t.Errorf("approved: %s, want %s", got, want)
	}
	wanted()
	e.exec(t, `INSERT INTO skipped_eps (release_group_mbid) VALUES ($1)`, ep)
	if _, err := e.svc.QueueAlbums(ctx, e.anna.ID, []Album{{MBID: ep, Title: "x", PrimaryType: "EP"}}); err != nil {
		t.Fatal(err)
	}
	if got, want := e.wantedMBIDs(t), ep+":playlist:"+itoa(e.anna.ID); got != want {
		t.Errorf("playlist: %s, want %s", got, want)
	}
	var skipped int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM skipped_eps`).Scan(&skipped); err != nil || skipped != 0 {
		t.Errorf("still listed as skipped: %d %v", skipped, err)
	}
}
