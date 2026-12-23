package artistfiles

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func pngBytes(seed int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, 8, 8))
	m.Set(0, 0, color.RGBA{uint8(seed), 0, 0, 255})
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

type fakeImages struct {
	calls int
	err   error
}

func (f *fakeImages) Download(context.Context, string, int64) ([]byte, error) {
	f.calls++
	return pngBytes(9), f.err
}

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	root  string
	cache string
	img   *fakeImages
	svc   *Service
	ro    error // what Writable answers
	n     int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, pool: testdb.New(t), root: t.TempDir(), cache: t.TempDir(), img: &fakeImages{}}
	e.svc = New(Options{
		Pool: e.pool, Settings: settings.New(e.pool), MusicDir: e.root, Dir: e.cache, Images: e.img, Online: true,
		Writable: func(string) error { return e.ro }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return e
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

// str is the single value of a query, "<nil>" for NULL or no row.
func (e *env) str(q string, args ...any) string {
	e.t.Helper()
	var s *string
	_ = e.pool.QueryRow(context.Background(), q, args...).Scan(&s)
	if s == nil {
		return "<nil>"
	}
	return *s
}

func (e *env) artist(name, mb string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO artists (name, name_key, sort_key, search_key, mbid) VALUES ($1, lower($1), lower($1), lower($1), nullif($2, '')::uuid)
		RETURNING id`, name, mb).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// album adds an album of an artist with one track at rel.
func (e *env) album(artist int64, rel string) {
	e.t.Helper()
	e.n++
	e.put(rel, []byte("audio"))
	var album int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) VALUES ($1, $2, $1, $1, $1) RETURNING id`, rel, artist).Scan(&album); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key, genre)
		VALUES ($1, 1, 1, 't', $2, $3, 'flac', 't', 'Trip Hop')`, e.path(rel), album, artist)
}

// looked stores what the artist info job would have found.
func (e *env) looked(id int64) {
	e.t.Helper()
	name := cacheName(pngBytes(1), ".png")
	if err := os.WriteFile(filepath.Join(e.cache, name), pngBytes(1), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`INSERT INTO artist_info (artist_id, bio_de, bio_en, wikipedia_de_url, wikipedia_en_url, image_source, image_path, image_url, image_rev, background_url)
		VALUES ($1, 'Eine Sängerin.', 'A singer.', 'https://de.wikipedia.org/wiki/X', 'https://en.wikipedia.org/wiki/X', 'wikipedia', $2, 'u', 1, 'https://fanart.tv/bg.jpg')`, id, name)
}

func (e *env) path(rel string) string { return filepath.Join(e.root, filepath.FromSlash(rel)) }

func (e *env) put(rel string, b []byte) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.path(rel)), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(rel), b, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) read(rel string) string {
	b, err := os.ReadFile(e.path(rel))
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func (e *env) entries(rel string) string {
	e.t.Helper()
	list, err := os.ReadDir(e.path(rel))
	if err != nil {
		e.t.Fatal(err)
	}
	var names []string
	for _, f := range list {
		names = append(names, f.Name())
	}
	return strings.Join(names, " ")
}

func (e *env) writeOn(lang string) {
	e.t.Helper()
	on := true
	if err := e.svc.SetSettings(context.Background(), &on, lang); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run() Status {
	e.t.Helper()
	if err := e.svc.Run(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	st, err := e.svc.Status(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) library() (id int64) {
	id = e.artist("Björk", mbid)
	e.album(id, "Björk/Debut/01.flac")
	return id
}

func TestSettingOffWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.looked(e.library())
	st := e.run()
	if e.entries("Björk") != "Debut" || e.img.calls != 0 || st.Write || st.Language != "" || !st.Writable ||
		st.Counts != (Counts{Folders: 1, Artists: 1}) || st.Processed != 1 || st.Total != 1 {
		t.Errorf("%q %+v", e.entries("Björk"), st)
	}
}

func TestWriteAndReadBack(t *testing.T) {
	e := newEnv(t)
	id := e.library()
	e.writeOn("de")

	// Nothing is written before the first lookup.
	if e.run(); e.entries("Björk") != "Debut" {
		t.Fatalf("written before the lookup: %s", e.entries("Björk"))
	}
	e.looked(id)
	st := e.run()
	if got := e.entries("Björk"); got != "Debut artist.nfo backdrop.png folder.png" {
		t.Fatalf("files: %s", got)
	}
	if st.Last != (Last{NFOWritten: 1, ImagesWritten: 2}) || st.Counts != (Counts{Folders: 1, Artists: 1, NFO: 1, Images: 1, Backdrops: 1}) {
		t.Errorf("status: %+v", st)
	}
	n := e.read("Björk/artist.nfo")
	for _, want := range []string{"<biography>Eine Sängerin.</biography>", "<genre>trip hop</genre>", mbid, "source=https://de.wikipedia.org/wiki/X"} {
		if !strings.Contains(n, want) {
			t.Errorf("no %q in %s", want, n)
		}
	}
	if fi, err := os.Stat(e.path("Björk/artist.nfo")); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("mode: %v %v", fi, err)
	}
	// Our own files don't come back as local ones, also when touched.
	own := func(when string) {
		t.Helper()
		if got := e.str(`SELECT image_source FROM artist_info WHERE artist_id = $1`, id); got != "wikipedia" {
			t.Errorf("%s: image source %s", when, got)
		}
		if got := e.str(`SELECT nfo_bio FROM artist_info WHERE artist_id = $1`, id); got != "<nil>" {
			t.Errorf("%s: nfo_bio %s", when, got)
		}
		if got := e.str(`SELECT count(*)::text FROM artist_genres WHERE source = 'nfo'`); got != "0" {
			t.Errorf("%s: %s genres from our own file", when, got)
		}
	}
	later := time.Now().Add(time.Hour)
	for _, f := range []string{"Björk/artist.nfo", "Björk/folder.png"} {
		if err := os.Chtimes(e.path(f), later, later); err != nil {
			t.Fatal(err)
		}
	}
	if st = e.run(); st.Last != (Last{NFORead: 1}) {
		t.Errorf("after touching: %+v", st.Last)
	}
	own("touched")

	// The online picture changes; the one we wrote stays ours.
	e.exec(`UPDATE artist_info SET image_path = 'other.png'`)
	later = later.Add(time.Hour)
	if err := os.Chtimes(e.path("Björk/folder.png"), later, later); err != nil {
		t.Fatal(err)
	}
	e.run()
	own("new online picture")

	// Jellyfin rewrites the file without our comment: still our biography.
	e.put("Björk/artist.nfo", []byte("<artist><biography>Eine  Sängerin.</biography><genre>Trip Hop</genre><title>Björk</title></artist>"))
	e.run()
	own("rewritten")

	// A deleted file is written again.
	if err := os.Remove(e.path("Björk/artist.nfo")); err != nil {
		t.Fatal(err)
	}
	if st = e.run(); st.Last.NFOWritten != 1 {
		t.Errorf("not written again: %+v", st.Last)
	}

	// The database is rebuilt: the biography comes back with its source.
	e.exec(`DELETE FROM artist_info`)
	e.exec(`DELETE FROM artist_files`)
	e.run()
	if got := e.str(`SELECT bio_de || ' ' || wikipedia_de_url FROM artist_info WHERE artist_id = $1`, id); got != "Eine Sängerin. https://de.wikipedia.org/wiki/X" {
		t.Errorf("restored: %s", got)
	}
	if got := e.str(`SELECT nfo_bio FROM artist_info WHERE artist_id = $1`, id); got != "<nil>" {
		t.Errorf("restored as nfo_bio: %s", got)
	}
}

func TestNeverOverwrites(t *testing.T) {
	e := newEnv(t)
	e.looked(e.library())
	files := map[string]string{"Björk/Artist.NFO": "not xml", "Björk/Poster.jpg": "text", "Björk/fanart.png": "mine"}
	for f, c := range files {
		e.put(f, []byte(c))
	}
	e.writeOn("en")
	st := e.run()
	for f, c := range files {
		if e.read(f) != c {
			t.Errorf("%s changed: %q", f, e.read(f))
		}
	}
	if got := e.entries("Björk"); got != "Artist.NFO Debut Poster.jpg fanart.png" {
		t.Errorf("files: %s", got)
	}
	if st.Counts.Broken != 1 || st.Counts.NFO != 1 || e.img.calls != 0 {
		t.Errorf("%+v", st)
	}
	if _, err := writeNew(mustRoot(t, e.root), "Björk", "fanart.png", []byte("new")); !errors.Is(err, os.ErrExist) {
		t.Errorf("writing over a file: %v", err)
	}
	if strings.Contains(e.entries("Björk"), ".fjolka-") {
		t.Errorf("temporary file left: %s", e.entries("Björk"))
	}
}

func mustRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestLocalFilesWinAndRemovalReverts(t *testing.T) {
	e := newEnv(t)
	id := e.artist("Björk", "")
	e.album(id, "Björk/Debut/01.flac")
	other := e.artist("Muse", "")
	e.album(other, "Muse/Drones/01.flac")
	e.put("Björk/artist.nfo", []byte(jellyfinNFO))
	e.put("Björk/folder.png", pngBytes(5))
	// Another name in the file: its ID is not for this artist.
	e.put("Muse/artist.nfo", []byte("<artist><title>Mew</title><musicbrainzartistid>"+mbid+"</musicbrainzartistid></artist>"))
	st := e.run()
	if st.Last != (Last{NFORead: 2, ImagesRead: 1}) {
		t.Errorf("last: %+v", st.Last)
	}
	q := `SELECT concat_ws('|', nfo_bio, image_source, image_path, image_rev::text, (checked_at = 'epoch')::text) FROM artist_info WHERE artist_id = $1`
	want := "Björk is a singer . Born in Reykjavík.|local|" + cacheName(pngBytes(5), ".png") + "|1|true"
	if got := e.str(q, id); got != want {
		t.Errorf("stored %q, want %q", got, want)
	}
	if got := e.str(`SELECT concat_ws('|', mbid::text, mb_source, mb_status) FROM artists WHERE id = $1`, id); got != mbid+"|nfo|matched" {
		t.Errorf("artist: %s", got)
	}
	if got := e.str(`SELECT mbid::text FROM artists WHERE id = $1`, other); got != "<nil>" {
		t.Errorf("ID of another artist taken: %s", got)
	}
	if got := e.str(`SELECT string_agg(name || ':' || weight, ',' ORDER BY name) FROM artist_genres WHERE artist_id = $1 AND source = 'nfo'`, id); got != "art pop:1,pop:1" {
		t.Errorf("genres: %s", got)
	}
	if _, err := os.Stat(filepath.Join(e.cache, cacheName(pngBytes(5), ".png"))); err != nil {
		t.Error(err)
	}
	if st = e.run(); st.Last != (Last{}) {
		t.Errorf("unchanged files read again: %+v", st.Last)
	}

	for _, f := range []string{"Björk/artist.nfo", "Björk/folder.png"} {
		if err := os.Remove(e.path(f)); err != nil {
			t.Fatal(err)
		}
	}
	st = e.run()
	if got := e.str(q, id); got != "1|true" {
		t.Errorf("after removal: %q", got)
	}
	if got := e.str(`SELECT count(*)::text FROM artist_genres WHERE artist_id = $1`, id); got != "0" || st.Counts.NFO != 1 || st.Counts.Images != 0 {
		t.Errorf("after removal: %s genres, %+v", got, st.Counts)
	}
}

func TestNoImagesNextToAudio(t *testing.T) {
	e := newEnv(t)
	id := e.artist("Björk", mbid)
	e.album(id, "Björk/01.flac")
	e.looked(id)
	e.put("Björk/folder.png", pngBytes(5))
	e.writeOn("")
	st := e.run()
	if got := e.entries("Björk"); got != "01.flac artist.nfo folder.png" || e.img.calls != 0 {
		t.Errorf("files: %s", got)
	}
	if e.str(`SELECT image_source FROM artist_info WHERE artist_id = $1`, id) != "wikipedia" || st.Counts.Images != 0 {
		t.Errorf("an album cover was taken as artist picture: %+v", st.Counts)
	}
	if !strings.Contains(e.read("Björk/artist.nfo"), "<biography>A singer.</biography>") {
		t.Error("English is the default")
	}
}

func TestLinksDoNotLeaveTheLibrary(t *testing.T) {
	e := newEnv(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "artist.nfo"), []byte(jellyfinNFO), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "pic.png"), pngBytes(5), 0o600); err != nil {
		t.Fatal(err)
	}
	// Linked files.
	id := e.library()
	e.looked(id)
	for link, to := range map[string]string{"Björk/artist.nfo": "artist.nfo", "Björk/folder.png": "pic.png"} {
		if err := os.Symlink(filepath.Join(outside, to), e.path(link)); err != nil {
			t.Fatal(err)
		}
	}
	// A linked artist folder.
	away := t.TempDir()
	if err := os.Symlink(away, e.path("Muse")); err != nil {
		t.Fatal(err)
	}
	muse := e.artist("Muse", mbid)
	e.album(muse, "Muse/Drones/01.flac")
	e.looked(muse)
	e.writeOn("")
	st := e.run()
	if st.Last.NFORead != 0 || st.Last.ImagesRead != 0 || e.str(`SELECT nfo_bio FROM artist_info WHERE artist_id = $1`, id) != "<nil>" {
		t.Errorf("read through a link: %+v", st.Last)
	}
	if list, _ := os.ReadDir(away); len(list) != 1 { // the album folder of the test
		t.Errorf("written outside the library: %v", list)
	}
}

func TestReadOnlyLibrary(t *testing.T) {
	e := newEnv(t)
	e.looked(e.library())
	e.writeOn("")
	e.ro = syscall.EROFS
	st := e.run()
	if st.Writable || st.Error != "" || e.entries("Björk") != "Debut" || e.img.calls != 0 {
		t.Errorf("%+v %s", st, e.entries("Björk"))
	}
}

func TestBackdropFailureIsRemembered(t *testing.T) {
	e := newEnv(t)
	e.looked(e.library())
	e.writeOn("")
	e.img.err = errors.New("gone")
	e.run()
	e.run()
	if e.img.calls != 1 {
		t.Errorf("%d downloads", e.img.calls)
	}
	e.exec(`UPDATE artist_files SET backdrop_failed_at = now() - interval '8 days'`)
	e.img.err = nil
	if e.run(); e.img.calls != 2 || e.read("Björk/backdrop.png") == "<missing>" {
		t.Errorf("not tried again: %d downloads", e.img.calls)
	}
}

func TestTriggerDuringARunMakesAnotherPass(t *testing.T) {
	s := &Service{}
	if !s.begin() || s.begin() || !s.pending {
		t.Errorf("pending: %v", s.pending)
	}
}

func TestWaitsWhileTheLibraryIsBusy(t *testing.T) {
	e := newEnv(t)
	e.looked(e.library())
	e.writeOn("")
	var busy atomic.Bool
	busy.Store(true)
	e.svc.o.Busy = busy.Load
	ctx := context.Background()

	cancelled, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := e.svc.Run(cancelled); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled while waiting: %v", err)
	}
	if err := e.svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	st, err := e.svc.Status(ctx)
	if err != nil || !st.Running || st.Total != 0 || e.entries("Björk") != "Debut" {
		t.Errorf("while busy: %+v %v %s", st, err, e.entries("Björk"))
	}
	busy.Store(false)
	for deadline := time.Now().Add(10 * time.Second); st.Running; time.Sleep(20 * time.Millisecond) {
		if st, err = e.svc.Status(ctx); err != nil || time.Now().After(deadline) {
			t.Fatal("the job did not finish", err)
		}
	}
	if st.Total != 1 || st.Last.NFOWritten != 1 {
		t.Errorf("after: %+v", st)
	}
}

func TestWriteFailuresAreCounted(t *testing.T) {
	e := newEnv(t)
	p := &pass{s: e.svc, root: mustRoot(t, e.root), write: true}
	// A folder that isn't there stands in for one without permission, which
	// can't be made for tests that run as root.
	if p.create("gone", nfoName, []byte("x")) != nil || p.create("gone", "folder.png", []byte("x")) != nil {
		t.Fatal("created")
	}
	st, err := e.svc.Status(context.Background())
	if err != nil || st.Last.WriteFailed != 2 || !st.Writable {
		t.Errorf("%+v %v", st, err)
	}
}

func TestSettings(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetSettings(ctx, nil, "fr"); !errors.Is(err, ErrBadLanguage) {
		t.Errorf("bad language: %v", err)
	}
	e.writeOn("de")
	off := false
	if err := e.svc.SetSettings(ctx, &off, ""); err != nil {
		t.Fatal(err)
	}
	if s, err := e.svc.Settings(ctx); err != nil || s != (Settings{Language: "de"}) {
		t.Errorf("%+v %v", s, err)
	}
}
