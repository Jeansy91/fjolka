package acquisition

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWithin(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "downloads")
	other := filepath.Join(base, "usenet")
	outside := filepath.Join(base, "secret")
	for _, d := range []string{root, other, outside, root + "2"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "inner"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	roots := []string{root, other}
	ok := map[string]string{
		root:                                root,
		root + "/":                          root,
		filepath.Join(root, "a", "b"):       filepath.Join(root, "a", "b"), // not there yet
		filepath.Join(root, "x", "..", "y"): filepath.Join(root, "y"),
		filepath.Join(root, "alias"):        filepath.Join(root, "inner"),
		filepath.Join(other, "album"):       filepath.Join(other, "album"),
	}
	for in, want := range ok {
		if got, err := within(roots, in); err != nil || got != want {
			t.Errorf("within(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		base,
		outside,
		root + "/../secret",
		root + "2",
		root + "2/x",
		filepath.Join(root, "escape"),
		filepath.Join(root, "escape", "file"),
		"/etc/passwd",
	} {
		_, err := within(roots, in)
		var od ErrOutsideDownloads
		if !errors.As(err, &od) {
			t.Errorf("within(%q) accepted: %v", in, err)
		}
	}
	if _, err := within(nil, root); !errors.Is(err, ErrNoDownloadsDir) {
		t.Errorf("no roots: %v", err)
	}
	if got := SplitDirs("/a/b: /c::"); len(got) != 2 || got[0] != "/a/b" || got[1] != "/c" {
		t.Errorf("SplitDirs: %v", got)
	}
}
