package imaging

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestScaled(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "cover.png")
	// A 900×600 test image: not square, so it must be cropped.
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=900x600", "-frames:v", "1", src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	fi, _ := os.Stat(src)
	s := New("ffmpeg", filepath.Join(dir, "cache"), 2, slog.New(slog.NewTextHandler(io.Discard, nil)))
	source := Source{Path: src, ModTime: fi.ModTime(), Size: fi.Size()}

	// Parallel requests share one ffmpeg run and get the same file.
	var wg sync.WaitGroup
	paths := make([]string, 4)
	for i := range paths {
		wg.Go(func() {
			p, err := s.Scaled(context.Background(), source, 128)
			if err != nil {
				t.Error(err)
			}
			paths[i] = p
		})
	}
	wg.Wait()
	for _, p := range paths[1:] {
		if p != paths[0] {
			t.Fatal("different paths for the same image")
		}
	}
	b, err := os.ReadFile(paths[0])
	if err != nil || !bytes.HasPrefix(b, []byte("RIFF")) || !bytes.Contains(b[:16], []byte("WEBP")) {
		t.Fatalf("not a webp: %v", err)
	}
	probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=width,height", "-of", "csv=p=0", paths[0]).Output()
	if err == nil && string(bytes.TrimSpace(probe)) != "128,128" {
		t.Fatalf("size %q, want 128,128", probe)
	}

	// A changed source gets a new file.
	source.ModTime = source.ModTime.Add(time.Second)
	if p, _ := s.Scaled(context.Background(), source, 128); p == paths[0] {
		t.Fatal("changed source reused the old thumbnail")
	}
	if _, err := s.Scaled(context.Background(), source, 100); err == nil {
		t.Fatal("odd size should be refused")
	}
	if _, err := s.Scaled(context.Background(), Source{Path: filepath.Join(dir, "missing.jpg")}, 64); err == nil {
		t.Fatal("missing source should fail")
	}
}

func TestJPEG(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "big.png")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=2400x1800", "-frames:v", "1", src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	png, _ := os.ReadFile(src)
	s := New("ffmpeg", "", 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	out, err := s.JPEG(context.Background(), png, 1000)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "jpeg" || cfg.Width != 1000 || cfg.Height != 750 {
		t.Errorf("scaled: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}
	// 0 keeps the size; a small image isn't enlarged.
	full, err := s.JPEG(context.Background(), png, 0)
	if cfg, _, e := image.DecodeConfig(bytes.NewReader(full)); err != nil || e != nil || cfg.Width != 2400 {
		t.Errorf("full size: %v %v %d", err, e, cfg.Width)
	}
	if small, err := s.JPEG(context.Background(), out, 2000); err != nil {
		t.Error(err)
	} else if cfg, _, _ := image.DecodeConfig(bytes.NewReader(small)); cfg.Width != 1000 {
		t.Errorf("enlarged to %d", cfg.Width)
	}
	if _, err := s.JPEG(context.Background(), []byte("not an image"), 1000); err == nil {
		t.Error("garbage accepted")
	}
	if _, err := (*Service)(nil).JPEG(context.Background(), png, 0); !errors.Is(err, ErrUnavailable) {
		t.Errorf("nil service: %v", err)
	}
}

func TestSniffType(t *testing.T) {
	for b, want := range map[string]bool{"\xff\xd8\xff\xe0abc": true, "\x89PNG\r\n\x1a\n": true, "<svg/>": false, "GIF89a": false, "": false} {
		if _, ok := SniffType([]byte(b)); ok != want {
			t.Errorf("SniffType(%q) = %v", b, ok)
		}
	}
}

func TestScaledPercentInName(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "cover%d.png")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=300x300", "-frames:v", "1", "-update", "1", src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	fi, err := os.Stat(src)
	if err != nil {
		t.Skip("could not create a literal percent file")
	}
	s := New("ffmpeg", filepath.Join(dir, "cache"), 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := s.Scaled(context.Background(), Source{Path: src, ModTime: fi.ModTime(), Size: fi.Size()}, 64); err != nil {
		t.Fatal(err)
	}
}

func TestMakeWaitsForSlotWithContext(t *testing.T) {
	s := New("ffmpeg", t.TempDir(), 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.slots <- struct{}{} // the only worker is busy
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.make(ctx, "x.png", filepath.Join(t.TempDir(), "o.webp"), 64); err == nil {
		t.Fatal("expected context error")
	}
}
