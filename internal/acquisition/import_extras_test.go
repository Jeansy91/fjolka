package acquisition

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/lyrics"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

// writeImage makes a test picture; the extension decides the format.
func writeImage(t *testing.T, path, size string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=size="+size, "-frames:v", "1", path).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg: %v %s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func imageSize(t *testing.T, b []byte) (int, string) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return max(cfg.Width, cfg.Height), format
}

// fakePicker is the artwork system: it picks the file it is given.
type fakePicker struct {
	path  string
	asked []int64
}

func (f *fakePicker) Pick(_ context.Context, album int64) (string, error) {
	f.asked = append(f.asked, album)
	return f.path, nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestImportCleansTags(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := filepath.Join(e.dl, "Radiohead - OK Computer [FLAC]")
	for file, title := range okcFiles {
		testaudio.Write(t, filepath.Join(dir, file), map[string]string{
			"title": title, "artist": "radiohead", "comment": "ripped by somebody", "encoded_by": "group", "WWW": "http://example.org",
			"description": "d", "organization": "group", "genre": "Alternative", "REPLAYGAIN_TRACK_GAIN": "-3.2 dB", "lyrics": "embedded words",
		})
	}
	id := e.completed(t, "torrent", dir)
	if _, err := e.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %s", st, code)
	}
	got := tags(t, filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "02 - Paranoid Android.flac"))
	for _, k := range []string{"COMMENT", "ENCODED_BY", "WWW", "DESCRIPTION", "ORGANIZATION"} {
		if v, ok := got[k]; ok {
			t.Errorf("%s = %v was kept", k, v)
		}
	}
	if got["GENRE"][0] != "Alternative" || got["REPLAYGAIN_TRACK_GAIN"][0] != "-3.2 dB" || got["LYRICS"][0] != "embedded words" {
		t.Errorf("wanted tags lost: %v", got)
	}
	// The download itself is untouched (copy mode).
	if old := tags(t, filepath.Join(dir, "02 paranoid android.flac")); len(old["ORGANIZATION"]) == 0 {
		t.Errorf("source changed: %v", old)
	}
	if d, _ := e.svc.Downloads(ctx, 0); len(d) != 1 || d[0].Summary == nil || d[0].Summary.TagsCleaned != 3 {
		t.Errorf("summary: %+v", d)
	}
}

func TestImportDuplicateTagContainers(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	dir := filepath.Join(e.dl, "Radiohead - OK Computer [MP3]")
	for file, title := range map[string]string{"01 airbag.mp3": "Airbag", "02 paranoid android.mp3": "Paranoid Android", "03 karma police.mp3": "Karma Police"} {
		p := filepath.Join(dir, file)
		testaudio.WriteWith(t, p, map[string]string{"title": title, "artist": "radiohead"}, "-id3v2_version", "3", "-write_id3v1", "1")
	}
	id := e.completed(t, "torrent", dir)
	if _, err := e.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %s", st, code)
	}
	rep, err := importer.InspectTags(filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "02 - Paranoid Android.mp3"))
	if err != nil || !rep.Clean() {
		t.Errorf("tags are stored twice: %v %v", rep, err)
	}
	src, _ := importer.InspectTags(filepath.Join(dir, "02 paranoid android.mp3"))
	if src.Clean() {
		t.Error("the test download wasn't a problem to begin with")
	}
}

func TestImportCoverSettingAndChoice(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name, mode  string
		pick        bool
		wantFolder  bool
		wantEmbed   bool
		wantSummary string
	}{
		{"folder with the pick", importer.CoverFolder, true, true, false, "folder"},
		{"embedded", importer.CoverEmbedded, true, false, true, "embedded"},
		{"both", importer.CoverBoth, true, true, true, "both"},
		{"the download's cover without a pick", importer.CoverBoth, false, true, true, "both"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newImportEnv(t)
			e.svc.images = imaging.New("ffmpeg", "", 1, quiet())
			picker := &fakePicker{}
			e.svc.coverPick = picker
			dir := e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles)
			writeImage(t, filepath.Join(dir, "folder.png"), "400x400") // the download's own, 400 px
			if tc.pick {
				picker.path = filepath.Join(t.TempDir(), "art.png")
				writeImage(t, picker.path, "1800x1800") // the artwork system's, much larger
			}
			if _, err := e.svc.SetImportSettings(ctx, ImportInput{Cover: ptr(tc.mode)}); err != nil {
				t.Fatal(err)
			}
			id := e.completed(t, "torrent", dir)
			if _, err := e.svc.importNext(ctx); err != nil {
				t.Fatal(err)
			}
			if st, code := e.status(t, id); st != "imported" {
				t.Fatalf("%s %s", st, code)
			}
			album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
			if len(picker.asked) == 0 {
				t.Error("the artwork system wasn't asked")
			}
			cover, err := os.ReadFile(filepath.Join(album, "cover.jpg"))
			if (err == nil) != tc.wantFolder {
				t.Fatalf("cover.jpg: %v, want %v", err, tc.wantFolder)
			}
			if err == nil {
				want := 400
				if tc.pick {
					want = 1800
				}
				if px, f := imageSize(t, cover); px != want || f != "jpeg" {
					t.Errorf("cover.jpg: %d px %s, want %d px jpeg", px, f, want)
				}
			}
			for _, name := range []string{"01 - Airbag.flac", "02 - Paranoid Android.flac", "03 - Karma Police.flac"} {
				img, _ := taglib.ReadImage(filepath.Join(album, name))
				if (len(img) > 0) != tc.wantEmbed {
					t.Errorf("%s: embedded picture %v, want %v", name, len(img) > 0, tc.wantEmbed)
				} else if len(img) > 0 {
					if px, f := imageSize(t, img); f != "jpeg" || px > 1000 {
						t.Errorf("%s: embedded %d px %s", name, px, f)
					}
				}
			}
			// Copy mode: the seeded download has no picture added.
			if img, _ := taglib.ReadImage(filepath.Join(dir, "01 airbag.flac")); len(img) != 0 {
				t.Error("the download was changed")
			}
			if d, _ := e.svc.Downloads(ctx, 0); len(d) != 1 || d[0].Summary == nil || d[0].Summary.Cover != tc.wantSummary {
				t.Errorf("summary: %+v", d)
			}
			// The scanner saw the finished files.
			var local *string
			if err := e.pool.QueryRow(ctx, `SELECT cover_path FROM albums WHERE release_group_mbid = $1`, okcMBID).Scan(&local); err != nil || local == nil {
				t.Errorf("album cover in the library: %v %v", local, err)
			}
		})
	}

	t.Run("a moved download's cover is used before the folder goes", func(t *testing.T) {
		e := newImportEnv(t)
		dir := e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles)
		writeImage(t, filepath.Join(dir, "cover.jpg"), "500x500")
		id := e.completed(t, "usenet", dir)
		if _, err := e.svc.importNext(ctx); err != nil {
			t.Fatal(err)
		}
		if st, code := e.status(t, id); st != "imported" {
			t.Fatalf("%s %s", st, code)
		}
		if px, f := imageSize(t, readFileT(t, filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "cover.jpg"))); px != 500 || f != "jpeg" {
			t.Errorf("cover.jpg: %d %s", px, f)
		}
		if exists(dir) {
			t.Error("the download folder was left behind")
		}
	})

	t.Run("no cover anywhere", func(t *testing.T) {
		e := newImportEnv(t)
		e.svc.coverPick = &fakePicker{}
		dir := e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles)
		e.completed(t, "torrent", dir)
		if _, err := e.svc.importNext(ctx); err != nil {
			t.Fatal(err)
		}
		if l := listing(filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")); slices.ContainsFunc(l, func(n string) bool { return strings.HasPrefix(n, "cover") }) {
			t.Errorf("a cover came from nowhere: %v", l)
		}
		if d, _ := e.svc.Downloads(ctx, 0); len(d) != 1 || d[0].Summary == nil || d[0].Summary.Cover != "" {
			t.Errorf("summary: %+v", d)
		}
	})

	t.Run("hard links aren't touched by embedding", func(t *testing.T) {
		e := newImportEnv(t)
		e.svc.images = imaging.New("ffmpeg", "", 1, quiet())
		dir := e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles)
		writeImage(t, filepath.Join(dir, "cover.jpg"), "300x300")
		if _, err := e.svc.SetImportSettings(ctx, ImportInput{ModeTorrent: ptr("hardlink"), Cover: ptr("embedded")}); err != nil {
			t.Fatal(err)
		}
		// Make the downloaded files already carry the release's tags, so they can be linked.
		e.completed(t, "torrent", dir)
		if _, err := e.svc.importNext(ctx); err != nil {
			t.Fatal(err)
		}
		if img, _ := taglib.ReadImage(filepath.Join(dir, "01 airbag.flac")); len(img) != 0 {
			t.Error("the seeded file got a picture")
		}
		if img, _ := taglib.ReadImage(filepath.Join(e.lib, "Radiohead", "OK Computer (1997)", "01 - Airbag.flac")); len(img) == 0 {
			t.Error("the library file got no picture")
		}
	})

	if got, err := newImportEnv(t).svc.SetImportSettings(ctx, ImportInput{Cover: ptr("sideways")}); err == nil {
		t.Errorf("bad cover mode accepted: %+v", got)
	}
}

func TestImportSavesLyrics(t *testing.T) {
	var asked atomic.Int32
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		switch r.URL.Query().Get("track_name") {
		case "Airbag":
			_, _ = w.Write([]byte(`{"instrumental":false,"plainLyrics":"in the next world war","syncedLyrics":"[00:01.00]in the next world war"}`))
		case "Karma Police":
			_, _ = w.Write([]byte(`{"instrumental":false,"plainLyrics":"arrest this man","syncedLyrics":null}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer lrclib.Close()

	e := newImportEnv(t)
	ctx := context.Background()
	e.svc.lyr = lyrics.New(e.pool, true, lrclib.URL)
	e.svc.lyrInterval = 40 * time.Millisecond
	dir := e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles)
	// A lyrics file that came with the download is kept and not asked for again.
	if err := os.WriteFile(filepath.Join(dir, "02 paranoid android.lrc"), []byte("[00:02.00]from the download\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := e.completed(t, "torrent", dir)
	start := time.Now()
	if _, err := e.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %s", st, code)
	}
	album := filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(album, name))
		return string(b)
	}
	if got := read("01 - Airbag.lrc"); got != "[00:01.00]in the next world war\n" {
		t.Errorf("synced lyrics: %q", got)
	}
	if got := read("02 - Paranoid Android.lrc"); got != "[00:02.00]from the download\n" {
		t.Errorf("the download's lyrics: %q", got)
	}
	if got := read("03 - Karma Police.lrc"); got != "arrest this man\n" {
		t.Errorf("plain lyrics: %q", got)
	}
	if asked.Load() != 2 {
		t.Errorf("LRCLIB was asked %d times, want 2 (the track with a file isn't asked)", asked.Load())
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Error("lookups were not paced")
	}
	d, _ := e.svc.Downloads(ctx, 0)
	if len(d) != 1 || d[0].Summary == nil || d[0].Summary.Lyrics == nil || *d[0].Summary.Lyrics != (LyricsSummary{Written: 2, Have: 1}) {
		t.Errorf("summary: %+v", d)
	}
	if r := d[0].Redact(); r.Summary != nil {
		t.Error("members see the summary")
	}
	// The library reads them like any other lyrics file.
	var trackID int64
	if err := e.pool.QueryRow(ctx, `SELECT id FROM tracks WHERE title = 'Airbag'`).Scan(&trackID); err != nil {
		t.Fatal(err)
	}
}

func TestImportLyricsAreOptional(t *testing.T) {
	ctx := context.Background()
	// LRCLIB is down: the import still succeeds, the summary counts them as missing.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "down", http.StatusBadGateway) }))
	defer down.Close()
	e := newImportEnv(t)
	e.svc.lyr = lyrics.New(e.pool, true, down.URL)
	e.svc.lyrInterval = 0
	id := e.completed(t, "torrent", e.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles))
	if _, err := e.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("%s %s", st, code)
	}
	if d, _ := e.svc.Downloads(ctx, 0); len(d) != 1 || d[0].Summary.Lyrics == nil || d[0].Summary.Lyrics.Missing != 3 {
		t.Errorf("summary: %+v", d)
	}

	// Lyrics switched off (FJOLKA_LYRICS_ONLINE=false): nothing is asked, files are not touched.
	off := newImportEnv(t)
	off.svc.lyr = lyrics.New(off.pool, false, down.URL)
	id = off.completed(t, "torrent", off.rip(t, "Radiohead - OK Computer [FLAC]", okcFiles))
	if _, err := off.svc.importNext(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := off.status(t, id); st != "imported" {
		t.Fatal(st)
	}
	if l := listing(filepath.Join(off.lib, "Radiohead", "OK Computer (1997)")); slices.ContainsFunc(l, func(n string) bool { return strings.HasSuffix(n, ".lrc") }) {
		t.Errorf("lyrics files while offline: %v", l)
	}
	if d, _ := off.svc.Downloads(ctx, 0); d[0].Summary.Lyrics == nil || d[0].Summary.Lyrics.Skipped != 3 {
		t.Errorf("summary: %+v", d[0].Summary)
	}
}

func readFileT(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
