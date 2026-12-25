package cleanup

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/scanner"
)

// foldFS behaves like a mounted Windows drive: a name is found in any case, and
// a rename between two spellings of one entry silently does nothing. The files
// underneath are on a case-sensitive disk, which keeps the tests honest about
// the spelling that ends up in the database.
type foldFS struct {
	root string
	// crash is called before a file is renamed or linked; a test ends the run
	// there with runtime.Goexit, as a dying server would.
	crash func(from, to string)
	// direct lets a rename between two spellings work, as on a 9p mount;
	// otherwise it silently does nothing, as on some others.
	direct bool
	// deny refuses a rename, like a folder with an open file.
	deny func(from, to string) bool
	// native is set when the disk under the tests ignores case itself (run
	// with TMPDIR on such a mount): then nothing is simulated.
	native bool
}

// ignoresCase probes the disk under dir.
func ignoresCase(dir string) bool {
	p := filepath.Join(dir, "probe")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		return false
	}
	defer os.Remove(p) //nolint:errcheck // test cleanup
	_, err := os.Lstat(filepath.Join(dir, "PROBE"))
	return err == nil
}

func (f *foldFS) real(p string) string {
	if f.native {
		return p
	}
	rel, err := filepath.Rel(f.root, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return p
	}
	parts := strings.Split(rel, "/")
	out := f.root
	for i, c := range parts {
		entries, _ := os.ReadDir(out)
		name := ""
		for _, e := range entries {
			if e.Name() == c {
				name = c
				break
			}
			if strings.EqualFold(e.Name(), c) {
				name = e.Name()
			}
		}
		if name == "" {
			return filepath.Join(out, filepath.Join(parts[i:]...))
		}
		out = filepath.Join(out, name)
	}
	return out
}

func (f *foldFS) Lstat(p string) (os.FileInfo, error)     { return os.Lstat(f.real(p)) }
func (f *foldFS) ReadDir(d string) ([]os.DirEntry, error) { return os.ReadDir(f.real(d)) }
func (f *foldFS) Remove(p string) error                   { return os.Remove(f.real(p)) }
func (f *foldFS) MkdirAll(d string, m os.FileMode) error  { return os.MkdirAll(f.real(d), m) }

func (f *foldFS) Link(a, b string) error {
	if f.crash != nil {
		f.crash(a, b)
	}
	return os.Link(f.real(a), f.real(b))
}

func (f *foldFS) Rename(a, b string) error {
	if f.crash != nil {
		f.crash(a, b)
	}
	if f.deny != nil && f.deny(a, b) {
		return &os.LinkError{Op: "rename", Old: a, New: b, Err: syscall.EACCES}
	}
	ra, rb := f.real(a), f.real(b)
	if !f.native && ra == rb {
		if !f.direct {
			return nil
		}
		rb = filepath.Join(filepath.Dir(ra), filepath.Base(b))
	}
	return os.Rename(ra, rb)
}

func foldEnv(t *testing.T) (*env, *foldFS) {
	e := newEnv(t)
	f := &foldFS{root: e.root, native: ignoresCase(e.root)}
	e.svc.disk = f
	return e, f
}

// song adds a track, tagged as the names should be.
func (e *env) song(rel, artist, album, title, track string) {
	e.t.Helper()
	e.audio(rel, map[string]string{"title": title, "artist": artist, "album": album, "date": "2000", "track": track})
}

func (e *env) index() {
	e.t.Helper()
	if err := e.sc.Run(context.Background(), true); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) files() []string {
	var out []string
	_ = filepath.WalkDir(e.root, func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(e.root, p)
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func (e *env) wantFiles(want ...string) {
	e.t.Helper()
	slices.Sort(want)
	if got := e.files(); !slices.Equal(got, want) {
		e.t.Errorf("files:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (e *env) tracks() map[int64]string {
	e.t.Helper()
	out := map[int64]string{}
	rows, err := e.pool.Query(context.Background(), `SELECT id, path FROM tracks`)
	if err != nil {
		e.t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			e.t.Fatal(err)
		}
		out[id] = p
	}
	return out
}

// consistent checks that every path in the database is spelled as on disk.
func (e *env) consistent() {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `
		SELECT path FROM tracks UNION SELECT cover_path FROM tracks WHERE cover_path IS NOT NULL
		UNION SELECT cover_path FROM albums WHERE cover_path IS NOT NULL`)
	if err != nil {
		e.t.Fatal(err)
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			e.t.Fatal(err)
		}
		if !spelledOnDisk(e.root, p) {
			e.t.Errorf("database path is not on disk: %s", p)
		}
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM cleanup_renames`).Scan(&n)
	if n != 0 {
		e.t.Errorf("%d renames left open", n)
	}
}

// spelledOnDisk reports whether p is there with exactly this spelling.
func spelledOnDisk(root, p string) bool {
	for ; p != root; p = filepath.Dir(p) {
		entries, err := os.ReadDir(filepath.Dir(p))
		if err != nil || !slices.ContainsFunc(entries, func(d os.DirEntry) bool { return d.Name() == filepath.Base(p) }) {
			return false
		}
	}
	return true
}

// sameRows checks that no track was lost or made anew.
func (e *env) sameRows(before map[int64]string) {
	e.t.Helper()
	e.index()
	after := e.tracks()
	for id := range before {
		if _, ok := after[id]; !ok {
			e.t.Errorf("track %d (%s) is gone", id, before[id])
		}
	}
	if len(after) != len(before) {
		e.t.Errorf("%d tracks, were %d", len(after), len(before))
	}
}

func (e *env) undo() {
	e.t.Helper()
	if err := e.svc.Undo(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	e.idle()
}

func (e *env) counts(applied, failedN int) {
	e.t.Helper()
	st, err := e.svc.Status(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	c := st.Counts[CatRename]
	if c.Applied != applied || c.Failed+c.Duplicate != failedN || c.Pending != 0 || st.Run.Status != "done" || st.Run.Failed != failedN || st.Run.Done != st.Run.Total {
		e.t.Errorf("counts %+v, run %+v %s, failed items %+v", c, st.Run, st.Run.Summary, e.items(CatRename, StatusFailed))
	}
}

func TestCaseOnlyFileName(t *testing.T) {
	e, _ := foldEnv(t)
	d := "Radiohead/OK Computer (2000)/"
	e.song(d+"05 Age Of Reason.flac", "Radiohead", "OK Computer", "Age of Reason", "5")
	e.write(d+"05 Age Of Reason.LRC", "lrc")
	e.write(d+"05 age of reason.TXT", "txt")
	e.index()
	before := e.tracks()
	e.scan(false)
	for _, it := range e.items(CatRename, "") {
		if detailOf(t, it)["conflict"] != nil {
			t.Error("a change of case is marked as a conflict")
		}
	}
	e.apply(CatRename)
	e.counts(1, 0)
	e.wantFiles(d+"05 Age of Reason.flac", d+"05 Age of Reason.LRC", d+"05 Age of Reason.TXT")
	e.consistent()
	e.undo()
	e.wantFiles(d+"05 Age Of Reason.flac", d+"05 Age Of Reason.LRC", d+"05 age of reason.TXT")
	e.consistent()
	e.sameRows(before)
}

func TestCaseOfFolders(t *testing.T) {
	e, _ := foldEnv(t)
	// The artist folder is wrong for both albums, one album folder as well, and
	// one file name too. "100% _" are no patterns.
	e.song("black sabbath/100% _A (2000)/01 One.flac", "Black Sabbath", "100% _A", "One", "1")
	e.song("black sabbath/100% _A (2000)/02 two.flac", "Black Sabbath", "100% _A", "Two", "2")
	e.song("black sabbath/the end (2000)/01 three.flac", "Black Sabbath", "The End", "Three", "1")
	e.write("black sabbath/100% _A (2000)/01 one.lrc", "one")
	e.write("black sabbath/the end (2000)/01 three.txt", "three")
	e.write("black sabbath/the end (2000)/cover.jpg", "jpeg")
	e.write("black sabbath/artist.nfo", "<artist/>")
	e.index()
	before := e.tracks()
	original := e.files()
	e.scan(false)
	e.apply(CatRename)
	e.counts(3, 0)
	e.wantFiles("Black Sabbath/100% _A (2000)/01 One.flac", "Black Sabbath/100% _A (2000)/01 one.lrc", "Black Sabbath/100% _A (2000)/02 Two.flac",
		"Black Sabbath/The End (2000)/01 Three.flac", "Black Sabbath/The End (2000)/01 Three.txt", "Black Sabbath/The End (2000)/cover.jpg", "Black Sabbath/artist.nfo")
	e.consistent()
	e.undo()
	e.wantFiles(original...)
	e.consistent()
	if pend := e.items(CatRename, StatusPending); len(pend) != 3 {
		t.Errorf("%d items can be applied again", len(pend))
	}
	e.sameRows(before)
}

func TestFirstSpellingOfAFolderWinsAndStoredCaseIsFixed(t *testing.T) {
	e, _ := foldEnv(t)
	e.song("abc/X (2000)/01 One.flac", "Abc", "X", "One", "1")
	e.song("abc/X (2000)/02 two.flac", "Abc", "X", "Two", "2")
	e.index()
	e.scan(false)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE cleanup_items SET detail = jsonb_set(detail, '{to}', '"ABC/X (2000)/02 Two.flac"') WHERE detail->>'from' LIKE '%two%'`); err != nil {
		t.Fatal(err)
	}
	// The database has another case than the disk.
	if _, err := e.pool.Exec(ctx, `UPDATE tracks SET path = replace(path, '/abc/', '/aBc/')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE cleanup_items SET detail = jsonb_set(detail, '{from}', to_jsonb(replace(detail->>'from', 'abc/', 'aBc/'))) WHERE category = 'rename'`); err != nil {
		t.Fatal(err)
	}
	e.scanlessApply(t)
	e.wantFiles("Abc/X (2000)/01 One.flac", "Abc/X (2000)/02 Two.flac")
	e.consistent()
}

func (e *env) scanlessApply(t *testing.T) {
	e.apply(CatRename)
	if f := e.items(CatRename, StatusFailed); len(f) != 0 {
		t.Errorf("failed: %+v", f)
	}
}

// swapped builds a chain (01 -> 02 -> 03) and a circle (04 <-> 05), each file
// with lyrics that name it.
func swapped(e *env) map[int64]string {
	d := "A/X (2000)/"
	for _, f := range [][3]string{{"01 Song", "Song", "2"}, {"02 Song", "Song", "3"}, {"04 Other", "Other", "5"}, {"05 Other", "Other", "4"}} {
		e.song(d+f[0]+".flac", "A", "X", f[1], f[2])
		e.write(d+f[0]+".lrc", f[0])
		e.write(d+f[0]+".txt", f[0])
	}
	e.index()
	return e.tracks()
}

// lyricsFollow checks that each track still has the lyrics it started with.
func (e *env) lyricsFollow(before map[int64]string) {
	e.t.Helper()
	now := e.tracks()
	for id, old := range before {
		for _, ext := range []string{".lrc", ".txt"} {
			want := stemOf(filepath.Base(old))
			if b, err := os.ReadFile(stemOf(now[id]) + ext); err != nil || string(b) != want {
				e.t.Errorf("%s has the %s lyrics %q, want %q (%v)", now[id], ext, b, want, err)
			}
		}
	}
}

func TestChainsAndCircles(t *testing.T) {
	for _, mode := range []string{"case-sensitive", "case-insensitive"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			if mode == "case-insensitive" {
				e.svc.disk = &foldFS{root: e.root}
			}
			before := swapped(e)
			e.scan(false)
			e.apply(CatRename)
			e.counts(4, 0)
			for id, old := range before {
				got := filepath.Base(e.tracks()[id])
				want := map[string]string{"01 Song.flac": "02 Song.flac", "02 Song.flac": "03 Song.flac", "04 Other.flac": "05 Other.flac", "05 Other.flac": "04 Other.flac"}[filepath.Base(old)]
				if got != want {
					t.Errorf("%s became %s, want %s", old, got, want)
				}
			}
			if n := len(e.files()); n != 12 {
				t.Errorf("files: %v", e.files())
			}
			e.lyricsFollow(before)
			e.consistent()
			e.undo()
			for id, old := range before {
				if e.tracks()[id] != old {
					t.Errorf("undo left %s at %s", old, e.tracks()[id])
				}
			}
			e.lyricsFollow(before)
			e.consistent()
			e.sameRows(before)
		})
	}
}

func TestSeparateFilesAndTakenLyricsStay(t *testing.T) {
	e := newEnv(t) // case-sensitive: "Foo" and "foo" are two files
	if ignoresCase(e.root) {
		t.Skip("the disk ignores case")
	}
	d := "A/X (2000)/"
	e.song(d+"01 foo.flac", "A", "X", "Foo", "1")
	e.song(d+"02 bar.flac", "A", "X", "Bar", "2")
	e.write(d+"02 bar.lrc", "mine")
	e.write(d+"02 Bar.lrc", "somebody else's")
	if err := os.Link(e.path(d+"01 foo.flac"), e.path(d+"01 Foo.flac")); err != nil {
		t.Fatal(err)
	}
	e.index()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `DELETE FROM tracks WHERE path = $1`, e.path(d+"01 Foo.flac")); err != nil {
		t.Fatal(err)
	}
	e.scan(false)
	e.apply(CatRename) // the duplicate is not part of "apply all"
	st, _ := e.svc.Status(ctx)
	if c := st.Counts[CatRename]; c.Applied != 1 || c.Duplicate != 1 || st.Run.Total != 1 {
		t.Errorf("counts %+v, run %+v", c, st.Run)
	}
	e.wantFiles(d+"01 foo.flac", d+"01 Foo.flac", d+"02 Bar.flac", d+"02 bar.lrc", d+"02 Bar.lrc")
	if b, _ := os.ReadFile(e.path(d + "02 Bar.lrc")); string(b) != "somebody else's" {
		t.Error("lyrics were overwritten")
	}
	if !strings.Contains(string(st.Run.Summary), `"lyricsLeft": 1`) {
		t.Errorf("summary: %s", st.Run.Summary)
	}
	e.consistent()
}

// restart makes the service again, as after a crash.
func (e *env) restart(f *foldFS) {
	e.t.Helper()
	f.crash = nil
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.sc = scanner.New(e.pool, e.root, 1, log) // the dead run still holds the old one
	svc, err := New(context.Background(), Options{
		Pool: e.pool, LibraryDir: e.root, Log: log, Pause: -1, disk: f, Hold: e.sc.Hold,
		Config: func(context.Context) (Config, error) { return e.cfg, nil },
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.svc = svc
}

// lyricsBesideAudio checks that every lyrics file is named after an audio file.
func (e *env) lyricsBesideAudio() {
	e.t.Helper()
	all := e.files()
	for _, f := range all {
		if isLyricsExt(filepath.Ext(f)) && !slices.Contains(all, stemOf(f)+".flac") {
			e.t.Errorf("lyrics left behind: %v", all)
		}
	}
}

func TestCrashInTheMiddle(t *testing.T) {
	temp := func(p string) bool { return strings.HasPrefix(filepath.Base(p), "fjolka-rename-") }
	lrc := func(p string) bool { return filepath.Ext(p) == ".lrc" }
	for name, c := range map[string]struct {
		dir   string // the album folder before
		undo  bool   // crash while undoing
		crash func(from, to string) bool
	}{
		"between the steps of a file":   {"Abc/X (2000)/", false, func(from, to string) bool { return temp(from) && filepath.Ext(to) == ".flac" }},
		"between the steps of a folder": {"abc/x (2000)/", false, func(from, to string) bool { return temp(from) && filepath.Ext(to) == "" }},
		"before the lyrics":             {"Abc/X (2000)/", false, func(from, _ string) bool { return lrc(from) }},
		"between the steps of lyrics":   {"Abc/X (2000)/", false, func(from, to string) bool { return temp(from) && lrc(to) }},
		"before lyrics of a new folder": {"old/X (2000)/", false, func(from, _ string) bool { return lrc(from) }},
		"undo, after the lyrics":        {"Abc/X (2000)/", true, func(from, to string) bool { return temp(from) && filepath.Ext(to) == ".flac" }},
		"undo of a move, after lyrics":  {"old/X (2000)/", true, func(from, _ string) bool { return filepath.Ext(from) == ".flac" }},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := foldEnv(t)
			e.song(c.dir+"01 one.flac", "Abc", "X", "One", "1")
			e.write(c.dir+"01 one.lrc", "one")
			e.index()
			before := e.tracks()
			e.scan(false)
			if c.undo {
				e.apply(CatRename)
			}
			crashed := false
			f.crash = func(from, to string) {
				if c.crash(from, to) {
					crashed = true
					runtime.Goexit()
				}
			}
			if c.undo {
				e.undo()
			} else {
				e.apply(CatRename)
			}
			if !crashed {
				t.Fatal("did not get there")
			}
			e.restart(f)
			e.consistent()
			e.lyricsBesideAudio()
			if n := len(e.files()); n != 2 {
				t.Errorf("files: %v", e.files())
			}
			e.sameRows(before)
		})
	}
}

func TestCrashInACircle(t *testing.T) {
	e, f := foldEnv(t)
	before := swapped(e)
	e.scan(false)
	crashed := false
	f.crash = func(from, _ string) {
		// The first file has the temporary name, its lyrics not yet.
		if filepath.Ext(from) == ".lrc" && strings.HasPrefix(filepath.Base(from), "04 ") {
			crashed = true
			runtime.Goexit()
		}
	}
	e.apply(CatRename)
	if !crashed {
		t.Fatal("did not get there")
	}
	e.restart(f)
	e.consistent()
	e.lyricsFollow(before)
	e.sameRows(before)
}

func TestDirectCaseRenameNeedsNoTemporaryName(t *testing.T) {
	e, f := foldEnv(t)
	if f.native {
		t.Skip("the disk decides what a direct rename does")
	}
	f.direct = true
	e.song("abc/x (2000)/01 one.flac", "Abc", "X", "One", "1")
	e.write("abc/x (2000)/01 one.lrc", "one")
	e.index()
	before := e.tracks()
	e.scan(false)
	f.crash = func(from, to string) {
		if strings.Contains(from+to, "fjolka-rename-") {
			t.Errorf("temporary name used: %s -> %s", from, to)
		}
	}
	e.apply(CatRename)
	e.counts(1, 0)
	e.wantFiles("Abc/X (2000)/01 One.flac", "Abc/X (2000)/01 One.lrc")
	e.consistent()
	e.undo()
	e.wantFiles("abc/x (2000)/01 one.flac", "abc/x (2000)/01 one.lrc")
	e.consistent()
	e.sameRows(before)
}

func TestFolderWithAnOpenFile(t *testing.T) {
	short := []time.Duration{time.Millisecond, time.Millisecond}
	open, stuck := openPauses, stuckPauses
	openPauses, stuckPauses = short, short
	defer func() { openPauses, stuckPauses = open, stuck }()
	folder := func(from string) bool { return filepath.Base(from) == "abc" }
	for name, c := range map[string]struct {
		direct   bool
		refusals int // of renaming the folder "abc"
		applied  bool
		tries    int
	}{
		"once, two steps":    {false, 1, true, 3}, // refused, the direct no-op, the first step
		"once, direct":       {true, 1, true, 2},
		"permanently":        {false, 99, false, 3}, // the second file doesn't wait again
		"permanently direct": {true, 99, false, 3},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := foldEnv(t)
			if f.native && c.direct {
				t.Skip("the disk decides what a direct rename does")
			}
			f.direct = c.direct
			e.song("abc/X (2000)/01 One.flac", "Abc", "X", "One", "1")
			e.song("abc/X (2000)/02 Two.flac", "Abc", "X", "Two", "2")
			e.index()
			e.scan(false)
			tries := 0
			f.deny = func(from, _ string) bool {
				if !folder(from) {
					return false
				}
				tries++
				return tries <= c.refusals
			}
			e.apply(CatRename)
			if tries != c.tries {
				t.Errorf("%d tries, want %d", tries, c.tries)
			}
			if c.applied {
				e.counts(2, 0)
				e.wantFiles("Abc/X (2000)/01 One.flac", "Abc/X (2000)/02 Two.flac")
			} else {
				failedItems := e.items(CatRename, StatusFailed)
				if len(failedItems) != 2 || failedItems[0].Error != "in_use" || failedItems[1].Error != "in_use" {
					t.Errorf("failed: %+v", failedItems)
				}
				e.wantFiles("abc/X (2000)/01 One.flac", "abc/X (2000)/02 Two.flac")
			}
			e.consistent()
		})
	}
}

func TestSecondStepIsRetried(t *testing.T) {
	short := []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	stuck := stuckPauses
	stuckPauses = short
	defer func() { stuckPauses = stuck }()
	e, f := foldEnv(t)
	e.song("abc/X (2000)/01 One.flac", "Abc", "X", "One", "1")
	e.index()
	e.scan(false)
	refused := 0
	f.deny = func(from, _ string) bool {
		if strings.HasPrefix(filepath.Base(from), "fjolka-rename-") && refused < 3 {
			refused++
			return true
		}
		return false
	}
	e.apply(CatRename)
	e.counts(1, 0)
	e.wantFiles("Abc/X (2000)/01 One.flac")
	e.consistent()
}
