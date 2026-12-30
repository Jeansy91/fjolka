package retouch

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/testdb"
)

type env struct {
	*fakeService
	pool  *pgxpool.Pool
	svc   *Service
	music string
	dir   string
	n     int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	f := newFake(t)
	e := &env{fakeService: f, pool: pool, music: t.TempDir(), dir: filepath.Join(t.TempDir(), "artwork")}
	ffmpeg := "ffmpeg"
	e.svc = New(Options{
		Pool: pool, Client: NewClient(f.srv.URL, nil), Dir: e.dir, MusicDir: e.music, FFmpeg: ffmpeg,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return e
}

// album inserts an album with a cover file (JPEG or PNG) in the music folder.
func (e *env) album(t *testing.T, title string, cover []byte, ext string) int64 {
	t.Helper()
	ctx := context.Background()
	e.n++
	path := ""
	if cover != nil {
		path = filepath.Join(e.music, title+ext)
		if err := os.WriteFile(path, cover, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var artist int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ('Artist '||$1::text, 'artist '||$1::text, $1::text, $1::text)
		RETURNING id`, title).Scan(&artist); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, cover_path)
		VALUES ($1, $2, $1, $1, $1, nullif($3, '')) RETURNING id`, title, artist, path).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// artState is every art_* column that restoring must bring back.
type artState struct {
	Source, Path, URL, Release *string
	Clean                      *bool
	Manual                     bool
	Checked                    *time.Time
	Rev                        int
}

func (e *env) art(t *testing.T, id int64) artState {
	t.Helper()
	var a artState
	err := e.pool.QueryRow(context.Background(), `
		SELECT art_source, art_path, art_url, art_release_mbid::text, art_clean, art_manual, art_checked_at, art_rev
		  FROM albums WHERE id = $1`, id).Scan(&a.Source, &a.Path, &a.URL, &a.Release, &a.Clean, &a.Manual, &a.Checked, &a.Rev)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func str(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func sameExceptRev(a, b artState) bool {
	a.Rev, b.Rev = 0, 0
	return str(a.Source) == str(b.Source) && str(a.Path) == str(b.Path) && str(a.URL) == str(b.URL) &&
		str(a.Release) == str(b.Release) && a.Manual == b.Manual &&
		(a.Clean == nil) == (b.Clean == nil) && (a.Clean == nil || *a.Clean == *b.Clean) &&
		(a.Checked == nil) == (b.Checked == nil) && (a.Checked == nil || a.Checked.Equal(*b.Checked))
}

func TestRoundTripLocalJPEG(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.album(t, "Dirty", testImage(t, false), ".jpg")
	before := e.art(t, id)

	// Unknown before anything happened.
	p, err := e.svc.Proposal(ctx, id)
	if err != nil || p.Status != StatusUnchecked || p.Retouched {
		t.Fatalf("initial: %+v %v", p, err)
	}

	p, err = e.svc.Detect(ctx, id)
	if err != nil || p.Status != StatusFound || p.Box == nil || *p.Box != (Box{X: 80, Y: 68, W: 18, H: 10, Score: float64(float32(0.9))}) {
		t.Fatalf("detect: %+v %v", p, err)
	}
	// An admin adjusts the box; the retouched image is stored but the cover is untouched.
	p, err = e.svc.Render(ctx, id, Box{X: 70, Y: 60, W: 28, H: 18})
	if err != nil || p.Status != StatusReady || p.Image == "" || filepath.Ext(p.Image) != ".jpg" {
		t.Fatalf("render: %+v %v", p, err)
	}
	if after := e.art(t, id); after.Rev != before.Rev || !sameExceptRev(before, after) {
		t.Errorf("render changed the cover: %+v -> %+v", before, after)
	}
	if e.lastBox.X != 70 || e.lastBox.W != 28 {
		t.Errorf("service got box %+v", e.lastBox)
	}
	b, err := os.ReadFile(e.svc.File(p.Image))
	if err != nil || http.DetectContentType(b) != "image/jpeg" {
		t.Fatalf("stored image: %v %q", err, http.DetectContentType(b))
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != 100 || img.Bounds().Dy() != 80 {
		t.Fatalf("decode stored image: %v", err)
	}
	if r, g, bl, _ := img.At(80, 70).RGBA(); r>>8 < 240 || g>>8 < 240 || bl>>8 < 240 {
		t.Errorf("box not painted: %d %d %d", r>>8, g>>8, bl>>8)
	}
	if probe, err := exec.LookPath("ffprobe"); err == nil {
		out, err := exec.Command(probe, "-v", "error", "-show_entries", "stream=pix_fmt", "-of", "csv=p=0", e.svc.File(p.Image)).Output()
		if err != nil || !bytes.Contains(out, []byte("yuvj444p")) {
			t.Errorf("JPEG is not 4:4:4: %q %v", out, err)
		}
	}

	// Accept.
	p, err = e.svc.Accept(ctx, id)
	if err != nil || p.Status != StatusAccepted || !p.Retouched {
		t.Fatalf("accept: %+v %v", p, err)
	}
	acc := e.art(t, id)
	if str(acc.Source) != "retouch" || str(acc.Path) != p.Image || !acc.Manual || acc.Clean == nil || !*acc.Clean || acc.Rev != before.Rev+1 {
		t.Errorf("after accept: %+v", acc)
	}
	// While retouched, new detection or rendering is refused and accepting again fails.
	if _, err := e.svc.Detect(ctx, id); !errors.Is(err, ErrRetouched) {
		t.Errorf("detect while retouched: %v", err)
	}
	if _, err := e.svc.Render(ctx, id, Box{X: 1, Y: 1, W: 5, H: 5}); !errors.Is(err, ErrRetouched) {
		t.Errorf("render while retouched: %v", err)
	}
	if _, err := e.svc.Accept(ctx, id); !errors.Is(err, ErrRetouched) {
		t.Errorf("accept twice: %v", err)
	}

	// Restore puts back every column; the revision still grows.
	p, err = e.svc.Restore(ctx, id)
	if err != nil || p.Status != StatusRejected || p.Retouched {
		t.Fatalf("restore: %+v %v", p, err)
	}
	rest := e.art(t, id)
	if !sameExceptRev(before, rest) || rest.Rev != before.Rev+2 {
		t.Errorf("restore not exact: before %+v after %+v", before, rest)
	}
	if _, err := e.svc.Restore(ctx, id); !errors.Is(err, ErrNotRetouched) {
		t.Errorf("restore twice: %v", err)
	}
	// The decision stays valid: the job doesn't propose it again.
	st, err := e.svc.Status(ctx)
	if err != nil || st.Counts.Rejected != 1 || st.Counts.Pending != 0 {
		t.Errorf("status after restore: %+v %v", st, err)
	}
}

func TestRoundTripOnlineCover(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.album(t, "Online", testImage(t, false), ".jpg")
	// The album uses a downloaded (explicit) cover picked by the artwork job.
	orig := testImage(t, true)
	if err := os.MkdirAll(e.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "abc.png"), orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `
		UPDATE albums SET art_source = 'caa', art_path = 'abc.png', art_url = 'http://x/abc.png', art_release_mbid = '22222222-aaaa-4aaa-8aaa-000000000001',
		       art_clean = false, art_manual = false, art_checked_at = '2026-01-02 03:04:05+00', art_rev = 3 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	before := e.art(t, id)
	if _, err := e.svc.Detect(ctx, id); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Render(ctx, id, Box{X: 80, Y: 68, W: 18, H: 10})
	if err != nil || filepath.Ext(p.Image) != ".png" {
		t.Fatalf("render of a PNG cover must stay PNG: %+v %v", p, err)
	}
	// The detector saw the downloaded cover, not the local one.
	if _, err := e.svc.Accept(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Restore(ctx, id); err != nil {
		t.Fatal(err)
	}
	rest := e.art(t, id)
	if !sameExceptRev(before, rest) || rest.Rev != 5 {
		t.Errorf("restore not exact: before %+v after %+v", before, rest)
	}
	// The original file is still there and unchanged.
	if b, err := os.ReadFile(filepath.Join(e.dir, "abc.png")); err != nil || !bytes.Equal(b, orig) {
		t.Errorf("original file changed: %v", err)
	}

	// If the original download vanished, restoring is refused instead of breaking the cover.
	if _, err := e.svc.Render(ctx, id, Box{X: 80, Y: 68, W: 18, H: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Accept(ctx, id); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(e.dir, "abc.png"))
	if _, err := e.svc.Restore(ctx, id); !errors.Is(err, ErrBaseMissing) {
		t.Errorf("restore without original: %v", err)
	}
	if got := e.art(t, id); str(got.Source) != "retouch" {
		t.Errorf("failed restore changed the cover: %+v", got)
	}
}

func TestStaleAfterCoverChange(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.album(t, "Stale", testImage(t, false), ".jpg")
	if _, err := e.svc.Detect(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Render(ctx, id, Box{X: 80, Y: 68, W: 18, H: 10}); err != nil {
		t.Fatal(err)
	}
	st, _ := e.svc.Status(ctx)
	if st.Counts.Ready != 1 || st.Counts.Pending != 0 {
		t.Fatalf("status: %+v", st.Counts)
	}
	// The admin picks another cover meanwhile: the artwork code bumps art_rev.
	if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_rev = art_rev + 1, art_source = 'local', art_manual = true WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	p, _ := e.svc.Proposal(ctx, id)
	if p.Status != StatusUnchecked || p.Image != "" {
		t.Errorf("stale proposal still current: %+v", p)
	}
	if _, err := e.svc.Accept(ctx, id); !errors.Is(err, ErrNoProposal) {
		t.Errorf("accept of a stale proposal: %v", err)
	}
	if got := e.art(t, id); str(got.Source) != "local" {
		t.Errorf("stale accept changed the cover: %+v", got)
	}
	items, total, err := e.svc.List(ctx, StatusReady, 10, 0)
	if err != nil || total != 0 || len(items) != 0 {
		t.Errorf("stale proposal listed: %+v %d %v", items, total, err)
	}
	st, _ = e.svc.Status(ctx)
	if st.Counts.Ready != 0 || st.Counts.Pending != 1 {
		t.Errorf("stale counts: %+v", st.Counts)
	}
	// A scan looks at it again.
	e.detects.Store(0)
	if err := e.svc.Run(ctx); err != nil || e.detects.Load() != 1 {
		t.Fatalf("run: %v, detects %d", err, e.detects.Load())
	}
	if p, _ := e.svc.Proposal(ctx, id); p.Status != StatusReady {
		t.Errorf("after rescan: %+v", p)
	}
}

func TestRenderRaceKeepsCoverRevision(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.album(t, "Race", testImage(t, false), ".jpg")
	a, _ := e.svc.state(ctx, id)
	img, _ := e.svc.loadCover(a)
	// The cover changes while the service paints.
	if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_rev = art_rev + 1 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.render(ctx, a, img, Box{X: 1, Y: 1, W: 5, H: 5}, 0); !errors.Is(err, ErrChanged) {
		t.Fatalf("render on an old revision: %v", err)
	}
	if es, _ := os.ReadDir(e.dir); len(es) != 0 {
		t.Errorf("file of the lost race left behind: %v", es)
	}
}

func TestScanOnlyProposes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dirty := e.album(t, "A dirty", testImage(t, false), ".jpg")
	dirtyPNG := e.album(t, "B dirty png", testImage(t, true), ".png")
	clean := e.album(t, "C clean", testImage(t, false), ".jpg")
	noCover := e.album(t, "D nothing", nil, "")
	broken := e.album(t, "E broken", []byte("not an image"), ".jpg")
	manual := e.album(t, "F decided", testImage(t, false), ".jpg")
	if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_clean = true WHERE id = $1`, clean); err != nil {
		t.Fatal(err)
	}
	// An earlier rejection of the current cover stays respected.
	if _, err := e.svc.Detect(ctx, manual); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Reject(ctx, manual); err != nil {
		t.Fatal(err)
	}
	e.detects.Store(0)

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	// Dirty ones got a proposal; nothing was applied anywhere.
	for _, id := range []int64{dirty, dirtyPNG} {
		if p, _ := e.svc.Proposal(ctx, id); p.Status != StatusReady || p.Image == "" || p.Retouched {
			t.Errorf("album %d: %+v", id, p)
		}
	}
	var applied int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM albums WHERE art_source = 'retouch' OR art_rev <> 0 AND id <> $1`, manual).Scan(&applied); err != nil || applied != 0 {
		t.Errorf("scan changed %d covers: %v", applied, err)
	}
	if p, _ := e.svc.Proposal(ctx, clean); p.Status != StatusUnchecked {
		t.Errorf("clean cover looked at: %+v", p)
	}
	if p, _ := e.svc.Proposal(ctx, noCover); p.Status != StatusUnchecked {
		t.Errorf("album without cover looked at: %+v", p)
	}
	if p, _ := e.svc.Proposal(ctx, manual); p.Status != StatusRejected {
		t.Errorf("rejected album proposed again: %+v", p)
	}
	if p, _ := e.svc.Proposal(ctx, broken); p.Status != StatusFailed || p.Error == "" {
		t.Errorf("broken image: %+v", p)
	}
	// The broken one is refused before it reaches the service.
	if got := e.detects.Load(); got != 2 {
		t.Errorf("detect calls %d, want 2 (two dirty)", got)
	}
	if got := e.inpaints.Load(); got != 2 {
		t.Errorf("inpaint calls %d, want 2", got)
	}
	st, err := e.svc.Status(ctx)
	if err != nil || st.Counts.Ready != 2 || st.Counts.Failed != 1 || st.Counts.Rejected != 1 || st.Counts.Pending != 0 || st.Running ||
		st.Progress.Processed != 3 || st.Progress.Proposed != 2 || st.Progress.Failed != 1 || st.Progress.FinishedAt == nil {
		t.Errorf("status: %+v %v", st, err)
	}
	items, total, err := e.svc.List(ctx, StatusReady, 1, 0)
	if err != nil || total != 2 || len(items) != 1 || items[0].AlbumID != dirty || items[0].Artist != "Artist A dirty" {
		t.Errorf("list page 1: %+v %d %v", items, total, err)
	}
	items, _, _ = e.svc.List(ctx, StatusReady, 1, 1)
	if len(items) != 1 || items[0].AlbumID != dirtyPNG {
		t.Errorf("list page 2: %+v", items)
	}

	// A second scan finds nothing to do (failures wait a day).
	e.detects.Store(0)
	if err := e.svc.Run(ctx); err != nil || e.detects.Load() != 0 {
		t.Errorf("second run: %v, detects %d", err, e.detects.Load())
	}

	// An album without a logo is remembered as such.
	e.setNoLogo(true)
	again := e.album(t, "G no logo", testImage(t, false), ".jpg")
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.svc.Proposal(ctx, again); p.Status != StatusNone || p.Box != nil {
		t.Errorf("no logo: %+v", p)
	}
}

func TestScanNeedsReadyService(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.album(t, "Dirty", testImage(t, false), ".jpg")
	e.setReady(false)
	if err := e.svc.Run(ctx); !errors.Is(err, ErrNotReady) {
		t.Fatalf("run with a service still loading: %v", err)
	}
	if e.svc.running.Load() {
		t.Error("failed start left the job marked as running")
	}
	st, _ := e.svc.Status(ctx)
	if !st.Enabled || st.Available {
		t.Errorf("status: %+v", st)
	}

	off := New(Options{Pool: e.pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if off.Enabled() || off.Available(ctx) {
		t.Error("service without URL is enabled")
	}
	if _, err := off.Detect(ctx, 1); !errors.Is(err, ErrDisabled) {
		t.Errorf("disabled detect: %v", err)
	}
	if err := off.Start(ctx); !errors.Is(err, ErrDisabled) {
		t.Errorf("disabled start: %v", err)
	}
	if st, err := off.Status(ctx); err != nil || st.Enabled {
		t.Errorf("disabled status: %+v %v", st, err)
	}
}

func TestScanAbortsWhenServiceDies(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		e.album(t, n, testImage(t, false), ".jpg")
	}
	e.svc.Available(context.Background()) // warm the health cache
	e.srv.Close()
	err := e.svc.Run(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("run: %v", err)
	}
	// Service outages aren't remembered as failures of the albums.
	var rows int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM cover_retouch`).Scan(&rows)
	if rows != 0 {
		t.Errorf("%d rows written during an outage", rows)
	}
}

func TestRejectKeepsCover(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.album(t, "Reject", testImage(t, false), ".jpg")
	before := e.art(t, id)
	if _, err := e.svc.Reject(ctx, id); !errors.Is(err, ErrNoProposal) {
		t.Errorf("reject without proposal: %v", err)
	}
	_, _ = e.svc.Detect(ctx, id)
	if _, err := e.svc.Render(ctx, id, Box{X: 80, Y: 68, W: 18, H: 10}); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Reject(ctx, id)
	if err != nil || p.Status != StatusRejected || p.Image != "" {
		t.Fatalf("reject: %+v %v", p, err)
	}
	if after := e.art(t, id); after.Rev != before.Rev || !sameExceptRev(before, after) {
		t.Errorf("reject changed the cover: %+v", after)
	}
	if _, err := e.svc.Accept(ctx, id); !errors.Is(err, ErrNoProposal) {
		t.Errorf("accept after reject: %v", err)
	}
	// Bad boxes are refused before the service is asked.
	if _, err := e.svc.Render(ctx, id, Box{X: 0, Y: 0, W: 0, H: 4}); !errors.Is(err, ErrBadBox) {
		t.Errorf("empty box: %v", err)
	}
	if _, err := e.svc.Render(ctx, id, Box{X: 95, Y: 0, W: 20, H: 4}); !errors.Is(err, ErrBadBox) {
		t.Errorf("box outside: %v", err)
	}
	if _, err := e.svc.Render(ctx, 99999, Box{X: 1, Y: 1, W: 4, H: 4}); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("unknown album: %v", err)
	}
}

func TestEncodeKeepsFormat(t *testing.T) {
	// Without ffmpeg a JPEG cover is stored as PNG instead of failing.
	s := New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), FFmpeg: "no-such-ffmpeg"})
	out := testImage(t, true)
	b, ext, err := s.encodeLike(context.Background(), testImage(t, false), out)
	if err != nil || ext != ".png" || !bytes.Equal(b, out) {
		t.Errorf("fallback: %q %v", ext, err)
	}
	if _, _, err := s.encodeLike(context.Background(), out, []byte("junk")); err == nil {
		t.Error("non-PNG result accepted")
	}
}

func TestRestoreWorksWhenRetouchIsSwitchedOff(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.album(t, "Off", testImage(t, false), ".jpg")
	before := e.art(t, id)
	if _, err := e.svc.Render(ctx, id, Box{X: 80, Y: 68, W: 18, H: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Accept(ctx, id); err != nil {
		t.Fatal(err)
	}
	// FJOLKA_RETOUCH_URL was removed: same database and cache, no client.
	off := New(Options{Pool: e.pool, Dir: e.dir, MusicDir: e.music, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if _, err := off.Accept(ctx, id); !errors.Is(err, ErrDisabled) {
		t.Errorf("accept while off: %v", err)
	}
	if _, err := off.Restore(ctx, id); err != nil {
		t.Fatalf("restore while off: %v", err)
	}
	if got := e.art(t, id); !sameExceptRev(before, got) {
		t.Errorf("restore not exact: %+v vs %+v", before, got)
	}
}

func TestLoadCoverRejectsNonImages(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(p, []byte("<html>not an image</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Service{covers: coverfile.Locator{MusicDir: dir}}
	if _, err := s.loadCover(albumState{local: p}); err == nil {
		t.Fatal("non-image cover accepted")
	}
}

func TestScanNewerDetector(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	missed := e.album(t, "Missed", testImage(t, false), ".jpg")
	rejected := e.album(t, "Rejected", testImage(t, false), ".jpg")
	if _, err := e.pool.Exec(ctx, `INSERT INTO cover_retouch (album_id, status, base_rev) VALUES ($1, 'rejected', 0)`, rejected); err != nil {
		t.Fatal(err)
	}
	// restart drops the cached health answer.
	restart := func() {
		e.svc = New(Options{Pool: e.pool, Client: NewClient(e.srv.URL, nil), Dir: e.dir, MusicDir: e.music, FFmpeg: "ffmpeg",
			Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	}
	// scan returns the number of detections of one run.
	scan := func() int32 {
		t.Helper()
		before := e.detects.Load()
		if err := e.svc.Run(ctx); err != nil {
			t.Fatal(err)
		}
		st, err := e.svc.Status(ctx)
		if err != nil || st.Counts.Pending != 0 {
			t.Fatalf("pending after the scan: %+v %v", st.Counts, err)
		}
		return e.detects.Load() - before
	}
	check := func(id int64, status string, detector int) {
		t.Helper()
		var s string
		var v int
		if err := e.pool.QueryRow(ctx, `SELECT status, detector FROM cover_retouch WHERE album_id = $1`, id).Scan(&s, &v); err != nil {
			t.Fatal(err)
		}
		if s != status || v != detector {
			t.Errorf("album %d: %s by %d, want %s by %d", id, s, v, status, detector)
		}
	}

	// A service that doesn't say its version is version 1.
	e.setNoLogo(true)
	if v := e.svc.DetectorVersion(ctx); v != 1 {
		t.Errorf("version: %d", v)
	}
	if n := scan(); n != 1 {
		t.Fatalf("first scan: %d", n)
	}
	check(missed, StatusNone, 1)
	e.setDetector(1)
	restart()
	if n := scan(); n != 0 {
		t.Errorf("same version: %d", n)
	}

	e.setDetector(2)
	e.setReady(false)
	restart()
	if st, err := e.svc.Status(ctx); err != nil || st.Counts.Pending != 0 || e.svc.DetectorVersion(ctx) != 0 {
		t.Errorf("not ready: %+v %v", st.Counts, err)
	}
	e.setReady(true)
	restart()
	if st, err := e.svc.Status(ctx); err != nil || st.Counts.Pending != 1 {
		t.Errorf("newer version: %+v %v", st.Counts, err)
	}
	// Still no logo: remembered for the new version.
	if n := scan(); n != 1 {
		t.Errorf("newer version: %d detections", n)
	}
	check(missed, StatusNone, 2)
	if n := scan(); n != 0 {
		t.Errorf("second scan: %d", n)
	}

	e.setDetector(3)
	e.setNoLogo(false)
	restart()
	if n := scan(); n != 1 {
		t.Errorf("version 3: %d detections", n)
	}
	if p, err := e.svc.Proposal(ctx, missed); err != nil || p.Status != StatusReady {
		t.Errorf("missed: %+v %v", p, err)
	}
	check(rejected, StatusRejected, 1)
}

func TestScanRechecksFindings(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	album := func(title string) int64 { return e.album(t, title, testImage(t, false), ".jpg") }
	auto, hand, accepted, rejected := album("Auto"), album("Hand"), album("Accepted"), album("Rejected")
	// restart sets the version and drops the cached health answer.
	restart := func(v int) {
		e.setDetector(v)
		e.svc = New(Options{Pool: e.pool, Client: NewClient(e.srv.URL, nil), Dir: e.dir, MusicDir: e.music, FFmpeg: "ffmpeg",
			Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	}
	// run scans and returns the number of detections and inpaintings.
	run := func() (int32, int32) {
		t.Helper()
		d, i := e.detects.Load(), e.inpaints.Load()
		if err := e.svc.Run(ctx); err != nil {
			t.Fatal(err)
		}
		return e.detects.Load() - d, e.inpaints.Load() - i
	}
	type row struct {
		status, image string
		x, detector   int
		updated       time.Time
	}
	get := func(id int64) (r row) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `SELECT status, coalesce(image_path, ''), coalesce(box_x, -1), detector, updated_at
			FROM cover_retouch WHERE album_id = $1`, id).Scan(&r.status, &r.image, &r.x, &r.detector, &r.updated); err != nil {
			t.Fatal(err)
		}
		return r
	}
	pending := func() int {
		t.Helper()
		st, err := e.svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st.Counts.Pending
	}

	restart(1)
	run()
	if _, err := e.svc.Render(ctx, hand, Box{X: 10, Y: 10, W: 20, H: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Accept(ctx, accepted); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Reject(ctx, rejected); err != nil {
		t.Fatal(err)
	}
	before := get(auto)
	if before.status != StatusReady || before.detector != 1 {
		t.Fatalf("scan stores the version: %+v", before)
	}
	decided := []row{get(hand), get(accepted), get(rejected)}
	untouched := func() {
		t.Helper()
		for i, id := range []int64{hand, accepted, rejected} {
			if got := get(id); got != decided[i] {
				t.Errorf("album %d changed: %+v, was %+v", id, got, decided[i])
			}
		}
	}

	// The same logo: the proposal stays, nothing is painted.
	restart(2)
	if d, i := run(); d != 1 || i != 0 {
		t.Errorf("same box: %d detections, %d inpaintings", d, i)
	}
	want := before
	want.detector = 2
	if got := get(auto); got != want {
		t.Errorf("same box: %+v, want %+v", got, want)
	}
	untouched()
	if d, _ := run(); d != 0 || pending() != 0 {
		t.Errorf("rechecked twice: %d detections", d)
	}

	// Another place: a new proposal.
	e.setShift(40)
	restart(3)
	if d, i := run(); d != 1 || i != 1 {
		t.Errorf("new box: %d detections, %d inpaintings", d, i)
	}
	moved := get(auto)
	if moved.status != StatusReady || moved.detector != 3 || moved.x != before.x-40 || moved.image == before.image {
		t.Errorf("new box: %+v", moved)
	}

	// A failed recheck keeps the finding, still outdated.
	e.setFail(true)
	restart(4)
	if d, i := run(); d != 1 || i != 0 {
		t.Errorf("failing: %d detections, %d inpaintings", d, i)
	}
	if got := get(auto); got != moved || pending() != 1 {
		t.Errorf("failing: %+v, want %+v", got, moved)
	}

	// The stricter detector finds nothing, neither for 'ready' nor for 'found'.
	e.setFail(false)
	found := album("Found")
	e.exec(t, `INSERT INTO cover_retouch (album_id, status, base_rev, score, box_x, box_y, box_w, box_h) VALUES ($1, 'found', 0, 0.9, 1, 2, 3, 4)`, found)
	e.setNoLogo(true)
	if d, i := run(); d != 2 || i != 0 {
		t.Errorf("no logo: %d detections, %d inpaintings", d, i)
	}
	for _, id := range []int64{auto, found} {
		if got := get(id); got.status != StatusNone || got.image != "" || got.detector != 4 {
			t.Errorf("no logo: %+v", got)
		}
	}
	untouched()
	if d, _ := run(); d != 0 || pending() != 0 {
		t.Errorf("after all: %d detections", d)
	}
}

func TestOverlap(t *testing.T) {
	a := Box{X: 10, Y: 10, W: 10, H: 10}
	for _, c := range []struct {
		b    Box
		want float64
	}{{a, 1}, {Box{X: 20, Y: 10, W: 10, H: 10}, 0}, {Box{X: 10, Y: 10, W: 10, H: 5}, 0.5}, {Box{X: 40, Y: 40, W: 5, H: 5}, 0}} {
		if got := overlap(a, c.b); got != c.want {
			t.Errorf("overlap with %+v: %v, want %v", c.b, got, c.want)
		}
	}
}
