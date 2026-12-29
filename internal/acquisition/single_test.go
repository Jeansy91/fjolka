package acquisition

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/prowlarr"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

func TestLooksLikeSingle(t *testing.T) {
	cand := func(tracks, ms int) ImportCandidate {
		c := ImportCandidate{Tracks: tracks}
		for range tracks {
			c.Rows = append(c.Rows, ImportRow{LengthMS: ms})
		}
		return c
	}
	const min3 = 3 * 60 * 1000
	missing := []Reason{{Code: ReasonMissingTracks}}
	ep := []ImportCandidate{cand(6, min3)}
	cases := []struct {
		name    string
		primary string
		lengths []int
		cands   []ImportCandidate
		reasons []Reason
		want    bool
	}{
		{"one track of an EP", "EP", []int{min3}, ep, missing, true},
		{"three tracks of an album", "album", []int{min3, min3, min3}, []ImportCandidate{cand(10, min3)}, missing, true},
		{"low confidence", "Album", []int{min3}, ep, []Reason{{Code: ReasonLowConfidence}}, true},
		{"candidate without lengths", "EP", []int{14 * 60 * 1000}, []ImportCandidate{cand(6, 0)}, missing, true},
		{"single wanted", "Single", []int{min3}, ep, missing, false},
		{"type unknown", "", []int{min3}, ep, missing, false},
		{"four files", "Album", []int{min3, min3, min3, min3}, []ImportCandidate{cand(12, min3)}, missing, false},
		{"more than half", "EP", []int{min3, min3, min3}, []ImportCandidate{cand(5, min3)}, missing, false},
		{"a small release exists", "EP", []int{min3}, []ImportCandidate{cand(6, min3), cand(3, min3)}, missing, false},
		{"no candidate", "EP", []int{min3}, nil, missing, false},
		{"length unknown", "EP", []int{min3, 0}, ep, missing, false},
		{"whole album in one file", "Album", []int{40 * 60 * 1000}, []ImportCandidate{cand(10, 0)}, missing, false},
		{"long for the release", "EP", []int{10 * 60 * 1000}, ep, missing, false},
		{"other reason", "EP", []int{min3}, ep, []Reason{{Code: ReasonExtraFiles}}, false},
		{"unreadable", "EP", []int{min3}, ep, []Reason{{Code: ReasonMissingTracks}, {Code: ReasonUnreadable}}, false},
	}
	for _, c := range cases {
		rep := &ImportReport{Files: len(c.lengths), lengths: c.lengths, Candidates: c.cands, Reasons: c.reasons}
		if got := looksLikeSingle(c.primary, rep); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

var sixTracks = []mbTrack{{"Airbag", 1000}, {"Paranoid Android", 1000}, {"Karma Police", 1000}, {"Lucky", 1000}, {"No Surprises", 1000}, {"Electioneering", 1000}}

// newSingleEnv wants a six track release group of the given primary type.
func newSingleEnv(t *testing.T, primary string) *importEnv {
	t.Helper()
	e := newImportEnv(t, mbRelease(stdMBID, "", sixTracks))
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.exec(t, `UPDATE wanted_albums SET primary_type = $1`, primary)
	e.prowlarr.set(okcQuery, e.postA(), e.postB())
	return e
}

func TestSingleIsDeletedAtOnce(t *testing.T) {
	e := newSingleEnv(t, "EP")
	ctx := context.Background()
	e.run(t)
	e.finish(t, "a", okcOne)
	e.run(t)

	e.rows(t, map[string]string{"guid-1": "failed single", "guid-2": "queued"})
	if got := e.deleted(); !slices.Equal(got, []string{torrentHash("a") + ":true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
	if rev, err := e.svc.ImportReview(ctx); err != nil || len(rev) != 0 {
		t.Errorf("review: %+v %v", rev, err)
	}

	// The posting stays blocked, also at another indexer and after a retry.
	e.exec(t, `UPDATE downloads SET status = 'failed', error = 'gone' WHERE guid = 'guid-2'`)
	e.exec(t, `UPDATE wanted_albums SET status = 'failed'`)
	if err := e.svc.Retry(ctx, okcMBID, true); err != nil {
		t.Fatal(err)
	}
	bl, err := e.svc.blocklist(ctx, okcMBID)
	if err != nil || !bl.has(prowlarr.Release{IndexerID: 1, GUID: "guid-1"}) ||
		!bl.has(prowlarr.Release{IndexerID: 7, GUID: "x", Title: "Radiohead - OK Computer (1997) [FLAC]", Size: 320 * mb}) {
		t.Errorf("blocklist: %+v %v", bl, err)
	}
}

func TestNotASingle(t *testing.T) {
	five := map[string]string{"01 airbag.flac": "Airbag", "02 paranoid android.flac": "Paranoid Android",
		"03 karma police.flac": "Karma Police", "04 lucky.flac": "Lucky", "05 no surprises.flac": "No Surprises"}
	for _, c := range []struct {
		name, primary, want string
		files               map[string]string
	}{
		{"incomplete album", "Album", "set_aside misfit", five},
		// The postings are no singles by size: nothing is left, the misfit goes to review.
		{"single wanted", "Single", "import_blocked", okcOne},
		{"whole album in one file", "Album", "set_aside misfit", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newSingleEnv(t, "Album")
			e.keepIncomplete(t) // what is no single is judged without that rule
			e.run(t)
			// The type is read when importing; a Single wish would reject the postings.
			e.exec(t, `UPDATE wanted_albums SET primary_type = $1`, c.primary)
			if c.files != nil {
				e.finish(t, "a", c.files)
			} else { // six seconds, as long as the release
				dir := filepath.Join(e.dl, "one")
				testaudio.WriteWith(t, filepath.Join(dir, "album.flac"), map[string]string{"title": "OK Computer", "artist": "radiohead"}, "-af", "apad=pad_dur=5")
				e.qb.update(torrentHash("a"), map[string]any{"state": "stalledUP", "progress": 1.0, "content_path": dir})
			}
			e.run(t)
			want := map[string]string{"guid-1": c.want}
			if c.primary != "Single" {
				want["guid-2"] = "queued"
			}
			e.rows(t, want)
			if len(e.deleted()) != 0 {
				t.Errorf("deleted: %v", e.deleted())
			}
		})
	}
}

func TestSingleChosenByHandGoesToReview(t *testing.T) {
	e := newSingleEnv(t, "EP")
	ctx := context.Background()
	if _, err := e.svc.SearchAlbum(ctx, okcMBID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Grab(ctx, okcMBID, 1, "guid-1"); err != nil {
		t.Fatal(err)
	}
	e.finish(t, "a", okcOne)
	e.run(t)
	e.rows(t, map[string]string{"guid-1": "import_blocked"})
}

func TestSinglesAreLimited(t *testing.T) {
	for _, aside := range []bool{false, true} {
		e := newSingleEnv(t, "Album")
		for i := range maxDropped - 1 {
			e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, error) VALUES ($1, 't', $2, 'torrent', 'failed', 'single')`,
				okcMBID, "old-"+itoa(int64(i)))
		}
		if aside {
			e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, error) VALUES ($1, 't', 'aside', 'torrent', 'set_aside', 'misfit')`, okcMBID)
		}
		e.run(t)
		e.finish(t, "a", okcOne)
		e.run(t)
		w := e.wanted(t, okcMBID)
		if aside {
			e.rows(t, map[string]string{"aside": "import_blocked", "guid-1": "failed single"})
			if w.Status != "downloading" {
				t.Errorf("wanted: %+v", w)
			}
		} else {
			e.rows(t, map[string]string{"guid-1": "failed single"})
			if w.Status != "wanted" || w.Detail != "only_rejected" || w.NextSearchAt == nil || w.NextSearchAt.Sub(*e.now) != 30*time.Minute {
				t.Errorf("wanted: %+v", w)
			}
		}
		if n := e.qb.addedCount(); n != 1 {
			t.Errorf("releases sent: %d", n)
		}
	}
}

func TestRemovedAlbumCanBeWishedAgain(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.exec(t, `UPDATE wanted_albums SET status = 'imported', source = 'playlist', requested_by = NULL, search_attempts = 3`)
	if st, err := AlbumStates(ctx, e.pool, []string{okcMBID}); err != nil || len(st) != 0 {
		t.Errorf("states: %v %v", st, err)
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := e.svc.checkDuplicate(ctx, tx, KindAlbum, okcMBID); err != nil {
		t.Fatalf("wish: %v", err)
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO requests (user_id, kind, title, release_group_mbid) VALUES ($1, 'album', 'OK Computer', $2) RETURNING id`,
		e.anna.ID, okcMBID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := apply(ctx, tx, id); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT status = 'wanted' AND source = 'request' AND requested_by = $1 AND search_attempts = 0 AND NOT upgrade AND next_search_at IS NULL FROM wanted_albums`,
		e.anna.ID).Scan(&ok); err != nil || !ok {
		t.Errorf("not wanted again: %v", err)
	}
}

func TestLooksIncomplete(t *testing.T) {
	const min3 = 3 * 60 * 1000
	// cand is a release of 3 minute tracks of which the files cover have, plus
	// extra files without a track; ms 0 leaves the lengths unknown.
	cand := func(tracks, have, extra, ms int) ImportCandidate {
		c := ImportCandidate{Tracks: tracks, Missing: tracks - have, Extra: extra}
		for i := range tracks {
			r := ImportRow{LengthMS: ms}
			if i < have {
				r.File = "f"
			}
			c.Rows = append(c.Rows, r)
		}
		return c
	}
	files := func(n, ms int) []int { return slices.Repeat([]int{ms}, n) }
	missing := []Reason{{Code: ReasonMissingTracks}}
	with := func(code string) []Reason { return []Reason{{Code: ReasonMissingTracks}, {Code: code}} }
	five := []ImportCandidate{cand(6, 5, 0, min3)}
	cases := []struct {
		name    string
		lengths []int
		cands   []ImportCandidate
		reasons []Reason
		want    bool
	}{
		{"one track missing", files(5, min3), five, missing, true},
		{"with low confidence", files(5, min3), five, with(ReasonLowConfidence), true},
		{"with extra files", files(6, min3), []ImportCandidate{cand(10, 5, 1, min3)}, with(ReasonExtraFiles), true},
		{"with fewer tracks", files(5, min3), five, with(ReasonFewerTracks), true},
		{"other reason only", files(5, min3), five, []Reason{{Code: ReasonLowConfidence}}, false},
		{"unreadable", files(5, min3), five, with(ReasonUnreadable), false},
		{"no audio", files(5, min3), five, with(ReasonNoAudio), false},
		{"no lengths", files(5, min3), five, with(ReasonNoLengths), false},
		{"disc mismatch", files(5, min3), five, with(ReasonDiscMismatch), false},
		{"not better", files(5, min3), five, with(ReasonNotBetter), false},
		{"not a misfit reason", files(5, min3), five, with(ReasonTargetExists), false},
		{"no candidate", files(5, min3), nil, missing, false},
		{"as many extra as missing", files(6, min3), []ImportCandidate{cand(6, 5, 1, min3)}, missing, false},
		{"one candidate may be another edition", files(5, min3), []ImportCandidate{cand(6, 5, 0, min3), cand(4, 3, 2, min3)}, missing, false},
		{"whole album in one file", files(1, 6*min3), []ImportCandidate{cand(6, 1, 0, min3)}, missing, false},
		{"joined tracks", []int{2 * min3, min3, min3, min3, min3}, five, missing, false},
		{"release length unknown", files(5, min3), []ImportCandidate{cand(6, 5, 0, 0)}, missing, true},
		{"release length unknown, long file", []int{min3, 20 * 60 * 1000}, []ImportCandidate{cand(6, 2, 0, 0)}, missing, false},
		{"one file length unknown", []int{min3, min3, min3, min3, 0}, five, missing, true},
		{"file length unknown, long file", []int{0, 20 * 60 * 1000}, []ImportCandidate{cand(6, 2, 0, min3)}, missing, false},
		{"no file length known", files(5, 0), five, missing, false},
	}
	for _, c := range cases {
		rep := &ImportReport{Files: len(c.lengths), lengths: c.lengths, Candidates: c.cands, Reasons: c.reasons}
		if got := looksIncomplete(rep); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

var fiveOfSix = map[string]string{"01 airbag.flac": "Airbag", "02 paranoid android.flac": "Paranoid Android",
	"03 karma police.flac": "Karma Police", "04 lucky.flac": "Lucky", "05 no surprises.flac": "No Surprises"}

func TestIncompleteIsDeletedAtOnce(t *testing.T) {
	e := newSingleEnv(t, "Album")
	ctx := context.Background()
	e.run(t)
	e.finish(t, "a", fiveOfSix)
	e.run(t)

	e.rows(t, map[string]string{"guid-1": "failed incomplete", "guid-2": "queued"})
	if got := e.deleted(); !slices.Equal(got, []string{torrentHash("a") + ":true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
	if rev, err := e.svc.ImportReview(ctx); err != nil || len(rev) != 0 {
		t.Errorf("review: %+v %v", rev, err)
	}
	e.exec(t, `UPDATE downloads SET status = 'failed', error = 'gone' WHERE guid = 'guid-2'`)
	e.exec(t, `UPDATE wanted_albums SET status = 'failed'`)
	if err := e.svc.Retry(ctx, okcMBID, true); err != nil {
		t.Fatal(err)
	}
	e.rows(t, map[string]string{"guid-1": "failed incomplete"})
	bl, err := e.svc.blocklist(ctx, okcMBID)
	if err != nil || !bl.has(prowlarr.Release{IndexerID: 1, GUID: "guid-1"}) ||
		!bl.has(prowlarr.Release{IndexerID: 7, GUID: "x", Title: "Radiohead - OK Computer (1997) [FLAC]", Size: 320 * mb}) {
		t.Errorf("blocklist: %+v %v", bl, err)
	}
}

func TestIncompleteKeptWhenSwitchedOff(t *testing.T) {
	e := newSingleEnv(t, "Album")
	e.keepIncomplete(t)
	e.run(t)
	e.finish(t, "a", fiveOfSix)
	e.run(t)
	e.rows(t, map[string]string{"guid-1": "set_aside misfit", "guid-2": "queued"})
	if len(e.deleted()) != 0 {
		t.Errorf("deleted: %v", e.deleted())
	}
}

func TestIncompleteChosenByHandGoesToReview(t *testing.T) {
	e := newSingleEnv(t, "Album")
	ctx := context.Background()
	if _, err := e.svc.SearchAlbum(ctx, okcMBID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Grab(ctx, okcMBID, 1, "guid-1"); err != nil {
		t.Fatal(err)
	}
	e.finish(t, "a", fiveOfSix)
	e.run(t)
	e.rows(t, map[string]string{"guid-1": "import_blocked"})
	if len(e.deleted()) != 0 {
		t.Errorf("deleted: %v", e.deleted())
	}
}

func TestOnlyIncompleteWaitsADay(t *testing.T) {
	for _, limit := range []bool{false, true} {
		e := newSingleEnv(t, "Album")
		if limit { // singles and incomplete ones are counted together
			for i := range maxDropped - 1 {
				e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, error) VALUES ($1, 't', $2, 'torrent', 'failed', $3)`,
					okcMBID, "old-"+itoa(int64(i)), []string{errSingle, errIncomplete}[i%2])
			}
		} else {
			e.prowlarr.set(okcQuery, e.postA())
		}
		e.run(t)
		e.finish(t, "a", fiveOfSix)
		e.run(t)

		e.rows(t, map[string]string{"guid-1": "failed incomplete"})
		w := e.wanted(t, okcMBID)
		if w.Status != "wanted" || w.Detail != "only_incomplete" || w.NextSearchAt == nil || w.NextSearchAt.Sub(*e.now) != incompleteRetry {
			t.Errorf("limit %v: wanted: %+v", limit, w)
		}
		if rev, err := e.svc.ImportReview(context.Background()); err != nil || len(rev) != 0 {
			t.Errorf("review: %+v %v", rev, err)
		}
		if n := e.qb.addedCount(); n != 1 {
			t.Errorf("releases sent: %d", n)
		}
	}
}

func TestIncompleteUpgradeKeepsTheLibrary(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "torrent", e.rip(t, "release", okcTwo))
	album, _ := e.oldMP3Library(t)
	before := listing(album)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true, source = 'upgrade'`)
	e.run(t)
	if st, code := e.status(t, id); st != "failed" || code != errIncomplete {
		t.Fatalf("download: %s %q", st, code)
	}
	if w := e.wanted(t, okcMBID); w.Detail == "only_incomplete" || w.Status == "failed" {
		t.Errorf("wanted: %+v", w)
	}
	if got := listing(album); !slices.Equal(got, before) {
		t.Errorf("library touched: %v", got)
	}
	if got := e.deleted(); !slices.Equal(got, []string{"abc123:true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
}

// Switching the rule on again, and migration 0045, look once more at the
// imports that wait with songs missing.
func TestRequeueIncomplete(t *testing.T) {
	migration, err := os.ReadFile("../db/migrations/0045_requeue_incomplete.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"setting", "migration"} {
		e := newImportEnv(t)
		e.keepIncomplete(t)
		report := func(code string) string { return `{"reasons": [{"code": "` + code + `", "n": 1}], "files": 1}` }
		for i, c := range []struct {
			guid, status, report string
			manual               bool
			forced               any
		}{
			{"waits", "import_blocked", report(ReasonMissingTracks), false, nil},
			{"manual", "import_blocked", report(ReasonMissingTracks), true, nil},
			{"forced", "import_blocked", report(ReasonMissingTracks), false, stdMBID},
			{"other", "import_blocked", report(ReasonInLibrary), false, nil},
			{"aside", "set_aside", report(ReasonMissingTracks), false, nil},
		} {
			// An album of their own each: only one download of an album is live.
			mbid := fmt.Sprintf("aaaaaaaa-0000-4000-8000-%012d", i)
			e.want(t, mbid, "Radiohead", c.guid, "1997-05-21")
			e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, import_report, manual, import_release_mbid)
				VALUES ($1, 't', $2, 'torrent', $3, $4, $5, $6)`, mbid, c.guid, c.status, c.report, c.manual, c.forced)
		}
		want := map[string]string{"waits": "import_blocked", "manual": "import_blocked", "forced": "import_blocked", "other": "import_blocked", "aside": "set_aside"}
		if how == "setting" {
			e.keepIncomplete(t) // off again: nothing happens
			e.rows(t, want)
			if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{DeleteIncomplete: ptr(true)}); err != nil {
				t.Fatal(err)
			}
		} else {
			e.exec(t, string(migration))
		}
		want["waits"] = "completed"
		e.rows(t, want)
	}
}

// A waiting import that is requeued is judged with the files at hand.
func TestWaitingIncompleteIsDeletedWhenSwitchedOn(t *testing.T) {
	e := newSingleEnv(t, "Album")
	e.keepIncomplete(t)
	e.prowlarr.set(okcQuery, e.postA())
	e.run(t)
	e.finish(t, "a", fiveOfSix)
	e.run(t) // set aside
	e.run(t) // nothing else: to review
	e.rows(t, map[string]string{"guid-1": "import_blocked"})
	if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{DeleteIncomplete: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	e.rows(t, map[string]string{"guid-1": "failed incomplete"})
	if got := e.deleted(); !slices.Equal(got, []string{torrentHash("a") + ":true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
}

// Videos of a release don't count as missing songs.
func TestVideosAreNotMissing(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		kept  bool
	}{
		{"all songs", okcFiles, true},
		{"a song missing", okcTwo, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			rel := mbRelease(stdMBID, "", okcTracks, []mbTrack{{"Karma Police", 9000}, {"Making Of", 9000}, {"Lucky", 9000}})
			rel.Media[1].Format = "DVD"
			for i := range rel.Media[1].Tracks {
				rel.Media[1].Tracks[i].Recording.Video = true
			}
			e := newImportEnv(t, rel)
			id := e.completed(t, "torrent", e.rip(t, "release", c.files))
			e.run(t)
			st, code := e.status(t, id)
			if c.kept && (st != "imported" || len(e.deleted()) != 0) {
				t.Errorf("download: %s %q, deleted %v", st, code, e.deleted())
			}
			if !c.kept && (st != "failed" || code != errIncomplete) {
				t.Errorf("download: %s %q", st, code)
			}
		})
	}
}
