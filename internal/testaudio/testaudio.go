// Package testaudio generates small tagged audio files with ffmpeg for tests.
package testaudio

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Write creates a one-second tone at path with the given tags.
// The test is skipped if ffmpeg is not installed.
func Write(t *testing.T, path string, tags map[string]string) {
	t.Helper()
	WriteWith(t, path, tags)
}

// WriteWith is Write with more ffmpeg output options (for example
// "-id3v2_version", "3").
func WriteWith(t *testing.T, path string, tags map[string]string, opts ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1"}
	for k, v := range tags {
		args = append(args, "-metadata", k+"="+v)
	}
	args = append(args, opts...)
	args = append(args, path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
}
