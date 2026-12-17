package imaging

import (
	"bytes"
	"context"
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
