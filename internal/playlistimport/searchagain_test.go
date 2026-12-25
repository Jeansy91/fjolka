package playlistimport

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

func (e *env) searchAgain(user, id int64) {
	e.t.Helper()
	if err := e.svc.SearchAgain(context.Background(), user, id); err != nil {
		e.t.Fatal(err)
	}
	e.run()
}

func (e *env) requested(id int64) bool {
	e.t.Helper()
	var v bool
	if err := e.pool.QueryRow(context.Background(), `SELECT search_requested FROM playlist_imports WHERE id = $1`, id).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func TestSearchAgainAsksMusicBrainzAnew(t *testing.T) {
	e := newEnv(t)
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song B", "Band", 200)}}, CreateOptions{})
	e.run()
	e.mb.answers = []mbAnswer{{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))}}

	// A young answer is kept: repeated clicks cost no request.
	*e.clock = e.clock.Add(30 * time.Minute)
	e.searchAgain(e.anna, imp.ID)
	if got := e.statuses(imp.ID); !slices.Equal(got, []string{"not_found"}) || e.mb.count() != 1 {
		t.Fatalf("young cache: %v, %d queries", got, e.mb.count())
	}
	*e.clock = e.clock.Add(time.Hour)
	e.searchAgain(e.anna, imp.ID)
	if got := e.statuses(imp.ID); !slices.Equal(got, []string{"missing"}) || e.mb.count() != 2 {
		t.Errorf("second try: %v, %d queries", got, e.mb.count())
	}
}

func TestSearchAgainLoadsMissingAlbumsOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.acq.can[e.anna] = true
	e.mb.answers = []mbAnswer{{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))}}
	src := Source{Name: "L", Tracks: []SourceTrack{st("Song B", "Band", 200), st("Song C", "Band", 200)}}
	e.prov.set(src, nil)
	imp, err := e.svc.Create(ctx, e.anna, "fake:l", CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.run()
	if err := e.svc.SearchAgain(ctx, e.bob, imp.ID); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("another person: %v", err)
	}
	if len(e.acq.retried) != 0 || e.requested(imp.ID) {
		t.Errorf("another person changed something: %v", e.acq.retried)
	}

	// Song C is found only now, after the albums known so far were offered.
	e.mb.answers = append(e.mb.answers, mbAnswer{`"Song C"`, recordings(recording(recC, "Song C", "Band", 200000, rgTwo+"|Album C||Album|2002"))})
	*e.clock = e.clock.Add(2 * time.Hour)
	e.searchAgain(e.anna, imp.ID)
	if got := strings.Join(e.statuses(imp.ID), ","); got != "queued,queued" {
		t.Fatalf("statuses %s", got)
	}
	if got := e.acq.queuedTitles(); !slices.Equal(got, []string{"Album B", "Album C"}) {
		t.Errorf("queued %v", got)
	}
	if len(e.acq.retried) != 1 || !slices.Equal(e.acq.retried[0], []string{rgOne}) {
		t.Errorf("retried %v", e.acq.retried)
	}
	if e.requested(imp.ID) {
		t.Error("request still open")
	}

	// A song that is missing later is not loaded: the switch is off.
	e.mb.answers = append(e.mb.answers, mbAnswer{`"Song D"`, recordings(recording("dddddddd-0000-4000-8000-000000000009", "Song D", "Band", 200000, rgN(9)+"|Album D||Album|2003"))})
	src.Tracks = append(src.Tracks, st("Song D", "Band", 200))
	e.prov.set(src, nil)
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.RunOnce(ctx)
	e.run()
	if got := strings.Join(e.statuses(imp.ID), ","); got != "queued,queued,missing" || len(e.acq.queued) != 2 {
		t.Errorf("later song: %s, %v", got, e.acq.queuedTitles())
	}
}

func TestSearchAgainWithoutTheRightToLoad(t *testing.T) {
	e := newEnv(t)
	e.mb.answers = []mbAnswer{{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))}}
	imp := e.create(e.bob, Source{Name: "L", Tracks: []SourceTrack{st("Song B", "Band", 200)}}, CreateOptions{FetchMissing: true})
	e.run()
	e.searchAgain(e.bob, imp.ID)
	if len(e.acq.queued) != 0 || len(e.acq.retried) != 0 || e.requested(imp.ID) {
		t.Errorf("queued %v retried %v", e.acq.queuedTitles(), e.acq.retried)
	}
}

func TestSearchAgainKeepsMatchedAndRemovedSongs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.song("Band", "Song A", "Album A", 200000, "", "")
	e.song("Band", "Song E", "Album A", 200000, "", "")
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song A", "Band", 200), st("Song E", "Band", 200), st("Song B", "Band", 200)}}, CreateOptions{})
	e.run()
	if _, err := e.pool.Exec(ctx, `UPDATE playlist_import_tracks SET status = 'removed' WHERE import_id = $1 AND position = 1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SearchAgain(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.statuses(imp.ID), ","); got != "matched,removed,pending" {
		t.Errorf("statuses %s", got)
	}
}

// Also not when somebody asks for the missing songs of a list; a wish for the
// album itself lifts that.
func TestSearchAgainLeavesDeletedAlbumsOut(t *testing.T) {
	e := newEnv(t)
	e.acq.can[e.anna] = true
	e.mb.answers = []mbAnswer{
		{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))},
		{`"Song C"`, recordings(recording(recC, "Song C", "Band", 200000, rgTwo+"|Album C||Album|2002"))},
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO deleted_albums (release_group_mbid) VALUES ($1)`, rgOne); err != nil {
		t.Fatal(err)
	}
	imp := e.create(e.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song B", "Band", 200), st("Song C", "Band", 200)}}, CreateOptions{})
	e.run()
	e.searchAgain(e.anna, imp.ID)
	if got := e.acq.queuedTitles(); !slices.Equal(got, []string{"Album C"}) {
		t.Errorf("queued %v", got)
	}
	if e.requested(imp.ID) {
		t.Error("request still open")
	}
}
