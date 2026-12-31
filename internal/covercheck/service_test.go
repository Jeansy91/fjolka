package covercheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/retouch"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

type env struct {
	pool  *pgxpool.Pool
	svc   *Service
	music string
	dir   string
	n     int
}

func newEnv(t *testing.T, rs *retouch.Service) *env {
	t.Helper()
	pool := testdb.New(t)
	e := &env{pool: pool, music: t.TempDir(), dir: filepath.Join(t.TempDir(), "artwork")}
	if err := os.MkdirAll(e.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	e.svc = New(Options{Pool: pool, Retouch: rs, Dir: e.dir, MusicDir: e.music, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	return e
}

// album inserts an album with a cover file in the music folder (cover may be nil).
func (e *env) album(t *testing.T, title string, cover []byte, ext string) int64 {
	t.Helper()
	e.n++
	path := ""
	if cover != nil {
		path = filepath.Join(e.music, title+ext)
		if err := os.WriteFile(path, cover, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return e.insert(t, title, path)
}

func (e *env) insert(t *testing.T, title, coverPath string) int64 {
	t.Helper()
	ctx := context.Background()
	var artist int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ('Artist '||$1::text, 'artist '||$1::text, $1::text, $1::text)
		RETURNING id`, title).Scan(&artist); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, cover_path)
		VALUES ($1, $2, $1, $1, $1, nullif($3, '')) RETURNING id`, title, artist, coverPath).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (e *env) flag(t *testing.T, id int64) Flag {
	t.Helper()
	f, err := e.svc.Flag(context.Background(), id)
	if err != nil {
		t.Fatalf("flag of %d: %v", id, err)
	}
	return f
}

func hasIssue(f Flag, code string) bool {
	for _, i := range f.Issues {
		if i.Code == code {
			return true
		}
	}
	return false
}

func TestRunStoresResults(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	white := color.NRGBA{255, 255, 255, 255}
	clean := e.album(t, "Clean", encodeJPEG(t, artwork(700, 700, 1), 95), ".jpg")
	border := e.album(t, "Border", encodePNG(t, bordered(artwork(700, 700, 2), white, 40, 45, 30, 25)), ".png")
	small := e.album(t, "Small", encodePNG(t, artwork(300, 300, 3)), ".png")
	broken := e.album(t, "Broken", []byte("not an image"), ".jpg")
	missing := e.album(t, "Missing", []byte("x"), ".jpg")
	if err := os.Remove(filepath.Join(e.music, "Missing.jpg")); err != nil {
		t.Fatal(err)
	}
	none := e.album(t, "None", nil, "")
	explicit := e.album(t, "Explicit", encodeJPEG(t, artwork(700, 700, 4), 95), ".jpg")
	// An explicit edition says nothing about the picture: no issue.
	e.exec(t, `UPDATE albums SET art_clean = false, art_source = 'local' WHERE id = $1`, explicit)
	wide := e.album(t, "Wide", encodeJPEG(t, artwork(700, 600, 5), 95), ".jpg") // a hint

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := e.svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Running || st.Progress.Processed != 7 || st.Progress.Queued != 7 || st.Progress.Flagged != 3 || st.Progress.Failed != 2 ||
		st.Progress.StartedAt == nil || st.Progress.FinishedAt == nil || st.Progress.Error != "" {
		t.Errorf("progress: %+v", st.Progress)
	}
	if c := st.Counts; c.Flagged != 3 || c.Problems != 2 || c.Hints != 1 || c.OK != 2 || c.Failed != 2 || c.Ignored != 0 || c.Pending != 0 {
		t.Errorf("counts: %+v", c)
	}
	if st.Issues[CodeBorder] != 1 || st.Issues[CodeLowResolution] != 1 || st.Issues[CodeNotSquare] != 1 || st.Issues["explicit_edition"] != 0 || st.Settings.MinSize != 500 || st.PADetection {
		t.Errorf("status: %+v", st)
	}

	f := e.flag(t, clean)
	if f.Status != StatusOK || f.Severity != nil || len(f.Issues) != 0 || f.Width != 700 || f.Format != "jpeg" || f.Source != "local" || f.File != "Clean.jpg" || f.Title != "Clean" || f.Artist != "Artist Clean" {
		t.Errorf("clean: %+v", f)
	}
	if b, _ := json.Marshal(f); !bytes.Contains(b, []byte(`"severity":null`)) || !bytes.Contains(b, []byte(`"issues":[]`)) {
		t.Errorf("clean JSON: %s", b)
	}
	f = e.flag(t, border)
	if f.Status != StatusFlagged || f.Severity == nil || *f.Severity != SeverityProblem || !hasIssue(f, CodeBorder) || f.Format != "png" {
		t.Errorf("border: %+v", f)
	}
	f = e.flag(t, small)
	if !hasIssue(f, CodeLowResolution) || f.Issues[0].Value != 300 {
		t.Errorf("small: %+v", f)
	}
	f = e.flag(t, explicit)
	if f.Status != StatusOK || f.Severity != nil || len(f.Issues) != 0 {
		t.Errorf("explicit: %+v", f)
	}
	f = e.flag(t, wide)
	if f.Status != StatusFlagged || *f.Severity != SeverityHint || !hasIssue(f, CodeNotSquare) || len(f.Issues) != 1 {
		t.Errorf("wide: %+v", f)
	}
	if f = e.flag(t, broken); f.Status != StatusFailed || f.Error == "" || f.Severity != nil {
		t.Errorf("broken: %+v", f)
	}
	if f = e.flag(t, missing); f.Status != StatusFailed || f.Error != "the cover file is missing" {
		t.Errorf("missing: %+v", f)
	}
	if _, err := e.svc.Flag(ctx, none); !errors.Is(err, ErrNotChecked) {
		t.Errorf("no cover: %v", err)
	}

	// Problems first, then hints.
	items, total, err := e.svc.List(ctx, ListFilter{})
	if err != nil || total != 3 || len(items) != 3 || items[2].AlbumID != wide || items[0].Artist != "Artist Border" || items[1].Artist != "Artist Small" {
		t.Errorf("list: %v %d %+v", err, total, items)
	}
	if items, total, _ = e.svc.List(ctx, ListFilter{Severity: SeverityHint}); total != 1 || items[0].AlbumID != wide {
		t.Errorf("hints: %d %+v", total, items)
	}
	if items, total, _ = e.svc.List(ctx, ListFilter{Issue: CodeBorder}); total != 1 || items[0].AlbumID != border {
		t.Errorf("by issue: %d %+v", total, items)
	}
	if items, total, _ = e.svc.List(ctx, ListFilter{Status: StatusFailed, Limit: 1}); total != 2 || len(items) != 1 {
		t.Errorf("failed: %d %+v", total, items)
	}

	// Nothing changed: nothing to do, and nothing is touched.
	before := e.flag(t, border).CheckedAt
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Status(ctx); st.Progress.Queued != 0 || st.Progress.Processed != 0 {
		t.Errorf("second run: %+v", st.Progress)
	}
	if !e.flag(t, border).CheckedAt.Equal(before) {
		t.Error("an unchanged cover was checked again")
	}
}

func TestIgnoreAndChanges(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	id := e.album(t, "Small", encodePNG(t, artwork(300, 300, 3)), ".png")
	ok := e.album(t, "Fine", encodeJPEG(t, artwork(700, 700, 5), 95), ".jpg")
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Ignore(ctx, ok); !errors.Is(err, ErrNothingToIgnore) {
		t.Errorf("ignore an ok album: %v", err)
	}
	if f, err := e.svc.Ignore(ctx, id); err != nil || f.Status != StatusIgnored || *f.Severity != SeverityProblem {
		t.Fatalf("ignore: %+v %v", f, err)
	}
	if f, err := e.svc.Ignore(ctx, id); err != nil || f.Status != StatusIgnored {
		t.Errorf("ignore twice: %+v %v", f, err)
	}
	st, _ := e.svc.Status(ctx)
	if st.Counts.Ignored != 1 || st.Counts.Flagged != 0 || st.Issues[CodeLowResolution] != 0 {
		t.Errorf("counts: %+v %+v", st.Counts, st.Issues)
	}
	if items, total, _ := e.svc.List(ctx, ListFilter{}); total != 0 || len(items) != 0 {
		t.Errorf("flagged list: %+v", items)
	}
	if items, total, _ := e.svc.List(ctx, ListFilter{Status: StatusIgnored}); total != 1 || items[0].AlbumID != id {
		t.Errorf("ignored list: %+v", items)
	}

	// A new checker version re-checks everything; the album stays ignored.
	e.exec(t, `UPDATE cover_check SET version = 0`)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Status(ctx); st.Progress.Processed != 2 {
		t.Errorf("version bump: %+v", st.Progress)
	}
	if f := e.flag(t, id); f.Status != StatusIgnored || !hasIssue(f, CodeLowResolution) {
		t.Errorf("after version bump: %+v", f)
	}
	// So does a changed minimum size, which moves the album's issue.
	if err := e.svc.SetMinSize(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if f := e.flag(t, id); f.Status != StatusOK || len(f.Issues) != 0 {
		t.Errorf("min size 200: %+v", f)
	}
	if err := e.svc.SetMinSize(ctx, 199); !errors.Is(err, ErrBadMinSize) {
		t.Errorf("bad min size: %v", err)
	}
	if err := e.svc.SetMinSize(ctx, 500); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if f := e.flag(t, id); f.Status != StatusFlagged {
		t.Errorf("min size 500: %+v", f)
	}
	if f, err := e.svc.Ignore(ctx, id); err != nil || f.Status != StatusIgnored {
		t.Fatal(f, err)
	}

	// The file changes (new mtime and size): the cover is checked again and no
	// longer ignored, even though it has the same problem.
	path := filepath.Join(e.music, "Small.png")
	if err := os.WriteFile(path, encodePNG(t, artwork(320, 320, 6)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if f := e.flag(t, id); f.Status != StatusFlagged || f.Width != 320 {
		t.Errorf("after the file changed: %+v", f)
	}

	// Unignore gives the result back.
	if f, err := e.svc.Ignore(ctx, id); err != nil || f.Status != StatusIgnored {
		t.Fatal(f, err)
	}
	if f, err := e.svc.Unignore(ctx, id); err != nil || f.Status != StatusFlagged {
		t.Errorf("unignore: %+v %v", f, err)
	}
	if f, err := e.svc.Unignore(ctx, id); err != nil || f.Status != StatusFlagged {
		t.Errorf("unignore a flagged album: %+v %v", f, err)
	}

	// A new cover revision hides the old result at once; the next run replaces it.
	if _, err := e.svc.Ignore(ctx, id); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE albums SET art_rev = art_rev + 1 WHERE id = $1`, id)
	if _, err := e.svc.Flag(ctx, id); !errors.Is(err, ErrNotChecked) {
		t.Errorf("stale result: %v", err)
	}
	if _, err := e.svc.Unignore(ctx, id); !errors.Is(err, ErrNotChecked) {
		t.Errorf("unignore a stale result: %v", err)
	}
	if st, _ = e.svc.Status(ctx); st.Counts.Pending != 1 || st.Counts.Ignored != 0 {
		t.Errorf("counts with a stale result: %+v", st.Counts)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if f := e.flag(t, id); f.Status != StatusFlagged || f.Rev != 1 {
		t.Errorf("after the revision changed: %+v", f)
	}

	// Check works on demand, also for a cover that was checked before.
	if f, err := e.svc.Check(ctx, id); err != nil || f.Status != StatusFlagged {
		t.Errorf("check: %+v %v", f, err)
	}
	if _, err := e.svc.Check(ctx, 99999); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("unknown album: %v", err)
	}
	none := e.album(t, "None", nil, "")
	if _, err := e.svc.Check(ctx, none); !errors.Is(err, ErrNoCover) {
		t.Errorf("album without a cover: %v", err)
	}
}

// A cover that was ignored for a finding the checks no longer make leaves the
// list once it is checked again.
func TestRecheckClearsIgnored(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	id := e.album(t, "Fine", encodeJPEG(t, artwork(700, 700, 5), 95), ".jpg")
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE cover_check SET version = 1, status = 'ignored', severity = 'problem',
		       issues = '[{"code": "uneven_edges", "severity": "problem", "sides": ["top"]}]'`)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if f := e.flag(t, id); f.Status != StatusOK || f.Severity != nil || len(f.Issues) != 0 {
		t.Errorf("after the recheck: %+v", f)
	}
}

func TestSources(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	img := encodeJPEG(t, artwork(640, 640, 7), 95)

	// Embedded art: the cover path is the audio file.
	audio := filepath.Join(e.music, "Embedded", "01.mp3")
	testaudio.Write(t, audio, map[string]string{"title": "t", "artist": "a", "album": "Embedded"})
	if err := taglib.WriteImage(audio, img); err != nil {
		t.Fatal(err)
	}
	embedded := e.insert(t, "Embedded", audio)

	// Stored covers live in the artwork cache dir; the album's art_source says what they are.
	if err := os.WriteFile(filepath.Join(e.dir, "online.jpg"), img, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "retouch-1.jpg"), img, 0o600); err != nil {
		t.Fatal(err)
	}
	online := e.album(t, "Online", img, ".jpg")
	e.exec(t, `UPDATE albums SET art_source = 'caa', art_path = 'online.jpg', art_clean = true, release_group_mbid = gen_random_uuid() WHERE id = $1`, online)
	retouched := e.album(t, "Retouched", img, ".jpg")
	e.exec(t, `UPDATE albums SET art_source = 'retouch', art_path = 'retouch-1.jpg' WHERE id = $1`, retouched)
	// A stored cover whose file is gone falls back to the folder image.
	fallback := e.album(t, "Fallback", img, ".jpg")
	e.exec(t, `UPDATE albums SET art_source = 'caa', art_path = 'gone.jpg' WHERE id = $1`, fallback)

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{embedded: "embedded", online: "online", retouched: "retouch", fallback: "local"} {
		if f := e.flag(t, id); f.Source != want || f.Status != StatusOK || f.Width != 640 {
			t.Errorf("album %d: want source %s, got %+v", id, want, f)
		}
	}
	if f := e.flag(t, online); !f.HasRelease || f.Retouched {
		t.Errorf("online: %+v", f)
	}
	if f := e.flag(t, retouched); f.HasRelease || !f.Retouched {
		t.Errorf("retouched: %+v", f)
	}
}

// fakeRetouch finds a logo in every image it is asked about.
type fakeRetouch struct {
	srv     *httptest.Server
	detects atomic.Int32
	down    atomic.Bool
	// detector is the version in /health; 0 leaves it out, like older services.
	detector atomic.Int32
	noLogo   atomic.Bool
	fail     atomic.Bool // detection refuses the image
}

func newFakeRetouch(t *testing.T) *fakeRetouch {
	t.Helper()
	f := &fakeRetouch{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if f.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		version := ""
		if v := f.detector.Load(); v != 0 {
			version = fmt.Sprintf(`,"detector":%d`, v)
		}
		_, _ = w.Write([]byte(`{"ok":true,"ready":true,"model":"fake"` + version + `}`))
	})
	mux.HandleFunc("POST /detect", func(w http.ResponseWriter, _ *http.Request) {
		f.detects.Add(1)
		if f.fail.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"not an image"}`))
			return
		}
		if f.noLogo.Load() {
			_, _ = w.Write([]byte(`{"width":700,"height":700,"boxes":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"width":700,"height":700,"boxes":[{"x":600,"y":640,"w":80,"h":40,"score":0.8125}]}`))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func TestParentalAdvisory(t *testing.T) {
	fake := newFakeRetouch(t)
	pool := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	music := t.TempDir()
	rs := retouch.New(retouch.Options{Pool: pool, Client: retouch.NewClient(fake.srv.URL, nil), Dir: t.TempDir(), MusicDir: music, Log: log})
	e := &env{pool: pool, music: music, dir: t.TempDir()}
	e.svc = New(Options{Pool: pool, Retouch: rs, Dir: e.dir, MusicDir: music, Log: log})
	ctx := context.Background()
	img := encodeJPEG(t, artwork(700, 700, 8), 95)

	unknown := e.album(t, "Unknown", img, ".jpg") // detection runs
	clean := e.album(t, "Clean", img, ".jpg")     // marked clean: no detection
	e.exec(t, `UPDATE albums SET art_clean = true WHERE id = $1`, clean)
	known := e.album(t, "Known", img, ".jpg") // the retouch job found a logo before
	e.exec(t, `INSERT INTO cover_retouch (album_id, status, base_rev, score, box_x, box_y, box_w, box_h) VALUES ($1, 'found', 0, 0.9, 1, 2, 3, 4)`, known)
	none := e.album(t, "NoLogo", img, ".jpg") // the retouch job found nothing: not asked again
	e.exec(t, `INSERT INTO cover_retouch (album_id, status, base_rev) VALUES ($1, 'none', 0)`, none)

	st, err := e.svc.Status(ctx)
	if err != nil || !st.PADetection {
		t.Fatalf("status: %+v %v", st, err)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if fake.detects.Load() != 1 {
		t.Errorf("detect calls: %d", fake.detects.Load())
	}
	f := e.flag(t, unknown)
	if f.Status != StatusFlagged || len(f.Issues) != 1 || f.Issues[0].Code != CodeParentalAdvisory || f.Issues[0].Severity != SeverityProblem || f.Issues[0].Value != 0.81 {
		t.Errorf("unknown: %+v", f)
	}
	if f = e.flag(t, known); !hasIssue(f, CodeParentalAdvisory) || f.Issues[0].Value != 0.9 {
		t.Errorf("known: %+v", f)
	}
	for _, id := range []int64{clean, none} {
		if f = e.flag(t, id); f.Status != StatusOK {
			t.Errorf("album %d: %+v", id, f)
		}
	}

	// A logo that the retouch job finds later shows up in the next run.
	e.exec(t, `UPDATE cover_retouch SET status = 'found', score = 0.7 WHERE album_id = $1`, none)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Status(ctx); st.Progress.Processed != 1 || !hasIssue(e.flag(t, none), CodeParentalAdvisory) {
		t.Errorf("late finding: %+v %+v", st.Progress, e.flag(t, none))
	}
	if st.Issues[CodeParentalAdvisory] != 3 {
		t.Errorf("issues: %+v", st.Issues)
	}

	// An unreachable service doesn't fail the check; the cover is just not
	// looked at for logos.
	fake.down.Store(true)
	rs2 := retouch.New(retouch.Options{Pool: pool, Client: retouch.NewClient(fake.srv.URL, nil), Dir: t.TempDir(), MusicDir: music, Log: log})
	e.svc = New(Options{Pool: pool, Retouch: rs2, Dir: e.dir, MusicDir: music, Log: log})
	fresh := e.album(t, "Fresh", img, ".jpg")
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if f = e.flag(t, fresh); f.Status != StatusOK {
		t.Errorf("service down: %+v", f)
	}
	if st, _ = e.svc.Status(ctx); st.PADetection {
		t.Error("detection reported while the service is down")
	}
	// No retouch service at all.
	e.svc = New(Options{Pool: pool, Dir: e.dir, MusicDir: music, Log: log})
	if _, err := e.svc.Check(ctx, fresh); err != nil {
		t.Fatal(err)
	}
}

func TestNewerDetector(t *testing.T) {
	fake := newFakeRetouch(t)
	fake.noLogo.Store(true)
	pool := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	music := t.TempDir()
	e := &env{pool: pool, music: music, dir: t.TempDir()}
	// A new service each time, so no health answer is reused.
	restart := func() {
		rs := retouch.New(retouch.Options{Pool: pool, Client: retouch.NewClient(fake.srv.URL, nil), Dir: t.TempDir(), MusicDir: music, Log: log})
		e.svc = New(Options{Pool: pool, Retouch: rs, Dir: e.dir, MusicDir: music, Log: log})
	}
	restart()
	ctx := context.Background()
	img := encodeJPEG(t, artwork(700, 700, 8), 95)
	missed := e.album(t, "Missed", img, ".jpg")
	ignored := e.album(t, "Ignored", encodeJPEG(t, artwork(300, 300, 8), 95), ".jpg")
	clean := e.album(t, "Clean", img, ".jpg")
	rejected := e.album(t, "Rejected", img, ".jpg")
	broken := e.album(t, "Broken", []byte("junk"), ".jpg") // never gets to detection
	e.exec(t, `UPDATE albums SET art_clean = true WHERE id = $1`, clean)
	e.exec(t, `INSERT INTO cover_retouch (album_id, status, base_rev) VALUES ($1, 'none', 0), ($2, 'rejected', 0), ($3, 'none', 0)`,
		clean, rejected, broken)

	// run checks and returns the number of albums processed and of detections.
	run := func() (int64, int32) {
		t.Helper()
		before := fake.detects.Load()
		if err := e.svc.Run(ctx); err != nil {
			t.Fatal(err)
		}
		st, err := e.svc.Status(ctx)
		if err != nil || st.Counts.Pending != 0 {
			t.Fatalf("pending after the run: %+v %v", st.Counts, err)
		}
		return st.Progress.Processed, fake.detects.Load() - before
	}
	pending := func() int {
		t.Helper()
		st, err := e.svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st.Counts.Pending
	}

	if n, d := run(); n != 5 || d != 2 {
		t.Fatalf("first run: %d processed, %d detections", n, d)
	}
	if _, err := e.svc.Ignore(ctx, ignored); err != nil {
		t.Fatal(err)
	}
	// Version 1, said or not, is what gave the results.
	for _, v := range []int32{0, 1} {
		fake.detector.Store(v)
		restart()
		if n, d := run(); n != 0 || d != 0 {
			t.Errorf("version %d: %d processed, %d detections", v, n, d)
		}
	}

	fake.detector.Store(2)
	fake.noLogo.Store(false)
	// An unreachable service makes nothing due.
	fake.down.Store(true)
	restart()
	if n, d := run(); n != 0 || d != 0 {
		t.Errorf("service down: %d processed, %d detections", n, d)
	}
	fake.down.Store(false)
	restart()
	if p := pending(); p != 2 {
		t.Errorf("pending: %d", p)
	}
	if n, d := run(); n != 2 || d != 2 {
		t.Errorf("newer detector: %d processed, %d detections", n, d)
	}
	if f := e.flag(t, missed); f.Status != StatusFlagged || !hasIssue(f, CodeParentalAdvisory) {
		t.Errorf("missed: %+v", f)
	}
	if f := e.flag(t, ignored); f.Status != StatusIgnored || !hasIssue(f, CodeParentalAdvisory) {
		t.Errorf("ignored: %+v", f)
	}
	if n, d := run(); n != 0 || d != 0 {
		t.Errorf("second run: %d processed, %d detections", n, d)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM cover_retouch WHERE album_id = $1`, rejected).Scan(&status); err != nil || status != retouch.StatusRejected {
		t.Errorf("rejected: %q %v", status, err)
	}
}

func TestOutdatedFindings(t *testing.T) {
	fake := newFakeRetouch(t)
	fake.detector.Store(1)
	pool := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	music, cache := t.TempDir(), t.TempDir()
	e := &env{pool: pool, music: music, dir: t.TempDir()}
	// A new service each time, so no health answer is reused.
	restart := func() {
		rs := retouch.New(retouch.Options{Pool: pool, Client: retouch.NewClient(fake.srv.URL, nil), Dir: cache, MusicDir: music, Log: log})
		e.svc = New(Options{Pool: pool, Retouch: rs, Dir: e.dir, MusicDir: music, Log: log})
	}
	restart()
	ctx := context.Background()
	img := encodeJPEG(t, artwork(700, 700, 8), 95)
	if err := os.WriteFile(filepath.Join(cache, "proposal.jpg"), img, 0o600); err != nil {
		t.Fatal(err)
	}
	add := func(title, status string, score float64) int64 {
		id := e.album(t, title, img, ".jpg")
		e.exec(t, `INSERT INTO cover_retouch (album_id, status, base_rev, score, box_x, box_y, box_w, box_h, image_path)
			VALUES ($1, $2::text, 0, $3, 600, 640, 80, 40, CASE WHEN $2::text = 'ready' THEN 'proposal.jpg' END)`, id, status, score)
		return id
	}
	found := add("Found", "found", 0.9)
	ready := add("Ready", "ready", 0.9)
	hand := add("Hand", "ready", 0)
	rejected := add("Rejected", "rejected", 0.9)
	accepted := add("Accepted", "accepted", 0.9)

	// run checks and returns the number of albums processed and of detections.
	run := func() (int64, int32) {
		t.Helper()
		before := fake.detects.Load()
		if err := e.svc.Run(ctx); err != nil {
			t.Fatal(err)
		}
		st, err := e.svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st.Progress.Processed, fake.detects.Load() - before
	}
	check := func(id int64, status string, detector int, flagged bool) {
		t.Helper()
		var s string
		var v int
		if err := pool.QueryRow(ctx, `SELECT status, detector FROM cover_retouch WHERE album_id = $1`, id).Scan(&s, &v); err != nil {
			t.Fatal(err)
		}
		f := e.flag(t, id)
		if s != status || v != detector || hasIssue(f, CodeParentalAdvisory) != flagged || (f.Status == StatusFlagged) != flagged {
			t.Errorf("album %d: %s by %d, %+v; want %s by %d, flagged %v", id, s, v, f, status, detector, flagged)
		}
	}
	untouched := func() {
		t.Helper()
		check(hand, retouch.StatusReady, 1, true)
		check(rejected, retouch.StatusRejected, 1, false)
		check(accepted, retouch.StatusAccepted, 1, false)
	}

	if n, d := run(); n != 5 || d != 0 {
		t.Fatalf("first run: %d processed, %d detections", n, d)
	}

	fake.detector.Store(2)
	fake.down.Store(true)
	restart()
	if n, d := run(); n != 0 || d != 0 {
		t.Errorf("service down: %d processed, %d detections", n, d)
	}
	// A check for another reason keeps the findings.
	e.exec(t, `UPDATE cover_check SET version = 0`)
	run()
	check(found, retouch.StatusFound, 1, true)
	check(ready, retouch.StatusReady, 1, true)

	// So does a failing detection, and the albums stay due.
	fake.down.Store(false)
	fake.fail.Store(true)
	restart()
	if n, d := run(); n != 2 || d != 2 {
		t.Errorf("failing: %d processed, %d detections", n, d)
	}
	check(found, retouch.StatusFound, 1, true)
	check(ready, retouch.StatusReady, 1, true)
	if st, _ := e.svc.Status(ctx); st.Counts.Pending != 2 {
		t.Errorf("failing: %+v", st.Counts)
	}

	// The same logo: the proposal stays.
	fake.fail.Store(false)
	restart()
	if n, d := run(); n != 2 || d != 2 {
		t.Errorf("newer detector: %d processed, %d detections", n, d)
	}
	check(found, retouch.StatusFound, 2, true)
	check(ready, retouch.StatusReady, 2, true)
	untouched()
	if n, d := run(); n != 0 || d != 0 {
		t.Errorf("second run: %d processed, %d detections", n, d)
	}

	// The stricter detector finds nothing: the albums leave the queue.
	fake.detector.Store(3)
	fake.noLogo.Store(true)
	restart()
	if n, d := run(); n != 2 || d != 2 {
		t.Errorf("no logo: %d processed, %d detections", n, d)
	}
	check(found, retouch.StatusNone, 3, false)
	check(ready, retouch.StatusNone, 3, false)
	untouched()
	if n, d := run(); n != 0 || d != 0 {
		t.Errorf("after all: %d processed, %d detections", n, d)
	}
}

func TestStartAndRunning(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	e.album(t, "A", encodePNG(t, artwork(300, 300, 1)), ".png")
	if err := e.svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Start(ctx); !errors.Is(err, ErrRunning) && e.svc.runner.Running() {
		t.Errorf("second start: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for e.svc.runner.Running() {
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st, _ := e.svc.Status(ctx); st.Counts.Flagged != 1 || st.Progress.FinishedAt == nil {
		t.Errorf("status: %+v", st)
	}
	e.svc.runner.TryAcquire()
	if err := e.svc.Run(ctx); !errors.Is(err, ErrRunning) {
		t.Errorf("run while running: %v", err)
	}
}

func TestCoverIsNeverChanged(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	path := filepath.Join(e.music, "A.png")
	data := encodePNG(t, artwork(300, 300, 1))
	id := e.album(t, "A", data, ".png")
	var before string
	e.exec(t, `UPDATE albums SET art_rev = 3 WHERE id = $1`, id)
	_ = e.pool.QueryRow(ctx, `SELECT row(al.*)::text FROM albums al WHERE id = $1`, id).Scan(&before)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var after string
	_ = e.pool.QueryRow(ctx, `SELECT row(al.*)::text FROM albums al WHERE id = $1`, id).Scan(&after)
	if after != before {
		t.Errorf("album row changed:\n%s\n%s", before, after)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, data) {
		t.Error("cover file changed")
	}
}

func TestFlagFile(t *testing.T) {
	for _, c := range []struct{ source, path, want string }{
		{"local", "/music/A/B/Folder.jpg", "Folder.jpg"},
		{"embedded", "/music/A/B/01 Song.mp3", "01 Song.mp3"},
		{"online", "/music/A/B/Folder.jpg", ""},
		{"retouch", "/music/A/B/Folder.jpg", ""},
		{"local", "/music/A/B/01 Song.mp3", ""},
		{"embedded", "/music/A/B/Folder.jpg", ""},
		{"local", "", ""},
	} {
		if got := fileName(c.source, c.path); got != c.want {
			t.Errorf("fileName(%q, %q) = %q, want %q", c.source, c.path, got, c.want)
		}
	}
}
