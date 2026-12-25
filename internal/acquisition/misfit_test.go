package acquisition

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/prowlarr"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

const (
	okcQuery = "radiohead ok computer"
	stdMBID  = "11111111-1111-4111-8111-111111111111"
)

var (
	okcOne = map[string]string{"01 airbag.flac": "Airbag"}
	okcTwo = map[string]string{"01 airbag.flac": "Airbag", "02 paranoid android.flac": "Paranoid Android"}
)

// postA and postB are two postings of OK Computer; A scores higher.
func (e *dlEnv) postA() map[string]any {
	return e.prowlarr.rel(1, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "a", 320*mb, 30)
}

func (e *dlEnv) postB() map[string]any {
	return e.prowlarr.rel(2, "Radiohead - OK Computer (1997) [FLAC] GRP", "torrent", "b", 320*mb, 3)
}

// keepIncomplete switches off deleting incomplete downloads, so that missing
// tracks make a release that is set aside.
func (e *importEnv) keepIncomplete(t *testing.T) {
	t.Helper()
	if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{DeleteIncomplete: ptr(false)}); err != nil {
		t.Fatal(err)
	}
}

// finish lets the client report the torrent as done, with these files.
func (e *importEnv) finish(t *testing.T, file string, files map[string]string) {
	t.Helper()
	dir := e.rip(t, "rip-"+file, files)
	e.qb.update(torrentHash(file), map[string]any{"state": "stalledUP", "progress": 1.0, "content_path": dir})
}

func (e *importEnv) row(t *testing.T, guid string) (status, errCode string) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT status, error FROM downloads WHERE guid = $1`, guid).Scan(&status, &errCode); err != nil {
		t.Fatalf("%s: %v", guid, err)
	}
	return
}

func (e *importEnv) deleted() []string {
	e.qb.mu.Lock()
	defer e.qb.mu.Unlock()
	return slices.Clone(e.qb.deleted)
}

func (e *importEnv) rows(t *testing.T, want map[string]string) {
	t.Helper()
	for guid, w := range want {
		if st, code := e.row(t, guid); strings.TrimSpace(st+" "+code) != w {
			t.Errorf("%s: %s %q, want %s", guid, st, code, w)
		}
	}
}

func TestMisfitTriesTheNextRelease(t *testing.T) {
	e := newImportEnv(t)
	e.keepIncomplete(t)
	ctx := context.Background()
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.prowlarr.set(okcQuery, e.postA(), e.postB())
	e.run(t) // A is sent

	// The same posting turns up at another indexer, with more seeders.
	copyOfA := e.prowlarr.rel(9, "Radiohead - OK Computer (1997) [FLAC]", "torrent", "c", 321*mb, 500)
	copyOfA["indexerId"] = 2
	e.prowlarr.set(okcQuery, copyOfA, e.postA(), e.postB())
	e.finish(t, "a", okcTwo)
	e.run(t) // one round: import, set aside, search again

	e.rows(t, map[string]string{"guid-1": "set_aside misfit", "guid-2": "queued"})
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE guid = 'guid-9'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the same posting was taken from another indexer (%d, %v)", n, err)
	}
	if len(e.deleted()) != 0 {
		t.Errorf("set aside files are kept: %v", e.deleted())
	}
	ds, err := e.svc.DownloadsPage(ctx, DownloadOptions{Filter: "active"})
	if err != nil || ds.Total != 2 {
		t.Errorf("active: %+v %v", ds, err)
	}
	if c, _ := e.svc.Counts(ctx, e.admin.ID, true); c.Blocked != 0 || c.Active != 2 {
		t.Errorf("counts: %+v", c)
	}
	if w := e.wanted(t, okcMBID); w.Download == nil || w.Download.Status != "queued" {
		t.Errorf("wanted: %+v", w.Download)
	}

	e.finish(t, "b", okcFiles)
	e.run(t)
	e.rows(t, map[string]string{"guid-1": "failed misfit", "guid-2": "imported"})
	if got := e.deleted(); !slices.Equal(got, []string{torrentHash("a") + ":true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
	if w := e.wanted(t, okcMBID); w.Status != "imported" || w.Detail != "" {
		t.Errorf("wanted: %+v", w)
	}
	var album int64
	if err := e.pool.QueryRow(ctx, `SELECT id FROM albums WHERE release_group_mbid = $1`, okcMBID).Scan(&album); err != nil {
		t.Fatal(err)
	}
	list, _ := e.svc.Downloads(ctx, e.anna.ID)
	for _, d := range list {
		want := int64(0)
		if d.Status == DownloadImported {
			want = album
		}
		if d.AlbumID != want || d.Redact().AlbumID != want {
			t.Errorf("albumId of %s: %d, want %d", d.Status, d.AlbumID, want)
		}
	}
	// The release that didn't fit stays blocked, also when the blocklist is cleared.
	e.exec(t, `UPDATE wanted_albums SET status = 'failed'`)
	if err := e.svc.Retry(ctx, okcMBID, true); err != nil {
		t.Fatal(err)
	}
	bl, err := e.svc.blocklist(ctx, okcMBID)
	if err != nil || !bl.has(prowlarr.Release{IndexerID: 1, GUID: "guid-1"}) ||
		!bl.has(prowlarr.Release{IndexerID: 7, GUID: "x", Title: "Radiohead - OK Computer (1997) [FLAC]", Size: 300 * mb}) ||
		bl.has(prowlarr.Release{IndexerID: 7, GUID: "x", Title: "Radiohead - OK Computer (1997) [FLAC]", Size: 200 * mb}) {
		t.Errorf("blocklist: %+v %v", bl, err)
	}
}

func TestAllMisfitsGoToReview(t *testing.T) {
	e := newImportEnv(t)
	e.keepIncomplete(t)
	ctx := context.Background()
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.prowlarr.set(okcQuery, e.postA(), e.postB())
	e.run(t)
	e.finish(t, "a", okcOne)
	e.run(t)
	e.finish(t, "b", okcTwo) // the better of the two
	e.run(t)

	e.rows(t, map[string]string{"guid-1": "failed misfit", "guid-2": "import_blocked"})
	if got := e.deleted(); !slices.Equal(got, []string{torrentHash("a") + ":true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
	rev, err := e.svc.ImportReview(ctx)
	if err != nil || len(rev) != 1 || rev[0].Report.Reasons[0].Code != ReasonMissingTracks || rev[0].Report.Files != 2 {
		t.Fatalf("review: %+v %v", rev, err)
	}
	if w := e.wanted(t, okcMBID); w.Status != "downloading" || w.Detail != "" {
		t.Errorf("wanted: %+v", w)
	}
	if listing(e.lib) != nil {
		t.Errorf("library touched: %v", listing(e.lib))
	}
}

func TestMisfitsAreLimited(t *testing.T) {
	e := newImportEnv(t)
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.prowlarr.set(okcQuery, e.postA())
	for i := range maxMisfits {
		e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, error, score) VALUES ($1, 't', $2, 'torrent', 'set_aside', 'misfit', $3)`,
			okcMBID, "aside-"+itoa(int64(i)), i)
	}
	e.run(t)
	if q := e.prowlarr.queryLog(); q != "" {
		t.Errorf("searched although %d releases are set aside: %q", maxMisfits, q)
	}
	e.rows(t, map[string]string{"aside-4": "import_blocked", "aside-0": "failed misfit"})
}

func TestFailuresPromoteASetAsideRelease(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.exec(t, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status, error) VALUES
		($1, 't', 'aside', 'torrent', 'set_aside', 'misfit'),
		($1, 't', 'f1', 'torrent', 'failed', 'gone'), ($1, 't', 'f2', 'torrent', 'failed', 'gone'),
		($1, 't', 'd', 'torrent', 'failed', 'import_discarded')`, okcMBID)
	var id int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO downloads (release_group_mbid, title, guid, protocol, status) VALUES ($1, 't', 'live', 'torrent', 'downloading') RETURNING id`, okcMBID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE wanted_albums SET status = 'downloading'`)
	if !e.svc.downloadFailed(ctx, activeRef{id: id, mbid: okcMBID}, "gone") {
		t.Fatal("not recorded")
	}
	e.rows(t, map[string]string{"aside": "import_blocked", "live": "failed gone"})
	if w := e.wanted(t, okcMBID); w.Status != "downloading" {
		t.Errorf("wanted: %+v", w)
	}
}

func TestManualMisfitIsBlocked(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.prowlarr.set(okcQuery, e.postA(), e.postB())
	if _, err := e.svc.SearchAlbum(ctx, okcMBID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Grab(ctx, okcMBID, 1, "guid-1"); err != nil {
		t.Fatal(err)
	}
	e.finish(t, "a", okcTwo)
	e.run(t)
	e.rows(t, map[string]string{"guid-1": "import_blocked"})
	if n := e.qb.addedCount(); n != 1 {
		t.Errorf("another release was sent: %d", n)
	}

	// Another release chosen by hand takes its place. An expired result discards nothing.
	if _, err := e.svc.Grab(ctx, okcMBID, 1, "nope"); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	e.rows(t, map[string]string{"guid-1": "import_blocked"})
	// A send that fails leaves the decision waiting, with its files.
	e.qb.mu.Lock()
	e.qb.down = true
	e.qb.mu.Unlock()
	if _, err := e.svc.Grab(ctx, okcMBID, 1, "guid-2"); err == nil {
		t.Fatal("grab with a dead client")
	}
	e.qb.mu.Lock()
	e.qb.down = false
	e.qb.mu.Unlock()
	e.rows(t, map[string]string{"guid-1": "import_blocked"})
	if len(e.deleted()) != 0 {
		t.Errorf("removed too early: %v", e.deleted())
	}
	if d, err := e.svc.Grab(ctx, okcMBID, 1, "guid-2"); err != nil || d.Status != "queued" {
		t.Fatalf("grab: %+v %v", d, err)
	}
	e.rows(t, map[string]string{"guid-1": "failed import_discarded", "guid-2": "queued"})
	if got := e.deleted(); !slices.Equal(got, []string{torrentHash("a") + ":true"}) {
		t.Errorf("deleted at the client: %v", got)
	}
}

func TestCancelAndRemoveDropSetAsideReleases(t *testing.T) {
	for _, what := range []string{"cancel", "remove"} {
		t.Run(what, func(t *testing.T) {
			e := newImportEnv(t)
			e.keepIncomplete(t)
			ctx := context.Background()
			e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
			e.prowlarr.set(okcQuery, e.postA(), e.postB())
			e.run(t)
			e.finish(t, "a", okcTwo)
			e.run(t)
			var live int64
			if err := e.pool.QueryRow(ctx, `SELECT id FROM downloads WHERE guid = 'guid-2'`).Scan(&live); err != nil {
				t.Fatal(err)
			}
			if what == "cancel" {
				if err := e.svc.CancelDownload(ctx, live, true); err != nil {
					t.Fatal(err)
				}
				e.rows(t, map[string]string{"guid-1": "failed misfit", "guid-2": "failed cancelled"})
			} else if err := e.svc.RemoveWanted(ctx, okcMBID); err != nil {
				t.Fatal(err)
			}
			got := e.deleted()
			slices.Sort(got)
			want := []string{torrentHash("a") + ":true", torrentHash("b") + ":true"}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("deleted at the client: %v", got)
			}
		})
	}
}

func TestUpgradeMisfitsKeepTheLibrary(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		reason string
	}{
		{"missing track", okcTwo, ReasonMissingTracks},
		{"fewer tracks than the library", okcFiles, ReasonFewerTracks},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newImportEnv(t)
			e.keepIncomplete(t)
			ctx := context.Background()
			id := e.completed(t, "torrent", e.rip(t, "release", c.files))
			album, _ := e.oldMP3Library(t)
			if c.reason == ReasonFewerTracks {
				e.addOldTrack(t, album, "04 - Lucky.mp3", "Lucky", "4")
			}
			before := listing(album)
			e.exec(t, `UPDATE wanted_albums SET upgrade = true, source = 'upgrade'`)
			e.run(t)
			if st, code := e.status(t, id); st != "failed" || code != "misfit" {
				t.Fatalf("download: %s %q", st, code)
			}
			if w := e.wanted(t, okcMBID); w.Status != "imported" || w.Upgrade || w.Detail != "upgrade_none" {
				t.Errorf("wanted: %+v", w)
			}
			if got := listing(album); !slices.Equal(got, before) {
				t.Errorf("library touched: %v", got)
			}
			if got := e.deleted(); !slices.Equal(got, []string{"abc123:true"}) {
				t.Errorf("deleted at the client: %v", got)
			}
			var report string
			if err := e.pool.QueryRow(ctx, `SELECT import_report::text FROM downloads WHERE id = $1`, id).Scan(&report); err != nil || !strings.Contains(report, c.reason) {
				t.Errorf("report: %s %v", report, err)
			}
		})
	}
}

func (e *importEnv) addOldTrack(t *testing.T, album, name, title, number string) {
	t.Helper()
	testaudio.WriteWith(t, filepath.Join(album, name), map[string]string{"title": title, "artist": "Radiohead", "album": "OK Computer", "track": number}, mp3Opts()...)
	if err := e.sc.RunPath(context.Background(), e.lib); err != nil {
		t.Fatal(err)
	}
}

// Fewer tracks are refused for releases an admin chose, too.
func TestFewerTracksAlsoByHand(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	album, _ := e.oldMP3Library(t)
	e.addOldTrack(t, album, "04 - Lucky.mp3", "Lucky", "4")
	before := listing(album)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	e.exec(t, `UPDATE downloads SET manual = true`)
	check := func() {
		t.Helper()
		e.run(t)
		rev, err := e.svc.ImportReview(ctx)
		if err != nil || len(rev) != 1 || rev[0].Report.Reasons[0] != (Reason{Code: ReasonFewerTracks, Detail: "4>3"}) {
			t.Fatalf("review: %+v %v", rev, err)
		}
		if got := listing(album); !slices.Equal(got, before) {
			t.Errorf("library touched: %v", got)
		}
	}
	check()
	if err := e.svc.ImportWith(ctx, id, stdMBID); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestDistinctTracks(t *testing.T) {
	n, ms := distinctTracks([]oldTrack{
		{Disc: 0, Track: 1, DurationMS: 1000}, {Disc: 1, Track: 1, DurationMS: 1100}, // MP3 and FLAC
		{Disc: 2, Track: 1, DurationMS: 2000},
		{Title: "Hidden Song", DurationMS: 500}, {Title: "hidden song", DurationMS: 500},
	})
	if n != 3 || ms != 3500 {
		t.Errorf("%d tracks, %d ms", n, ms)
	}
	if _, ms := distinctTracks([]oldTrack{{Track: 1, DurationMS: 1000}, {Track: 2}}); ms != 0 {
		t.Errorf("unknown length: %d", ms)
	}
}

func TestUpgradeTakesTheReleaseOfTheLibrary(t *testing.T) {
	const jp = "22222222-2222-4222-8222-222222222222"
	std := mbRelease(stdMBID, "", okcTracks)
	japan := mbRelease(jp, "", okcTracks)
	japan.Country = "JP"
	e := newImportEnv(t, std, japan)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	e.oldMP3Library(t)
	e.exec(t, `UPDATE albums SET mbid = $1`, jp)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("download: %s %q", st, code)
	}
	var mbid string
	if err := e.pool.QueryRow(context.Background(), `SELECT mbid::text FROM albums WHERE release_group_mbid = $1`, okcMBID).Scan(&mbid); err != nil || mbid != jp {
		t.Errorf("release: %s %v", mbid, err)
	}
	if got := e.fake.lookupLog(); got != jp {
		t.Errorf("lookups: %s", got)
	}
}

func TestRankUpgrade(t *testing.T) {
	m := func(id string, tracks, pairs int, conf float64) importer.Match {
		out := importer.Match{Release: mbRelease(id, "", okcTracks), Tracks: make([]importer.Track, tracks), Confidence: conf}
		out.Pairs = make([]importer.Pair, pairs)
		if pairs < tracks {
			out.Missing = make([]int, tracks-pairs)
		}
		return out
	}
	ids := func(ms []importer.Match) (s []string) {
		for _, x := range ms {
			s = append(s, x.Release.ID)
		}
		return
	}
	// One that keeps all tracks beats one that loses one; among equal fits the same number of tracks wins.
	ms := []importer.Match{m("part", 3, 3, 1), m("more", 5, 5, 0.99), m("same", 4, 4, 0.99), m("broken", 6, 4, 0.99)}
	rankUpgrade(ms, libraryAlbum{Tracks: 4})
	if got := ids(ms); !slices.Equal(got, []string{"same", "more", "part", "broken"}) {
		t.Errorf("order: %v", got)
	}
	rankUpgrade(ms, libraryAlbum{Tracks: 4, Release: "more"})
	if ms[0].Release.ID != "more" {
		t.Errorf("own release first: %v", ids(ms))
	}
}

func TestParallelSearches(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	if cfg, err := e.svc.ReleaseSettings(ctx); err != nil || cfg.ParallelSearches != DefaultParallelSearches {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	for _, n := range []int{0, 11} {
		if _, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{ParallelSearches: &n}); !errors.Is(err, ErrBadSettings) {
			t.Errorf("%d accepted: %v", n, err)
		}
	}
	if cfg, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{ParallelSearches: ptr(2)}); err != nil || cfg.ParallelSearches != 2 {
		t.Fatalf("set: %+v %v", cfg, err)
	}
	for i, title := range []string{"One", "Two", "Three"} {
		e.want(t, pickID(i+1), "Radiohead", title, "1997")
	}

	// Every search waits until two are under way.
	var mu sync.Mutex
	active, most := 0, 0
	both := make(chan struct{})
	e.prowlarr.mu.Lock()
	e.prowlarr.onSearch = func(context.Context, string) {
		mu.Lock()
		active++
		most = max(most, active)
		if active == 2 && most == 2 {
			select {
			case <-both:
			default:
				close(both)
			}
		}
		mu.Unlock()
		select {
		case <-both:
		case <-time.After(5 * time.Second):
		}
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
	}
	e.prowlarr.mu.Unlock()
	e.run(t)
	if most != 2 {
		t.Errorf("searches at once: %d, want 2", most)
	}
	searched := 0
	for i := range 3 {
		if e.wanted(t, pickID(i+1)).NextSearchAt != nil {
			searched++
		}
	}
	if searched != 2 {
		t.Errorf("albums searched in one round: %d, want 2", searched)
	}
}

func TestRunImportsWhileASearchHangs(t *testing.T) {
	e := newImportEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := e.svc.SetReleaseSettings(ctx, ReleaseInput{ParallelSearches: ptr(2)}); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	for i, title := range []string{"Hang", "Why", "Zed"} {
		e.want(t, pickID(i+1), "Radiohead", title, "1997")
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // before the server is closed
	e.prowlarr.mu.Lock()
	e.prowlarr.onSearch = func(_ context.Context, q string) {
		if strings.Contains(q, "hang") {
			<-release
		}
	}
	e.prowlarr.mu.Unlock()

	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	finished := func() bool {
		st, _ := e.status(t, id)
		return st == "imported" && e.wanted(t, pickID(2)).NextSearchAt != nil && e.wanted(t, pickID(3)).NextSearchAt != nil
	}
	for deadline := time.Now().Add(20 * time.Second); !finished(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			st, _ := e.status(t, id)
			t.Fatalf("download %s; the other albums were not searched beside the hanging one", st)
		}
	}
	if w := e.wanted(t, pickID(1)); w.Status != "searching" {
		t.Errorf("hanging search: %+v", w)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	if w := e.wanted(t, pickID(1)); w.Status == "searching" {
		t.Errorf("Run returned before the search ended: %+v", w)
	}
}

// Older albums that leave the wanted list with their artist take the releases
// set aside for them out of the client.
func TestDroppedOlderAlbumsRemoveSetAsideReleases(t *testing.T) {
	const artist = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	for _, what := range []string{"switched off", "removed"} {
		t.Run(what, func(t *testing.T) {
			e := newImportEnv(t)
			ctx := context.Background()
			e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
			e.prowlarr.set(okcQuery, e.postA())
			e.run(t)
			e.exec(t, `UPDATE wanted_albums SET source = 'catalog', artist_mbid = $1, status = 'wanted'`, artist)
			e.exec(t, `UPDATE downloads SET status = 'set_aside', error = 'misfit'`)
			e.exec(t, `INSERT INTO monitored_artists (artist_mbid, name, monitor_past) VALUES ($1, 'Radiohead', true)`, artist)
			var err error
			if what == "removed" {
				err = e.svc.RemoveMonitored(ctx, artist)
			} else {
				err = e.svc.SetMonitorPast(ctx, artist, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, want := e.deleted(), []string{torrentHash("a") + ":true"}; !slices.Equal(got, want) {
				t.Errorf("deleted at the client: %v, want %v", got, want)
			}
			var n int
			if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM wanted_albums`).Scan(&n); err != nil || n != 0 {
				t.Errorf("wanted albums left: %d %v", n, err)
			}
		})
	}
}
