package cleanup

import (
	"context"
	"os"
	"testing"
	"time"
)

// pendingAgain is what a server leaves that dies before it stores the status.
func (e *env) pendingAgain(cat string) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE cleanup_items SET status = 'pending', error = '', run_id = NULL WHERE category = $1`, cat); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestAnOrphanThatIsAlreadyInTheTrash(t *testing.T) {
	e := newEnv(t)
	e.write("A/gone.lrc", "[00:01.00]nobody")
	e.scan(false)
	e.apply(CatOrphans)
	e.pendingAgain(CatOrphans)
	e.apply(CatOrphans)
	if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = 'orphans' AND status = 'skipped' AND error = 'missing'`); n != 1 {
		t.Errorf("%d skipped", n)
	}
	if n := e.count(`SELECT count(*) FROM cleanup_undo`); n != 1 {
		t.Errorf("%d undo steps", n)
	}
}

func TestAFileThatIsGoneIsSkipped(t *testing.T) {
	e := newEnv(t)
	const rel = "wrong/song.flac"
	e.audio(rel, map[string]string{"title": "One", "artist": "A", "album": "X", "date": "2000", "track": "1", "comment": "junk", "lyrics": "words"})
	e.index()
	e.scan(false)
	if err := os.Remove(e.path(rel)); err != nil {
		t.Fatal(err)
	}
	for _, cat := range []string{CatTags, CatLyrics, CatRename} /* rename last: it scans the library */ {
		e.apply(cat)
		if n := e.count(`SELECT count(*) FROM cleanup_items WHERE category = $1 AND status = 'skipped' AND error = 'missing'`, cat); n != 1 {
			t.Errorf("%s: %d skipped", cat, n)
		}
	}
	if n := e.count(`SELECT count(*) FROM cleanup_undo`); n != 0 {
		t.Errorf("%d undo steps", n)
	}
}

func TestTrashNumbersAreKept(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.svc.now = func() time.Time { return now }
	want := func(files int, why string) {
		t.Helper()
		if got := e.svc.trashInfo().Files; got != files {
			t.Errorf("%s: %d files, want %d", why, got, files)
		}
	}
	e.write(TrashDir+"/1/a.lrc", "a")
	want(1, "first count")
	e.write(TrashDir+"/1/b.lrc", "b")
	now = now.Add(time.Hour)
	want(1, "no job, not counted again")

	if err := e.svc.begin("apply"); err != nil {
		t.Fatal(err)
	}
	want(2, "a run works and the numbers are old")
	e.write(TrashDir+"/1/c.lrc", "c")
	want(2, "a run works and the numbers are new")
	now = now.Add(trashMaxAge)
	want(3, "a run works, half a minute later")
	e.write(TrashDir+"/1/d.lrc", "d")
	e.svc.end()
	want(4, "the run ended")

	if err := e.svc.EmptyTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	want(0, "emptied")
}
