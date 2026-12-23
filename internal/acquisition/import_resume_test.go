package acquisition

// Failed, interrupted and repeated imports: no file of somebody else is ever
// lost, whatever order failures, crashes and retries come in.

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// flacUpgrade is an upgrade of a FLAC album whose file names are exactly those
// the import writes. It returns the download and the bytes of the old files.
func (e *importEnv) flacUpgrade(t *testing.T) (id int64, originals map[string]string) {
	t.Helper()
	id = e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	originals = map[string]string{}
	for i, name := range okcNames {
		p := filepath.Join(e.album(), name)
		testaudio.Write(t, p, map[string]string{"title": okcTracks[i].title, "artist": "Radiohead", "album": "OK Computer", "track": itoa(int64(i + 1)), "comment": "my own rip"})
		originals[name] = string(readFileT(t, p))
	}
	if err := e.sc.RunPath(context.Background(), e.lib); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE albums SET release_group_mbid = $1`, okcMBID)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	e.exec(t, `UPDATE downloads SET manual = true`) // FLAC for FLAC is only taken when chosen by hand
	return id, originals
}

// wantAtHome checks that every old file is where it was, byte for byte.
func (e *importEnv) wantAtHome(t *testing.T, originals map[string]string) {
	t.Helper()
	for name, want := range originals {
		got, err := os.ReadFile(filepath.Join(e.album(), name))
		if err != nil || string(got) != want {
			t.Errorf("old file %s is not as it was (%v)", name, err)
		}
	}
}

// wantKept checks that the bytes of every old file exist somewhere in the library.
func (e *importEnv) wantKept(t *testing.T, originals map[string]string) {
	t.Helper()
	have := map[string]bool{}
	_ = filepath.WalkDir(e.lib, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			have[string(readFileT(t, p))] = true
		}
		return nil
	})
	for name, want := range originals {
		if !have[want] {
			t.Errorf("old file %s is lost", name)
		}
	}
}

// wantReplaced checks the end of a successful upgrade: new files, no backup.
func (e *importEnv) wantReplaced(t *testing.T, id int64, originals map[string]string) {
	t.Helper()
	if st, code := e.status(t, id); st != "imported" {
		rev, _ := e.svc.ImportReview(context.Background())
		t.Fatalf("%s %q %+v", st, code, rev)
	}
	if got := listing(e.lib); len(got) != len(okcNames) {
		t.Errorf("library: %v", got)
	}
	for name, old := range originals {
		p := filepath.Join(e.album(), name)
		if string(readFileT(t, p)) == old || tags(t, p)["MUSICBRAINZ_ALBUMID"] == nil {
			t.Errorf("%s was not replaced", name)
		}
	}
}

// breakWriting makes copying the last file fail: a folder sits where its
// temporary file belongs. The returned function mends it.
func (e *importEnv) breakWriting(t *testing.T, id int64) func() {
	t.Helper()
	tmp := importer.TempName(filepath.Join(e.album(), okcNames[2]), id)
	putFile(t, filepath.Join(tmp, "x"), "x")
	return func() {
		if err := os.RemoveAll(tmp); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *importEnv) recheck(t *testing.T, id int64) {
	t.Helper()
	if err := e.svc.RecheckImport(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}

func (e *importEnv) reasonCodes(t *testing.T, id int64) string {
	t.Helper()
	rep := e.blockedReport(t, id)
	var out []string
	for _, r := range rep.Reasons {
		out = append(out, r.Code)
	}
	return strings.Join(out, ",")
}

func (e *importEnv) noPlan(t *testing.T, id int64) {
	t.Helper()
	if dir, sum := e.planned(t, id); dir != "" || sum != "" {
		t.Errorf("a plan is left after the rollback: %q %s", dir, sum)
	}
}

func TestImportRetryOfAFailedUpgradeFailsAgain(t *testing.T) {
	e := newImportEnv(t)
	id, originals := e.flacUpgrade(t)
	mend := e.breakWriting(t, id)
	if got := e.reasonCodes(t, id); got != ReasonWriteFailed {
		t.Fatalf("reasons: %s", got)
	}
	e.wantAtHome(t, originals)
	mend()

	// The retry fails while the files get their names: a folder shows up at the last one.
	last := filepath.Join(e.album(), okcNames[2])
	trigger := importer.TempName(last, id)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if _, err := os.Lstat(trigger); err == nil {
				_ = os.Remove(last)
				if os.Mkdir(last, 0o755) == nil {
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-done }()
	e.recheck(t, id)
	e.blockedReport(t, id)
	e.wantKept(t, originals)
	for _, name := range okcNames[:2] {
		if string(readFileT(t, filepath.Join(e.album(), name))) != originals[name] {
			t.Errorf("%s was not put back", name)
		}
	}
}

func TestImportRetryOfAFailedUpgradeSucceeds(t *testing.T) {
	e := newImportEnv(t)
	id, originals := e.flacUpgrade(t)
	mend := e.breakWriting(t, id)
	e.blockedReport(t, id)
	e.wantAtHome(t, originals)
	e.noPlan(t, id)
	if exists(filepath.Join(e.lib, ".fjolka-backup-"+itoa(id))) {
		t.Error("the backup folder is left")
	}
	mend()
	e.recheck(t, id)
	e.run(t)
	e.wantReplaced(t, id, originals)
}

func TestImportWorseDownloadAfterAFailedUpgrade(t *testing.T) {
	e := newImportEnv(t)
	id, originals := e.flacUpgrade(t)
	mend := e.breakWriting(t, id)
	e.blockedReport(t, id)
	mend()
	e.exec(t, `UPDATE downloads SET manual = false`) // nobody chose it: it has to be better
	e.recheck(t, id)
	e.run(t)
	// The release doesn't fit any more: the next one is searched.
	if st, code := e.status(t, id); st != "failed" || code != "misfit" {
		t.Errorf("%s %q, want the release refused", st, code)
	}
	e.wantAtHome(t, originals)
}

// recorded is the state a run of the importer stores: the plan and, for the
// files named in written, what they look like once it has placed them.
func (e *importEnv) recorded(t *testing.T, id int64, written ...string) {
	t.Helper()
	var placed []string
	ids := map[string][]map[string]int64{}
	for _, name := range okcNames {
		rel := "Radiohead/OK Computer (1997)/" + name
		placed = append(placed, rel)
		if slices.Contains(written, name) {
			fi, err := os.Stat(filepath.Join(e.album(), name))
			if err != nil {
				t.Fatal(err)
			}
			ids[rel] = []map[string]int64{{"s": fi.Size(), "m": fi.ModTime().UnixNano()}}
		}
	}
	sum, err := json.Marshal(map[string]any{"files": 3, "placed": placed, "tracked": true, "written": ids})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE downloads SET status = 'importing', import_dir = $2, import_summary = $3::jsonb WHERE id = $1`, id, e.album(), string(sum))
}

// toBackup does what a run does with an old file before writing the new one.
func (e *importEnv) toBackup(t *testing.T, id int64, names ...string) {
	t.Helper()
	for _, name := range names {
		saved := filepath.Join(e.lib, ".fjolka-backup-"+itoa(id), "Radiohead", "OK Computer (1997)", name)
		if err := os.MkdirAll(filepath.Dir(saved), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(e.album(), name), saved); err != nil {
			t.Fatal(err)
		}
	}
}

// An upgrade the server died in, at every step, and what its repetition does
// when it succeeds and when it fails.
func TestImportUpgradeAfterACrash(t *testing.T) {
	crashes := []struct {
		name  string
		crash func(t *testing.T, e *importEnv, id int64)
	}{
		{"before the backup", func(t *testing.T, e *importEnv, id int64) { e.recorded(t, id) }},
		{"during the backup", func(t *testing.T, e *importEnv, id int64) {
			e.recorded(t, id)
			e.toBackup(t, id, okcNames[0])
		}},
		{"after the backup", func(t *testing.T, e *importEnv, id int64) {
			e.recorded(t, id)
			e.toBackup(t, id, okcNames...)
		}},
		{"while placing", func(t *testing.T, e *importEnv, id int64) {
			e.toBackup(t, id, okcNames...)
			testaudio.Write(t, filepath.Join(e.album(), okcNames[0]), map[string]string{"title": "written before the crash"})
			e.recorded(t, id, okcNames[0])
		}},
	}
	for _, c := range crashes {
		for _, fails := range []bool{false, true} {
			t.Run(c.name+map[bool]string{false: ", repeated", true: ", repetition fails"}[fails], func(t *testing.T) {
				e := newImportEnv(t)
				id, originals := e.flacUpgrade(t)
				c.crash(t, e, id)
				e.wantKept(t, originals)
				if fails {
					e.breakWriting(t, id)
				}
				e.svc.resetImports(context.Background())
				e.run(t)
				if !fails {
					e.wantReplaced(t, id, originals)
					return
				}
				if st, _ := e.status(t, id); st != "import_blocked" {
					t.Fatalf("status %s", st)
				}
				e.wantAtHome(t, originals)
				e.noPlan(t, id)
			})
		}
	}
}

// The library was scanned between the crash and the repetition, which made it
// forget the old files that wait in the backup.
func TestImportAfterACrashAndAScan(t *testing.T) {
	e := newImportEnv(t)
	id, originals := e.flacUpgrade(t)
	e.recorded(t, id)
	e.toBackup(t, id, okcNames...)
	if err := e.sc.RunPath(context.Background(), e.lib); err != nil {
		t.Fatal(err)
	}
	e.breakWriting(t, id)
	e.svc.resetImports(context.Background())
	e.blockedReport(t, id)
	e.wantAtHome(t, originals)
	e.noPlan(t, id)
}

// Once all files were placed the old ones may be deleted in part, so a failing
// repetition keeps the new ones.
func TestImportFailingAfterAllWasPlaced(t *testing.T) {
	e := newImportEnv(t)
	id, originals := e.flacUpgrade(t)
	e.toBackup(t, id, okcNames...)
	for _, name := range okcNames {
		testaudio.Write(t, filepath.Join(e.album(), name), map[string]string{"title": "placed before the crash " + name})
	}
	e.recorded(t, id, okcNames...)
	e.exec(t, `UPDATE downloads SET import_summary = import_summary || '{"complete": true}'`)
	placed := snapshot(t, e.album())
	e.breakWriting(t, id)
	e.svc.resetImports(context.Background())
	e.blockedReport(t, id)
	e.wantKept(t, originals)
	after := snapshot(t, e.album())
	for name, v := range placed {
		if after[name] != v {
			t.Errorf("%s was undone", name)
		}
	}
}

// A file that sits where the crashed run had not placed anything yet is not the
// import's: the upgrade must not take what is in the backup for it either.
func TestImportAfterACrashKeepsAForeignFile(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	foreign := filepath.Join(e.album(), okcNames[1])
	putFile(t, foreign, "somebody else's")
	testaudio.Write(t, filepath.Join(e.album(), okcNames[0]), map[string]string{"title": "written before the crash"})
	e.recorded(t, id, okcNames[0])
	e.svc.resetImports(context.Background())
	if got := e.reasonCodes(t, id); got != ReasonTargetExists {
		t.Errorf("reasons: %s", got)
	}
	if string(readFileT(t, foreign)) != "somebody else's" {
		t.Error("the file of somebody else was replaced")
	}
}

func TestImportRetryAfterTargetExists(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	last := filepath.Join(e.album(), okcNames[2])
	appear(t, importer.TempName(last, id), last)
	if got := e.reasonCodes(t, id); got != ReasonTargetExists {
		t.Fatalf("reasons: %s", got)
	}
	e.recheck(t, id)
	if got := e.reasonCodes(t, id); got != ReasonTargetExists {
		t.Errorf("reasons of the retry: %s", got)
	}
	if string(readFileT(t, last)) != "appeared" {
		t.Fatal("a file of someone else was replaced")
	}
	// Once it is out of the way, the import replaces its own files and finishes.
	if err := os.Remove(last); err != nil {
		t.Fatal(err)
	}
	e.recheck(t, id)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Errorf("%s %q", st, code)
	}
}

// What the version before this one stored doesn't say which files are its own.
func TestImportStateOfAnOlderVersion(t *testing.T) {
	const placed = `{"files":3,"placed":["Radiohead/OK Computer (1997)/01 Airbag.flac","Radiohead/OK Computer (1997)/02 Paranoid Android.flac","Radiohead/OK Computer (1997)/03 Karma Police.flac"]}`
	state := func(t *testing.T, e *importEnv, id int64) {
		e.exec(t, `UPDATE downloads SET import_dir = $2, import_summary = $3::jsonb WHERE id = $1`, id, e.album(), placed)
	}
	t.Run("after a failed upgrade", func(t *testing.T) {
		e := newImportEnv(t)
		id, originals := e.flacUpgrade(t)
		state(t, e, id)
		e.breakWriting(t, id)
		e.blockedReport(t, id)
		e.wantAtHome(t, originals)
	})
	t.Run("after target_exists", func(t *testing.T) {
		e := newImportEnv(t)
		id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
		foreign := filepath.Join(e.album(), okcNames[2])
		putFile(t, foreign, "somebody else's")
		state(t, e, id)
		e.blockedReport(t, id)
		if string(readFileT(t, foreign)) != "somebody else's" || len(listing(e.lib)) != 1 {
			t.Errorf("library: %v", listing(e.lib))
		}
	})
	t.Run("the source is gone", func(t *testing.T) {
		e := newImportEnv(t)
		if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{Cover: ptr(importer.CoverEmbedded)}); err != nil {
			t.Fatal(err)
		}
		id := e.completed(t, "usenet", filepath.Join(e.dl, "gone"))
		p := filepath.Join(e.album(), okcNames[0])
		testaudio.Write(t, p, map[string]string{"title": "Airbag"})
		cover := writeImage(t, filepath.Join(e.dl, "art.jpg"), "100x100")
		e.svc.coverPick = &fakePicker{path: filepath.Join(e.dl, "art.jpg")}
		before := readFileT(t, p)
		state(t, e, id)
		e.run(t)
		if st, _ := e.status(t, id); st != "imported" || len(cover) == 0 {
			t.Fatalf("status %s", st)
		}
		if string(readFileT(t, p)) != string(before) {
			t.Error("a file that may not be the import's was changed")
		}
	})
}

// A repeated run recognises its files also after the cover went into them.
func TestImportRepeatedAfterEmbeddingTheCover(t *testing.T) {
	for _, mode := range []string{"copy", "move"} {
		t.Run(mode, func(t *testing.T) {
			e := newImportEnv(t)
			if _, err := e.svc.SetImportSettings(context.Background(), ImportInput{Cover: ptr(importer.CoverEmbedded), ModeTorrent: ptr(mode)}); err != nil {
				t.Fatal(err)
			}
			dir := e.rip(t, "release", okcFiles)
			writeImage(t, filepath.Join(dir, "cover.jpg"), "100x100")
			id := e.completed(t, "torrent", dir)
			// The files are done, recording the success fails.
			e.exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
				CREATE TRIGGER refuse BEFORE UPDATE ON downloads FOR EACH ROW WHEN (NEW.status = 'imported') EXECUTE FUNCTION refuse()`)
			if _, err := e.svc.importNext(context.Background()); err == nil {
				t.Fatal("no error")
			}
			if exists(dir) != (mode == "copy") {
				t.Fatalf("download there: %v", exists(dir))
			}
			e.exec(t, `DROP TRIGGER refuse ON downloads`)
			e.run(t)
			if st, code := e.status(t, id); st != "imported" {
				rev, _ := e.svc.ImportReview(context.Background())
				t.Fatalf("%s %q %+v", st, code, rev)
			}
			if _, sum := e.planned(t, id); strings.Contains(sum, `"written"`) {
				t.Errorf("the record of the run is kept: %s", sum)
			}
		})
	}
}

func TestImportRollbackKeepsAForeignFile(t *testing.T) {
	e := newImportEnv(t)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	album, _ := e.oldMP3Library(t)
	e.exec(t, `UPDATE wanted_albums SET upgrade = true`)
	before := snapshot(t, album)
	last := filepath.Join(album, okcNames[2])
	appear(t, importer.TempName(last, id), last)
	e.blockedReport(t, id)
	if got, err := os.ReadFile(last); err != nil || string(got) != "appeared" {
		t.Errorf("the file of someone else is gone: %v", err)
	}
	after := snapshot(t, album)
	delete(after, okcNames[2])
	if len(after) != len(before) {
		t.Errorf("album: %v", after)
	}
	for name, v := range before {
		if after[name] != v {
			t.Errorf("old file %s changed", name)
		}
	}
	e.noPlan(t, id)
}

// Putting the old files back never overwrites what took their place meanwhile.
func TestImportRollbackNeverOverwrites(t *testing.T) {
	e := newImportEnv(t)
	id, originals := e.flacUpgrade(t)
	last := filepath.Join(e.album(), okcNames[2])
	trigger := importer.TempName(last, id)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if _, err := os.Lstat(trigger); err == nil {
				_ = os.WriteFile(last, []byte("appeared"), 0o644)
				return
			}
		}
	}()
	defer func() { cancel(); <-done }()
	e.blockedReport(t, id)
	if string(readFileT(t, last)) != "appeared" {
		t.Error("the file of someone else was replaced")
	}
	e.wantKept(t, originals)
}

func TestImportMoveKeepsLyricsThatCantBeCopied(t *testing.T) {
	e := newImportEnv(t)
	dir := e.rip(t, "release", okcFiles)
	putFile(t, filepath.Join(dir, "02 paranoid android.lrc"), "[00:02.00]more words\n")
	id := e.completed(t, "usenet", dir)
	putFile(t, filepath.Join(e.album(), ".fjolka-"+itoa(id)+"-02 Paranoid Android.lrc", "x"), "x")
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %q", st, code)
	}
	if got := listing(dir); !slices.Equal(got, []string{"02 paranoid android.lrc"}) {
		t.Errorf("source: %v", got)
	}
}

// Leftover imports keep the same promises.
func TestLeftoverImportRetries(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*importEnv, int64, string) {
		e := newLeftoverEnv(t)
		old(t, filepath.Join(e.dl, "okc"), lOKC, ".flac", 3)
		e.scanLeft(t)
		it := e.one(t, "fits")
		return e, it.ID, filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	}
	queue := func(t *testing.T, e *importEnv, id int64) {
		t.Helper()
		if _, err := e.svc.ImportLeftovers(ctx, []int64{id}, "", ""); err != nil {
			t.Fatal(err)
		}
		e.run(t)
	}
	t.Run("state of an older version", func(t *testing.T) {
		e, id, album := setup(t)
		foreign := filepath.Join(album, "01 OK Computer One.flac")
		putFile(t, foreign, "somebody else's")
		e.exec(t, `UPDATE leftover_items SET import_dir = $2, summary = $3::jsonb WHERE id = $1`, id, album,
			`{"files":3,"placed":["Radiohead/OK Computer (1997)/01 OK Computer One.flac"]}`)
		queue(t, e, id)
		if d := e.item(t, id); d.Status != "open" {
			t.Errorf("item: %+v", d.LeftoverItem)
		}
		if string(readFileT(t, foreign)) != "somebody else's" {
			t.Error("the file of someone else was replaced")
		}
	})
	t.Run("after target_exists", func(t *testing.T) {
		e, id, album := setup(t)
		last := filepath.Join(album, "03 OK Computer Three.flac")
		appear(t, importer.TempName(last, -id), last)
		queue(t, e, id)
		if d := e.item(t, id); d.Status != "open" {
			t.Fatalf("item: %+v", d.LeftoverItem)
		}
		if err := os.Remove(last); err != nil {
			t.Fatal(err)
		}
		queue(t, e, id)
		if d := e.item(t, id); d.Status != "imported" {
			t.Errorf("its own files block the retry: %+v %+v", d.LeftoverItem, d.Report)
		}
	})
}
