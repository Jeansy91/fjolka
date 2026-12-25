package cleanup

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
)

// slowFS holds back the first listing after it was read.
type slowFS struct {
	osFS
	once          sync.Once
	read, proceed chan struct{}
}

func (f *slowFS) ReadDir(d string) ([]os.DirEntry, error) {
	entries, err := f.osFS.ReadDir(d)
	f.once.Do(func() {
		close(f.read)
		<-f.proceed
	})
	return entries, err
}

// A request lists a folder, the run renames a file in it, and only then has the
// request its answer: that must not stay in the cache of the run.
func TestAStaleListingIsNotCached(t *testing.T) {
	root := t.TempDir()
	old, renamed := filepath.Join(root, "old"), filepath.Join(root, "new")
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &slowFS{read: make(chan struct{}), proceed: make(chan struct{})}
	s := &Service{root: root, disk: f}
	s.lists.start()
	stale := make(chan []string)
	go func() {
		names, _ := s.names(root)
		stale <- names
	}()
	<-f.read
	if err := s.rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	close(f.proceed)
	if got := <-stale; !slices.Equal(got, []string{"old"}) {
		t.Fatalf("the request read %v", got)
	}
	if got, _, ok := s.lists.get(root); ok {
		t.Fatalf("cached: %v", got)
	}
	if got, err := s.names(root); err != nil || !slices.Equal(got, []string{"new"}) {
		t.Fatalf("names: %v %v", got, err)
	}
	if _, _, ok := s.lists.get(root); !ok {
		t.Error("the listing of the run is not cached")
	}
}

// Requests list the duplicates while runs rename files and settle duplicates.
// Run with -race.
func TestDuplicatesAreListedDuringARun(t *testing.T) {
	e := newEnv(t)
	for i := range 3 {
		n := strconv.Itoa(i + 1)
		tags := map[string]string{"title": "Twice " + n, "artist": "A", "album": "X", "date": "2000", "track": n}
		e.audio("Old/X (2000)/twice"+n+".flac", tags)
		e.audio("A/X (2000)/0"+n+" Twice "+n+".flac", tags)
	}
	for i := range 6 {
		n := strconv.Itoa(i + 1)
		e.audio("wrong"+n+"/song.flac", map[string]string{"title": "Song " + n, "artist": "B", "album": "Y" + n, "date": "2000", "track": "1"})
	}
	e.index()
	e.scan(false)
	items := e.items(CatRename, StatusDuplicate)
	if len(items) != 3 {
		t.Fatalf("duplicates: %+v", items)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, _, err := e.svc.Items(context.Background(), CatRename, StatusDuplicate, 0, 200); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	defer wg.Wait()
	defer close(stop)
	e.apply(CatRename)
	if _, err := e.svc.Resolve(context.Background(), Resolution{IDs: []int64{items[0].ID, items[1].ID, items[2].ID}, Keep: KeepTarget}); err != nil {
		t.Fatal(err)
	}
	e.idle()
}

// scans records what the service asks the scanner to read: the folder below the
// library ("." for all of it) and whether unchanged files are read again.
func (e *env) scans() map[string]bool {
	got := map[string]bool{}
	scan := e.svc.scan
	e.svc.scan = func(ctx context.Context, dir string, reread bool) error {
		rel := e.svc.relOf(dir)
		if _, ok := got[rel]; ok {
			e.t.Errorf("%s is scanned twice", rel)
		}
		got[rel] = reread
		return scan(ctx, dir, reread)
	}
	return got
}

func TestScanAfterADuplicate(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(d *dupEnv)
		want  map[string]bool
	}{
		// The folder of the discarded file is gone with everything.
		{"folder gone", func(*dupEnv) {}, map[string]bool{"A/X (2000)": true}},
		{"folder stays", func(d *dupEnv) {
			d.song("Old/X (2000)/two.flac", "A", "X", "Two", "2")
			d.index()
		}, map[string]bool{"A/X (2000)": true, "Old/X (2000)": false}},
		// A track whose file was gone before: the folder above drops it.
		{"gone with a track left", func(d *dupEnv) {
			d.write("Old/notes.txt", "stays")
			if _, err := d.pool.Exec(context.Background(), `UPDATE tracks SET path = $2 WHERE id = $1`,
				d.extra(), d.path("Old/X (2000)/lost.flac")); err != nil {
				d.t.Fatal(err)
			}
		}, map[string]bool{"A/X (2000)": true, "Old": false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := duplicate(t, ".flac", "")
			c.setup(d)
			it := d.item()
			got := d.scans()
			d.resolve(Resolution{IDs: []int64{it.ID}, Keep: KeepTarget})
			if !maps.Equal(got, c.want) {
				t.Errorf("scanned %v, want %v", got, c.want)
			}
			var lost int
			if err := d.pool.QueryRow(context.Background(), `SELECT count(*) FROM tracks WHERE path = $1`, d.path("Old/X (2000)/lost.flac")).Scan(&lost); err != nil || lost != 0 {
				t.Errorf("%d tracks without a file are left: %v", lost, err)
			}
		})
	}
}

// extra adds a track elsewhere and returns its ID.
func (d *dupEnv) extra() int64 {
	d.t.Helper()
	d.song("extra/extra.flac", "C", "Z", "Extra", "1")
	d.index()
	id := d.trackID("extra/extra.flac")
	if err := os.RemoveAll(d.path("extra")); err != nil {
		d.t.Fatal(err)
	}
	return id
}

func TestScanAfterARename(t *testing.T) {
	e := newEnv(t)
	e.song("wrong/song.flac", "A", "X", "One", "1")
	e.index()
	e.scan(false)
	got := e.scans()
	e.apply(CatRename)
	if want := map[string]bool{".": false}; !maps.Equal(got, want) {
		t.Errorf("scanned %v, want %v", got, want)
	}
}

func TestTooManyFoldersScanEverything(t *testing.T) {
	s := &Service{root: "/music", disk: osFS{}}
	r := &runner{s: s, coverDirs: map[string]bool{}, moved: map[string]map[string]bool{}}
	for i := range maxScanDirs + 1 {
		r.coverDirs["/music/"+strconv.Itoa(i)] = true
	}
	if _, ok := r.touched(context.Background()); ok {
		t.Error("too many folders")
	}
	r.coverDirs = map[string]bool{"/music": true}
	if _, ok := r.touched(context.Background()); ok {
		t.Error("a file in the library folder itself")
	}
}
