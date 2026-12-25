package cleanup

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
)

// appendAPE puts an empty APEv2 block at the end of a file.
func (e *env) appendAPE(rel string) {
	e.t.Helper()
	b := make([]byte, 32)
	copy(b, "APETAGEX")
	binary.LittleEndian.PutUint32(b[8:], 2000)
	binary.LittleEndian.PutUint32(b[12:], 32)
	e.appendTo(rel, b)
}

func (e *env) appendTo(rel string, b []byte) {
	e.t.Helper()
	f, err := os.OpenFile(e.path(rel), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(b); err != nil {
		e.t.Fatal(err)
	}
}

// junk adds n songs with a tag to remove, indexed and scanned.
func junk(t *testing.T, n int, mod ...func(*Options)) (*env, []string) {
	t.Helper()
	e := newEnv(t, mod...)
	var rels []string
	for i := 1; i <= n; i++ {
		rel := fmt.Sprintf("A/X (2000)/%02d Song %d.flac", i, i)
		e.audio(rel, map[string]string{"title": fmt.Sprintf("Song %d", i), "artist": "A", "album": "X", "date": "2000", "track": fmt.Sprint(i), "comment": "junk"})
		rels = append(rels, rel)
	}
	e.index()
	e.scan(false)
	return e, rels
}

func (e *env) clean(rel string) bool {
	_, ok := tagsOf(e.t, e.path(rel))["DESCRIPTION"]
	_, ok2 := tagsOf(e.t, e.path(rel))["COMMENT"]
	return !ok && !ok2
}

func (e *env) noLeftovers(tempDir string) {
	e.t.Helper()
	if h := e.hiddenTemps(); len(h) > 0 {
		e.t.Errorf("temporary files left: %v", h)
	}
	if tempDir != "" {
		if left, _ := os.ReadDir(tempDir); len(left) > 0 {
			e.t.Errorf("local copies left: %v", left)
		}
	}
}

func withTempDir(dir string) func(*Options) { return func(o *Options) { o.TempDir = dir } }

func TestTagsAreRewrittenInALocalCopy(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "cleanup")
	e, rels := junk(t, 1, withTempDir(tmp))
	if err := os.Chmod(e.path(rels[0]), 0o640); err != nil {
		t.Fatal(err)
	}
	var copies []string
	e.svc.replaceHook = func(string) {
		entries, _ := os.ReadDir(tmp)
		for _, d := range entries {
			copies = append(copies, d.Name())
		}
	}
	e.apply(CatTags)
	if len(copies) != 1 || !e.clean(rels[0]) {
		t.Errorf("copies %v, clean %v", copies, e.clean(rels[0]))
	}
	if fi, err := os.Stat(e.path(rels[0])); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v %v", fi.Mode(), err)
	}
	e.noLeftovers(tmp)
}

func TestWithoutATemporaryFolderTheLibraryIsUsed(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e, rels := junk(t, 1, withTempDir(file))
	e.apply(CatTags)
	if !e.clean(rels[0]) || e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'tags' AND status = 'applied'`) != 1 {
		t.Error("not applied")
	}
	e.noLeftovers("")
}

func TestAFileThatChangedMeanwhileStays(t *testing.T) {
	tmp := t.TempDir()
	e, rels := junk(t, 1, withTempDir(tmp))
	e.svc.replaceHook = func(string) { e.appendTo(rels[0], []byte("more")) }
	e.apply(CatTags)
	if e.clean(rels[0]) {
		t.Error("the changed file was replaced")
	}
	if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'tags' AND status = 'failed' AND error LIKE 'the file changed%'`); n != 1 {
		t.Errorf("%d failed", n)
	}
	if n := e.count(`SELECT count(*) FROM cleanup_undo`); n != 0 {
		t.Errorf("%d undo steps", n)
	}
	e.noLeftovers(tmp)
}

func TestOldTemporaryCopiesAreRemovedAtTheStart(t *testing.T) {
	tmp := t.TempDir()
	for _, d := range []string{workPrefix + "1", "other"} {
		if err := os.Mkdir(filepath.Join(tmp, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	newEnv(t, withTempDir(tmp))
	left, _ := os.ReadDir(tmp)
	if len(left) != 1 || left[0].Name() != "other" {
		t.Errorf("left: %v", left)
	}
}

func TestSeveralFilesAtOnceButNeverOneTwice(t *testing.T) {
	e, rels := junk(t, 12)
	// A second finding of the same track.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO cleanup_items (scan_id, category, track_id, path, detail)
		SELECT scan_id, category, track_id, path, detail FROM cleanup_items, generate_series(1, 3) WHERE category = 'tags' ORDER BY id LIMIT 3`); err != nil {
		t.Fatal(err)
	}
	e.svc.workers = 4
	var mu sync.Mutex
	running := map[int64]bool{}
	most := 0
	e.svc.itemHook = func(it pendingItem) func() {
		mu.Lock()
		if running[it.trackID] {
			t.Errorf("track %d twice at once", it.trackID)
		}
		running[it.trackID] = true
		most = max(most, len(running))
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		return func() {
			mu.Lock()
			delete(running, it.trackID)
			mu.Unlock()
		}
	}
	e.apply(CatTags)
	if most < 2 || most > 4 {
		t.Errorf("%d at once", most)
	}
	for _, rel := range rels {
		if !e.clean(rel) {
			t.Errorf("%s not clean", rel)
		}
	}
	st, _ := e.svc.Status(context.Background())
	if st.Run.Done != 15 || st.Run.Failed != 0 {
		t.Errorf("run: %+v", st.Run)
	}
}

func TestSongsThatShareALyricsFile(t *testing.T) {
	e := newEnv(t)
	for _, ext := range []string{"flac", "mp3"} {
		e.audio("A/X (2000)/01 One."+ext, map[string]string{"title": "One", "artist": "A", "album": "X", "date": "2000", "track": "1", "lyrics": "words"})
	}
	e.index()
	e.scan(false)
	e.svc.workers = 4
	e.apply(CatLyrics)
	if !e.exists("A/X (2000)/01 One.lrc") || e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'lyrics' AND status = 'failed'`) != 0 {
		t.Error("lyrics not written once")
	}
	e.noLeftovers("")
}

func TestAStoppedRunLeavesTheRestPendingAndCanBeUndone(t *testing.T) {
	tmp := t.TempDir()
	e, rels := junk(t, 16, withTempDir(tmp))
	e.svc.workers = 4
	var mu sync.Mutex
	started := 0
	e.svc.itemHook = func(pendingItem) func() {
		mu.Lock()
		defer mu.Unlock()
		if started++; started == 10 {
			e.svc.mu.Lock()
			e.svc.cancel()
			e.svc.mu.Unlock()
		}
		return func() {}
	}
	e.apply(CatTags)
	e.svc.itemHook = nil
	ctx := context.Background()
	applied := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'tags' AND status = 'applied'`)
	pending := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'tags' AND status = 'pending'`)
	if applied+pending != 16 || applied == 0 || pending < 6 {
		t.Errorf("%d applied, %d pending", applied, pending)
	}
	cleaned := 0
	for _, rel := range rels {
		if e.clean(rel) {
			cleaned++
		}
	}
	if cleaned != applied {
		t.Errorf("%d files changed, %d items applied", cleaned, applied)
	}
	e.noLeftovers(tmp)
	st, _ := e.svc.Status(ctx)
	if st.Run.Status != "failed" || !st.Run.Undoable {
		t.Fatalf("run: %+v", st.Run)
	}
	e.undo()
	for _, rel := range rels {
		if e.clean(rel) {
			t.Errorf("%s was not restored", rel)
		}
	}
	if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'tags' AND status = 'pending'`); n != 16 {
		t.Errorf("%d pending after the undo", n)
	}
}

// killed leaves the database as a server that died during the last run does: the
// run still runs and the items have no status.
func (e *env) killed(cat string) {
	e.t.Helper()
	e.pendingAgain(cat)
	if _, err := e.pool.Exec(context.Background(), `UPDATE cleanup_runs SET status = 'running', finished_at = NULL, summary = '{}'`); err != nil {
		e.t.Fatal(err)
	}
}

// startAgain replaces the service by a new one, as a restart of the server does.
func (e *env) startAgain() {
	e.t.Helper()
	svc, err := New(context.Background(), Options{
		Pool: e.pool, LibraryDir: e.root, Pause: -1, Hold: e.sc.Hold,
		Config: func(context.Context) (Config, error) { return e.cfg, nil },
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.svc = svc
}

func TestAnInterruptedRunCanBeUndone(t *testing.T) {
	e, rels := junk(t, 2)
	e.apply(CatTags)
	e.killed(CatTags)
	e.startAgain()
	st, _ := e.svc.Status(context.Background())
	if st.Run.Status != "failed" || !st.Run.Undoable {
		t.Fatalf("run: %+v", st.Run)
	}
	e.undo()
	for _, rel := range rels {
		if e.clean(rel) {
			t.Errorf("%s was not restored", rel)
		}
	}
}

// A step is logged, but the file never left or is back already.
func TestUndoOfAMoveThatDidNotHappen(t *testing.T) {
	e := newEnv(t)
	e.write("A/gone.lrc", "[00:01.00]nobody")
	e.scan(false)
	e.apply(CatOrphans)
	run := e.count(`SELECT max(id) FROM cleanup_runs`)
	if err := os.MkdirAll(e.path("A"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(e.path(fmt.Sprintf("%s/%d/A/gone.lrc", TrashDir, run)), e.path("A/gone.lrc")); err != nil {
		t.Fatal(err)
	}
	e.killed(CatOrphans)
	e.startAgain()
	e.undo()
	st, _ := e.svc.Status(context.Background())
	if st.Run.Status != "undone" || st.Run.Failed != 0 || !e.exists("A/gone.lrc") {
		t.Errorf("run: %+v", st.Run)
	}
}

func TestTheStartRemovesTemporaryFilesOfAnInterruptedRun(t *testing.T) {
	e, _ := junk(t, 3)
	e.apply(CatTags)
	run := e.count(`SELECT max(id) FROM cleanup_runs`)
	e.killed(CatTags)
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM cleanup_undo`); err != nil {
		t.Fatal(err)
	}
	// One was set aside by a migration before the start looked.
	if _, err := e.pool.Exec(context.Background(), `UPDATE cleanup_items SET status = 'ignored' WHERE category = 'tags' AND path LIKE '%01 Song 1.flac'`); err != nil {
		t.Fatal(err)
	}
	dir := "A/X (2000)/"
	gone := []string{
		fmt.Sprintf("%s.fjolka-%d-01 Song 1.flac", dir, run),
		fmt.Sprintf("%s.fjolka-strip-.fjolka-%d-02 Song 2.flac", dir, run),
		fmt.Sprintf("%s.fjolka-%d-03 Song 3.lrc", dir, run),
	}
	stay := []string{fmt.Sprintf("%s.fjolka-%d-other.flac", dir, run), fmt.Sprintf("%s.fjolka-%d-01 Song 1.flac", dir, run+1)}
	for _, rel := range slices.Concat(gone, stay) {
		e.write(rel, "x")
	}
	link := fmt.Sprintf("%s.fjolka-%d-02 Song 2.flac", dir, run)
	if err := os.Symlink(e.path(stay[0]), e.path(link)); err != nil {
		t.Fatal(err)
	}
	e.startAgain()
	for _, rel := range gone {
		if e.exists(rel) {
			t.Errorf("%s is still there", rel)
		}
	}
	for _, rel := range append(stay, link) {
		if !e.exists(rel) {
			t.Errorf("%s was removed", rel)
		}
	}
}

func TestATagsRunSettlesTheContainers(t *testing.T) {
	e := newEnv(t)
	var rels []string
	for i := 1; i <= 2; i++ {
		rel := fmt.Sprintf("A/X (2000)/%02d Song.mp3", i)
		e.audio(rel, map[string]string{"title": "Song", "artist": "A", "album": "X", "date": "2000", "track": fmt.Sprint(i), "comment": "junk"})
		e.appendAPE(rel)
		rels = append(rels, rel)
	}
	e.index()
	e.scan(false)
	containers := e.items(CatContainers, "")
	if len(containers) != 2 {
		t.Fatalf("%d containers findings", len(containers))
	}
	if err := e.svc.Ignore(context.Background(), []int64{containers[1].ID}, true); err != nil {
		t.Fatal(err)
	}
	e.apply(CatTags)
	if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'containers' AND status = 'skipped' AND error = 'with_tags'`); n != 1 {
		t.Errorf("%d settled", n)
	}
	if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'containers' AND status = 'ignored'`); n != 1 {
		t.Errorf("%d ignored", n)
	}
	if rep, err := importer.InspectTags(e.path(rels[0])); err != nil || !rep.Clean() {
		t.Errorf("not clean: %v %v", rep, err)
	}
}

func TestHarmlessContainersAreNoFinding(t *testing.T) {
	e := newEnv(t)
	tags := map[string]string{"title": "Song", "artist": "A", "album": "X", "date": "2000", "track": "1"}
	e.audio("A/X (2000)/01 Song.mp3", tags, "-id3v2_version", "3", "-write_id3v1", "1")
	tags["track"] = "2"
	e.audio("A/X (2000)/02 Song.mp3", tags, "-id3v2_version", "3", "-write_id3v1", "1")
	e.appendAPE("A/X (2000)/02 Song.mp3")
	e.index()
	e.scan(false)
	items := e.items(CatContainers, "")
	if len(items) != 1 || items[0].Path != "A/X (2000)/02 Song.mp3" || len(detailOf(t, items[0])["problems"].([]any)) != 3 {
		t.Fatalf("findings: %+v", items)
	}
	// Such a file is fixed completely.
	e.apply(CatContainers)
	if rep, err := importer.InspectTags(e.path("A/X (2000)/02 Song.mp3")); err != nil || !rep.Clean() {
		t.Errorf("not clean: %v %v", rep, err)
	}
	if err := e.svc.Undo(context.Background()); err == nil {
		t.Error("container changes can't be undone")
	}
	// One put back from "Ignoriert" is applied as well.
	var id int64
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO cleanup_items (scan_id, category, track_id, path, detail)
		SELECT max(s.id), 'containers', t.id, 'A/X (2000)/01 Song.mp3', '{}' FROM cleanup_scans s, tracks t WHERE t.path = $1 GROUP BY t.id RETURNING id`,
		e.path("A/X (2000)/01 Song.mp3")).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.apply(CatContainers, id)
	if rep, err := importer.InspectTags(e.path("A/X (2000)/01 Song.mp3")); err != nil || !rep.Clean() {
		t.Errorf("not applied: %v %v", rep, err)
	}
}

func TestTheMigrationSetsHarmlessContainersAside(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.scan(false)
	var scan int64
	if err := e.pool.QueryRow(ctx, `SELECT max(id) FROM cleanup_scans`).Scan(&scan); err != nil {
		t.Fatal(err)
	}
	p := func(code, detail string) string { return fmt.Sprintf(`{"code":%q,"detail":%q}`, code, detail) }
	v23, v22, v1 := p("id3v2_version", "2.3"), p("id3v2_version", "2.2"), p("id3v1", "")
	cases := []struct{ name, format, problems, status, want string }{
		{"v23", "mp3", v23, "pending", "ignored"},
		{"v1", "mp3", v1, "pending", "ignored"},
		{"both", "mp3", v23 + "," + v1, "failed", "ignored"},
		{"v22", "mp3", v22 + "," + v1, "pending", "pending"},
		{"ape", "mp3", v23 + "," + p("apev2", ""), "pending", "pending"},
		{"repeated", "mp3", v1 + "," + p("duplicate_value", "GENRE"), "pending", "pending"},
		{"flac", "flac", v1, "pending", "pending"},
		{"done", "mp3", v1, "applied", "applied"},
	}
	for _, c := range cases {
		if _, err := e.pool.Exec(ctx, `INSERT INTO cleanup_items (scan_id, category, path, detail, status) VALUES ($1, 'containers', $2, $3, $4)`,
			scan, c.name, fmt.Sprintf(`{"format":%q,"problems":[%s]}`, c.format, c.problems), c.status); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := os.ReadFile("../db/migrations/0044_cleanup_harmless_containers.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if n := e.count(`SELECT count(*) FROM cleanup_items WHERE path = $1 AND status = $2`, c.name, c.want); n != 1 {
			t.Errorf("%s is not %s", c.name, c.want)
		}
	}
}

func TestScanWorkersResume(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 24; i++ {
		e.audio(fmt.Sprintf("A/X (2000)/%02d Song.flac", i), map[string]string{"title": "Song", "artist": "A", "album": "X", "date": "2000", "track": fmt.Sprint(i), "comment": "junk"})
	}
	e.index()
	e.svc.workers = 4
	e.svc.pause = 50 * time.Millisecond
	ctx := context.Background()
	if err := e.svc.StartScan(ctx, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	e.svc.Pause()
	e.idle()
	if st, _ := e.svc.Status(ctx); st.Scan.Status != "paused" {
		t.Fatalf("status %s", st.Scan.Status)
	}
	e.svc.pause = 0
	if err := e.svc.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	st, _ := e.svc.Status(ctx)
	if st.Scan.Status != "ready" || st.Scan.Done != 24 || st.Counts[CatTags].Pending != 24 {
		t.Fatalf("resumed: %+v %+v", st.Scan, st.Counts)
	}
	// Stored in the order of the tracks.
	if n := e.count(`SELECT count(*) FROM (SELECT track_id, lag(track_id) OVER (ORDER BY id) AS before FROM cleanup_items WHERE category = 'tags') x WHERE before >= track_id`); n != 0 {
		t.Errorf("%d out of order", n)
	}
}
