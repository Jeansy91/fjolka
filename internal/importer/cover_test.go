package importer

import (
	"bytes"
	"context"
	"image"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/imaging"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

func testImage(t *testing.T, path, size string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=size="+size, "-frames:v", "1", path).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return readAll(t, path)
}

func encoder() Encoder {
	return imaging.New("ffmpeg", "", 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func dims(t *testing.T, b []byte) (int, int, string) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Width, cfg.Height, format
}

func TestPlanCover(t *testing.T) {
	dir := t.TempDir()
	audio := []string{filepath.Join(dir, "01.flac")}
	if p := PlanCover("", dir, audio, CoverBoth, false); !p.Empty() {
		t.Error("no source, but a plan")
	}
	if p := PlanCover("/x.jpg", dir, audio, CoverFolder, false); p.Folder != filepath.Join(dir, "cover.jpg") || p.Embed != nil {
		t.Errorf("folder: %+v", p)
	}
	if p := PlanCover("/x.jpg", dir, audio, CoverEmbedded, false); p.Folder != "" || len(p.Embed) != 1 {
		t.Errorf("embedded: %+v", p)
	}
	if p := PlanCover("/x.jpg", dir, audio, CoverBoth, false); p.Folder == "" || len(p.Embed) != 1 {
		t.Errorf("both: %+v", p)
	}
	if err := os.WriteFile(filepath.Join(dir, "Folder.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := PlanCover("/x.jpg", dir, audio, CoverFolder, false); !p.Empty() {
		t.Errorf("an existing cover is replaced: %+v", p)
	}
	if p := PlanCover("/x.jpg", dir, audio, CoverFolder, true); p.Folder == "" {
		t.Error("overwrite ignored")
	}
	if !ValidCoverMode("both") || ValidCoverMode("x") {
		t.Error("ValidCoverMode")
	}
}

func TestApplyCoverFolderAndEmbedded(t *testing.T) {
	for _, ext := range []string{"flac", "mp3", "m4a", "ogg"} {
		dir := t.TempDir()
		testImage(t, filepath.Join(dir, "src.png"), "1800x1800")
		track := filepath.Join(dir, "album", "01."+ext)
		testaudio.Write(t, track, map[string]string{"title": "T"})
		// An old, different picture and a second one that must both go.
		old := testImage(t, filepath.Join(dir, "old.png"), "64x64")
		if err := taglib.WriteImageOptions(track, old, 0, "Front Cover", "", ""); err != nil {
			t.Fatalf("%s: %v", ext, err)
		}
		if err := taglib.WriteImageOptions(track, old, 1, "Back Cover", "", ""); err != nil {
			t.Logf("%s: no second picture: %v", ext, err)
		}
		plan := PlanCover(filepath.Join(dir, "src.png"), filepath.Join(dir, "album"), []string{track}, CoverBoth, false)
		res, err := ApplyCover(context.Background(), plan, encoder(), 5)
		if err != nil || !res.Folder || res.Embedded != 1 {
			t.Fatalf("%s: %+v %v", ext, res, err)
		}
		folder := readAll(t, filepath.Join(dir, "album", "cover.jpg"))
		if w, h, f := dims(t, folder); f != "jpeg" || w != 1800 || h != 1800 {
			t.Errorf("%s: folder cover %dx%d %s", ext, w, h, f)
		}
		emb, err := taglib.ReadImage(track)
		if err != nil {
			t.Fatal(err)
		}
		if w, h, f := dims(t, emb); f != "jpeg" || w != 1000 || h != 1000 {
			t.Errorf("%s: embedded cover %dx%d %s", ext, w, h, f)
		}
		if more, _ := taglib.ReadImageOptions(track, 1); len(more) != 0 {
			t.Errorf("%s: a second picture is left", ext)
		}
		if tg := tagsOf(t, track); len(tg["TITLE"]) != 1 {
			t.Errorf("%s: tags lost: %v", ext, tg)
		}
		if matches, _ := filepath.Glob(filepath.Join(dir, "album", ".fjolka-*")); len(matches) != 0 {
			t.Errorf("%s: temp files left: %v", ext, matches)
		}
		// Running it again changes nothing: the folder has a cover, the file has this picture.
		plan = PlanCover(filepath.Join(dir, "src.png"), filepath.Join(dir, "album"), []string{track}, CoverBoth, false)
		if res, err := ApplyCover(context.Background(), plan, encoder(), 5); err != nil || res.Changed() {
			t.Errorf("%s: second run: %+v %v", ext, res, err)
		}
	}
}

func TestApplyCoverKeepsHardLinkedSource(t *testing.T) {
	dir := t.TempDir()
	cover := filepath.Join(dir, "c.png")
	testImage(t, cover, "300x300")
	seeded := filepath.Join(dir, "seed", "01.flac")
	testaudio.Write(t, seeded, map[string]string{"title": "T"})
	lib := filepath.Join(dir, "lib", "01.flac")
	if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(seeded, lib); err != nil {
		t.Skip("no hard links here")
	}
	res, err := ApplyCover(context.Background(), PlanCover(cover, filepath.Dir(lib), []string{lib}, CoverEmbedded, false), encoder(), 1)
	if err != nil || res.Embedded != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if img, _ := taglib.ReadImage(seeded); len(img) != 0 {
		t.Error("the seeded file was changed")
	}
	if img, _ := taglib.ReadImage(lib); len(img) == 0 {
		t.Error("the library file got no picture")
	}
}

func TestApplyCoverWithoutEncoder(t *testing.T) {
	dir := t.TempDir()
	small := testImage(t, filepath.Join(dir, "small.png"), "200x200")
	large := testImage(t, filepath.Join(dir, "large.png"), "2400x2400")
	_ = large
	track := filepath.Join(dir, "a", "01.flac")
	testaudio.Write(t, track, nil)
	// A small PNG goes into the folder as it is and into the file as it is.
	res, err := ApplyCover(context.Background(), PlanCover(filepath.Join(dir, "small.png"), filepath.Dir(track), []string{track}, CoverBoth, false), nil, 1)
	if err != nil || !res.Folder || res.Embedded != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if !bytes.Equal(readAll(t, filepath.Join(dir, "a", "cover.png")), small) {
		t.Error("cover.png differs")
	}
	if got, _ := taglib.ReadImage(track); !bytes.Equal(got, small) {
		t.Error("embedded picture differs")
	}
	// A huge one can't be embedded without a converter, and says so.
	track2 := filepath.Join(dir, "b", "01.flac")
	testaudio.Write(t, track2, nil)
	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, append(slicesClone(large), make([]byte, 3<<20)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyCover(context.Background(), PlanCover(big, filepath.Dir(track2), []string{track2}, CoverEmbedded, false), nil, 1); err == nil {
		t.Error("an oversized cover was embedded without a converter")
	}
	if got, _ := taglib.ReadImage(track2); len(got) != 0 {
		t.Error("a picture was written despite the error")
	}
	// Garbage is no cover.
	junk := filepath.Join(dir, "junk.jpg")
	if err := os.WriteFile(junk, []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyCover(context.Background(), PlanCover(junk, filepath.Dir(track2), []string{track2}, CoverBoth, false), nil, 1); err == nil {
		t.Error("junk accepted")
	}
}

func slicesClone(b []byte) []byte { return append([]byte(nil), b...) }

func TestCoverFromAudioFile(t *testing.T) {
	dir := t.TempDir()
	img := testImage(t, filepath.Join(dir, "c.png"), "300x300")
	a := filepath.Join(dir, "a.flac")
	testaudio.Write(t, a, nil)
	if _, err := LoadCover(a); err == nil {
		t.Error("an audio file without a picture gave a cover")
	}
	if err := taglib.WriteImage(a, img); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCover(a)
	if err != nil || !bytes.Equal(got, img) {
		t.Fatalf("%v", err)
	}
	// Use the embedded picture of one file for the folder of another album.
	out := filepath.Join(dir, "album")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := ApplyCover(context.Background(), PlanCover(a, out, nil, CoverFolder, false), encoder(), 1)
	if err != nil || !res.Folder {
		t.Fatalf("%+v %v", res, err)
	}
}
