package acquisition

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

const okcRelease = "11111111-1111-4111-8111-111111111111"

var okcNames = []string{"01 Airbag.flac", "02 Paranoid Android.flac", "03 Karma Police.flac"}

func (e *importEnv) album() string { return filepath.Join(e.lib, "Radiohead", "OK Computer (1997)") }

// blockedReport runs the importer and returns why it stopped.
func (e *importEnv) blockedReport(t *testing.T, id int64) ImportReport {
	t.Helper()
	e.run(t)
	if st, code := e.status(t, id); st != "import_blocked" {
		t.Fatalf("status %s %q", st, code)
	}
	rev, err := e.svc.ImportReview(context.Background())
	if err != nil || len(rev) != 1 {
		t.Fatalf("review: %+v %v", rev, err)
	}
	return rev[0].Report
}

func wantReasons(t *testing.T, rep ImportReport, want ...Reason) {
	t.Helper()
	if !slices.Equal(rep.Reasons, want) {
		t.Errorf("reasons: %+v, want %+v", rep.Reasons, want)
	}
}

func (e *importEnv) waits(t *testing.T, id int64, want string) {
	t.Helper()
	e.run(t)
	if st, code := e.status(t, id); st != "completed" || code != want {
		t.Fatalf("status %s %q, want a delay with %q", st, code, want)
	}
}

// planned is what the download recorded before writing: the album folder and the summary.
func (e *importEnv) planned(t *testing.T, id int64) (dir, summary string) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT import_dir, coalesce(import_summary::text, '') FROM downloads WHERE id = $1`, id).Scan(&dir, &summary); err != nil {
		t.Fatal(err)
	}
	return dir, summary
}

func TestImportLibraryNotWritable(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	e.svc.libraryDir = "/proc" // a folder nobody can create files in, not even root
	e.waits(t, id, ErrLibraryNotWritable)
}

func TestImportWaitsWhenTheDatabaseFails(t *testing.T) {
	for _, tc := range []struct {
		name, code, sql string
		upgrade         bool
	}{
		{name: "settings", code: "settings", sql: `ALTER TABLE settings RENAME TO settings_gone`},
		{name: "library check", code: "database", sql: `ALTER TABLE albums RENAME COLUMN album_key TO album_key_gone`},
		{name: "upgrade plan", code: "database", sql: `ALTER TABLE tracks RENAME COLUMN path TO path_gone`, upgrade: true},
		{name: "upgrade lookup", code: "database", sql: `ALTER TABLE tracks RENAME COLUMN duration_ms TO duration_gone`, upgrade: true},
		{name: "saving the plan", code: "database", sql: `
			CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
			CREATE TRIGGER refuse BEFORE UPDATE ON downloads FOR EACH ROW WHEN (NEW.import_dir IS DISTINCT FROM OLD.import_dir) EXECUTE FUNCTION refuse()`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newImportEnv(t)
			dir := e.rip(t, "release", okcFiles)
			id := e.completed(t, "torrent", dir)
			if tc.upgrade {
				e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
			}
			e.exec(t, tc.sql)
			e.waits(t, id, tc.code)
			if got := listing(e.lib); got != nil {
				t.Errorf("library touched: %v", got)
			}
			if got := listing(dir); len(got) != 3 {
				t.Errorf("download touched: %v", got)
			}
		})
	}
}

func TestImportSourceProblems(t *testing.T) {
	t.Run("no path", func(t *testing.T) {
		e := newImportEnv(t)
		id := e.completed(t, "torrent", "")
		wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonSourceMissing})
	})
	t.Run("folder gone", func(t *testing.T) {
		e := newImportEnv(t)
		dir := filepath.Join(e.dl, "gone")
		id := e.completed(t, "torrent", dir)
		wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonSourceMissing, Detail: dir})
	})
	t.Run("unreadable files", func(t *testing.T) {
		e := newImportEnv(t)
		dir := e.rip(t, "release", okcFiles)
		for _, f := range []string{"a.flac", "b.flac", "c.flac", "d.flac"} {
			putFile(t, filepath.Join(dir, f), "not audio")
		}
		id := e.completed(t, "torrent", dir)
		wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonUnreadable, Detail: "a.flac, b.flac, c.flac", N: 4})
	})
}

func TestImportReportsEveryReasonAndCandidate(t *testing.T) {
	e := newImportEnv(t)
	// One track is missing, one file is too much, and the folders say two discs.
	dir := e.rip(t, "release", map[string]string{"CD1/01 airbag.flac": "Airbag", "CD1/02 paranoid android.flac": "Paranoid Android", "CD2/01 something else.flac": "Zzzz Qqqq"})
	id := e.completed(t, "torrent", dir)
	rep := e.blockedReport(t, id)
	var codes []string
	for _, r := range rep.Reasons {
		codes = append(codes, r.Code)
	}
	if got := strings.Join(codes, ","); got != "missing_tracks,extra_files,disc_mismatch,low_confidence" {
		t.Errorf("reasons: %s", got)
	}
	if rep.Files != 3 || len(rep.Candidates) != 1 || !rep.Candidates[0].Best || rep.Candidates[0].MBID != okcRelease || rep.Candidates[0].Extra != 1 || len(rep.Candidates[0].Rows) != 4 {
		t.Errorf("report: %+v", rep)
	}
}

func TestImportChosenReleaseThatCantBeUsed(t *testing.T) {
	ctx := context.Background()
	t.Run("of another album", func(t *testing.T) {
		other := mbRelease("22222222-2222-4222-8222-222222222222", "", okcTracks)
		other.ReleaseGroup.ID = "ffffffff-ffff-4fff-8fff-ffffffffffff"
		e := newImportEnv(t, other)
		id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
		e.exec(t, `UPDATE downloads SET import_release_mbid = $2::uuid WHERE id = $1`, id, other.ID)
		rep := e.blockedReport(t, id)
		wantReasons(t, rep, Reason{Code: ReasonWrongRelease})
		if rep.Files != 3 || rep.Candidates != nil {
			t.Errorf("report: %+v", rep)
		}
	})
	t.Run("no file fits", func(t *testing.T) {
		e := newImportEnv(t, mbRelease(okcRelease, "", []mbTrack{{"Airbag", 900_000}}))
		id := e.completed(t, "torrent", e.rip(t, "release", map[string]string{"zzzz.flac": "Qqqq Wwww"}))
		if err := e.svc.RecheckImport(ctx, id); err == nil {
			t.Fatal("not blocked yet")
		}
		e.exec(t, `UPDATE downloads SET import_release_mbid = $2::uuid WHERE id = $1`, id, okcRelease)
		rep := e.blockedReport(t, id)
		wantReasons(t, rep, Reason{Code: ReasonLowConfidence})
		if len(rep.Candidates) != 1 {
			t.Errorf("candidates: %+v", rep.Candidates)
		}
	})
}

func TestImportNamesThatCantBeUsed(t *testing.T) {
	ctx := context.Background()
	t.Run("two files get one name", func(t *testing.T) {
		e := newImportEnv(t, mbRelease(okcRelease, "", []mbTrack{{"Airbag", 1000}, {"AIRBAG", 1000}}))
		if _, err := e.svc.SetImportSettings(ctx, ImportInput{Template: ptr("{album}/{title}")}); err != nil {
			t.Fatal(err)
		}
		id := e.completed(t, "torrent", e.rip(t, "release", map[string]string{"01 airbag.flac": "Airbag", "02 airbag.flac": "AIRBAG"}))
		rep := e.blockedReport(t, id)
		if len(rep.Reasons) != 1 || rep.Reasons[0].Code != ReasonTemplateConflict || !strings.EqualFold(rep.Reasons[0].Detail, "OK Computer/Airbag.flac") || len(rep.Candidates) != 1 {
			t.Errorf("report: %+v", rep)
		}
		if listing(e.lib) != nil {
			t.Errorf("library touched: %v", listing(e.lib))
		}
	})
	t.Run("an empty folder name", func(t *testing.T) {
		rel := mbRelease(okcRelease, "", okcTracks)
		rel.Date, rel.ReleaseGroup.FirstReleaseDate = "", ""
		e := newImportEnv(t, rel)
		if _, err := e.svc.SetImportSettings(ctx, ImportInput{Template: ptr("{year}/{track:02} {title}")}); err != nil {
			t.Fatal(err)
		}
		id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
		rep := e.blockedReport(t, id)
		if len(rep.Reasons) != 1 || rep.Reasons[0].Code != ReasonBadTemplate || rep.Reasons[0].Detail == "" || len(rep.Candidates) != 1 {
			t.Errorf("report: %+v", rep)
		}
	})
}

func TestImportTakenPlaces(t *testing.T) {
	t.Run("audio in the album folder", func(t *testing.T) {
		e := newImportEnv(t)
		putFile(t, filepath.Join(e.album(), "other.flac"), "someone's")
		id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
		wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonInLibrary})
	})
	t.Run("something else at a target", func(t *testing.T) {
		e := newImportEnv(t)
		if err := os.MkdirAll(filepath.Join(e.album(), okcNames[1]), 0o755); err != nil {
			t.Fatal(err)
		}
		id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
		wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonTargetExists, Detail: "Radiohead/OK Computer (1997)/" + okcNames[1]})
		if dir, _ := e.planned(t, id); dir != "" {
			t.Errorf("a plan was recorded: %s", dir)
		}
	})
}

// appear creates the file path as soon as the temporary file trigger exists:
// after the importer's checks and before the files get their final names.
func appear(t *testing.T, trigger, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if _, err := os.Lstat(trigger); err == nil {
				_ = os.WriteFile(path, []byte("appeared"), 0o644)
				return
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func TestImportTargetAppearsWhileWriting(t *testing.T) {
	setup := func(t *testing.T) (*importEnv, int64) {
		e := newImportEnv(t)
		id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
		last := filepath.Join(e.album(), okcNames[2])
		appear(t, importer.TempName(last, id), last)
		return e, id
	}
	reason := Reason{Code: ReasonTargetExists, Detail: "file already exists: Radiohead/OK Computer (1997)/" + okcNames[2]}

	t.Run("new album", func(t *testing.T) {
		e, id := setup(t)
		wantReasons(t, e.blockedReport(t, id), reason)
		// The files placed before stay, the plan names them for a repeated run.
		if got := listing(e.album()); !slices.Equal(got, okcNames) {
			t.Errorf("files: %v", got)
		}
		if got := readFileT(t, filepath.Join(e.album(), okcNames[2])); string(got) != "appeared" {
			t.Error("a file of someone else was replaced")
		}
		if dir, sum := e.planned(t, id); dir != e.album() || !strings.Contains(sum, okcNames[2]) {
			t.Errorf("plan: %s %s", dir, sum)
		}
	})
	t.Run("upgrade is rolled back", func(t *testing.T) {
		e, id := setup(t)
		album, _ := e.oldMP3Library(t)
		e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
		before := snapshot(t, album)
		wantReasons(t, e.blockedReport(t, id), reason)
		after := snapshot(t, album)
		for name, v := range before {
			if after[name] != v {
				t.Errorf("old file %s: %q, was %q", name, after[name], v)
			}
		}
		for _, name := range okcNames[:2] {
			if exists(filepath.Join(album, name)) {
				t.Errorf("new file %s was left behind", name)
			}
		}
		if exists(filepath.Join(e.lib, ".fjolka-backup-"+itoa(id))) {
			t.Error("the backup folder is left")
		}
	})
}

func TestImportUpgradeWithoutBackupFolder(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	album, _ := e.oldMP3Library(t)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	putFile(t, filepath.Join(e.lib, ".fjolka-backup-"+itoa(id)), "in the way")
	before := snapshot(t, album)
	wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonWriteFailed, Detail: "the backup folder is not a folder"})
	after := snapshot(t, album)
	if len(after) != len(before) {
		t.Errorf("album: %v", after)
	}
}

// An upgrade that was interrupted after its first file was placed and scanned.
func TestImportResumesAnUpgrade(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	album, _ := e.oldMP3Library(t)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	testaudio.Write(t, filepath.Join(album, okcNames[0]), map[string]string{"title": "Airbag", "artist": "Radiohead", "album": "OK Computer", "track": "1"})
	if err := e.sc.RunPath(ctx, album); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE albums SET release_group_mbid = $1`, okcMBID)
	e.exec(t, `UPDATE downloads SET status = 'importing', import_dir = $2, import_summary = $3::jsonb WHERE id = $1`, id, album,
		`{"files":3,"placed":["Radiohead/OK Computer (1997)/01 Airbag.flac"]}`)
	e.svc.resetImports(ctx)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		rev, _ := e.svc.ImportReview(ctx)
		t.Fatalf("%s %q %+v", st, code, rev)
	}
	if got := listing(album); !slices.Equal(got, okcNames) {
		t.Errorf("album: %v", got)
	}
	if got := tags(t, filepath.Join(album, okcNames[0]))["MUSICBRAINZ_ALBUMID"]; len(got) != 1 || got[0] != okcRelease {
		t.Errorf("the file of the first run wasn't replaced: %v", got)
	}
}

// A crash after a move had deleted the source: the placed files are finished.
func TestImportFinishesPlacedFiles(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "usenet", filepath.Join(e.dl, "gone"))
	testaudio.Write(t, filepath.Join(e.album(), okcNames[0]), map[string]string{"title": "Airbag"})
	e.exec(t, `UPDATE downloads SET import_dir = $2, import_summary = $3::jsonb WHERE id = $1`, id, e.album(),
		`{"files":3,"tagsCleaned":2,"placed":["Radiohead/OK Computer (1997)/01 Airbag.flac","Radiohead/OK Computer (1997)/02 Paranoid Android.flac"]}`)
	e.run(t)
	ds, err := e.svc.Downloads(context.Background(), 0)
	if err != nil || len(ds) != 1 || ds[0].Status != "imported" || ds[0].Summary == nil || ds[0].Summary.Files != 1 || ds[0].Summary.TagsCleaned != 0 {
		t.Fatalf("download: %+v %v", ds, err)
	}
	if dir, _ := e.planned(t, id); dir != e.album() {
		t.Errorf("album folder: %s", dir)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM tracks`).Scan(&n); err != nil || n != 1 {
		t.Errorf("scanned tracks: %d %v", n, err)
	}
}

func TestImportHardLinksFilesThatNeedNoChange(t *testing.T) {
	first := newImportEnv(t)
	id := first.completed(t, "torrent", first.rip(t, "release", okcFiles))
	first.run(t)
	if st, code := first.status(t, id); st != "imported" {
		t.Fatalf("%s %q", st, code)
	}
	// The files the import wrote carry the release's tags already.
	e := newImportEnv(t)
	dir := filepath.Join(e.dl, "release")
	for _, name := range okcNames {
		putFile(t, filepath.Join(dir, name), string(readFileT(t, filepath.Join(first.album(), name))))
	}
	if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{ModeTorrent: ptr("hardlink")}); err != nil {
		t.Fatal(err)
	}
	id = e.completed(t, "torrent", dir)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %q", st, code)
	}
	for _, name := range okcNames {
		src, _ := os.Stat(filepath.Join(dir, name))
		dst, err := os.Stat(filepath.Join(e.album(), name))
		if err != nil || !os.SameFile(src, dst) {
			t.Errorf("%s is not a hard link: %v", name, err)
		}
	}
}

func TestImportMoveKeepsSourceWhenEmbeddedLyricsCantBeSaved(t *testing.T) {
	e := newImportEnv(t)
	dir := filepath.Join(e.dl, "release")
	for file, title := range okcFiles {
		testaudio.Write(t, filepath.Join(dir, file), map[string]string{"title": title, "artist": "radiohead", "lyrics": "embedded words"})
	}
	id := e.completed(t, "usenet", dir)
	// A folder where the temporary lyrics file of the first track would go.
	putFile(t, filepath.Join(e.album(), ".fjolka-"+itoa(id)+"-01 Airbag.lrc", "x"), "x")
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %q", st, code)
	}
	if got := listing(dir); len(got) != 3 {
		t.Errorf("source: %v", got)
	}
	if exists(filepath.Join(e.album(), "01 Airbag.lrc")) || !exists(filepath.Join(e.album(), "02 Paranoid Android.lrc")) {
		t.Errorf("album: %v", listing(e.album()))
	}
}

// A lyrics file that couldn't be copied stays in the download.
func TestImportMoveRemovesLyricsAndCover(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	putFile(t, filepath.Join(dir, "01 airbag.lrc"), "[00:01.00]words\n")
	putFile(t, filepath.Join(dir, "02 paranoid android.lrc"), "[00:02.00]more words\n")
	writeImage(t, filepath.Join(dir, "cover.jpg"), "300x300")
	putFile(t, filepath.Join(dir, "release.nfo"), "nfo")
	id := e.completed(t, "usenet", dir)
	// A folder where the temporary lyrics file of the second track would go: copying it fails.
	putFile(t, filepath.Join(e.album(), ".fjolka-"+itoa(id)+"-02 Paranoid Android.lrc", "x"), "x")
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %q", st, code)
	}
	if got := listing(dir); !slices.Equal(got, []string{"02 paranoid android.lrc", "release.nfo"}) {
		t.Errorf("source: %v", got)
	}
	if !exists(filepath.Join(e.album(), "01 Airbag.lrc")) || exists(filepath.Join(e.album(), "02 Paranoid Android.lrc")) {
		t.Errorf("album: %v", listing(e.album()))
	}
}

// Of leftover items the move takes only the audio; lyrics and cover go to the trash.
func TestLeftoverImportLeavesLyricsToTheTrash(t *testing.T) {
	a := lOKC
	rel := a.mb()
	e := newImportEnv(t, []*musicbrainz.Release{rel}...)
	e.svc.leftovers.quiet, e.svc.leftovers.retry = -1, -1
	t.Cleanup(e.svc.StopLeftoverScan)
	dir := filepath.Join(e.dl, "Radiohead", "OK Computer")
	old(t, dir, a, ".flac", 3)
	putFile(t, filepath.Join(dir, "01 One.lrc"), "[00:01.00]words\n")
	writeImage(t, filepath.Join(dir, "cover.jpg"), "300x300")
	e.want(t, okcMBID, "Radiohead", "OK Computer", "1997-05-21")
	e.scanLeft(t)
	it := e.one(t, "fits")
	if _, err := e.svc.ImportLeftovers(context.Background(), []int64{it.ID}, "", ""); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if d := e.item(t, it.ID); d.Status != "imported" {
		t.Fatalf("item: %+v %+v", d.LeftoverItem, d.Report)
	}
	trash := filepath.Join(e.dl, LeftoverTrashDir, itoa(it.ID), "Radiohead", "OK Computer")
	if got := listing(trash); !slices.Equal(got, []string{"01 One.lrc", "cover.jpg"}) {
		t.Errorf("trash: %v", got)
	}
}
