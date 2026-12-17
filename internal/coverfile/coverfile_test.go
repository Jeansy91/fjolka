package coverfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFind(t *testing.T) {
	cache, music := t.TempDir(), t.TempDir()
	l := Locator{CacheDir: cache, MusicDir: music}
	write(t, filepath.Join(cache, "art.jpg"), []byte("stored"))
	write(t, filepath.Join(music, "A", "folder.png"), []byte("folder"))
	write(t, filepath.Join(music, "A", "01.mp3"), []byte("not audio"))

	f, err := l.Find("art.jpg", filepath.Join(music, "A", "folder.png"))
	if err != nil || f.Kind != KindStored || f.Path != filepath.Join(cache, "art.jpg") || f.Size != 6 || f.ModTime.IsZero() {
		t.Errorf("stored: %+v %v", f, err)
	}
	// A name can't leave the cache dir.
	if f, err = l.Find("../A/folder.png", ""); !errors.Is(err, ErrNoCover) {
		t.Errorf("traversal: %+v %v", f, err)
	}
	// A stored cover that is gone falls back to the folder image.
	f, err = l.Find("gone.jpg", filepath.Join(music, "A", "folder.png"))
	if err != nil || f.Kind != KindLocal {
		t.Errorf("fallback: %+v %v", f, err)
	}
	if b, err := l.Read(f); err != nil || string(b) != "folder" {
		t.Errorf("read: %q %v", b, err)
	}
	if f, err = l.Find("", filepath.Join(music, "A", "01.mp3")); err != nil || f.Kind != KindEmbedded {
		t.Errorf("embedded: %+v %v", f, err)
	}
	if _, err = l.Read(f); !errors.Is(err, ErrNoCover) {
		t.Errorf("no picture in the file: %v", err)
	}
	for _, p := range []string{"", filepath.Join(music, "A", "missing.png"), filepath.Join(filepath.Dir(music), "outside.png"), "/etc/passwd"} {
		if _, err := l.Find("", p); !errors.Is(err, ErrNoCover) {
			t.Errorf("Find(%q): %v", p, err)
		}
	}
}

func TestReadLimit(t *testing.T) {
	music := t.TempDir()
	l := Locator{MusicDir: music}
	p := filepath.Join(music, "big.jpg")
	write(t, p, make([]byte, MaxRead+1))
	if _, err := l.Load("", p); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big file: %v", err)
	}
	write(t, p, make([]byte, MaxRead))
	if b, err := l.Load("", p); err != nil || len(b) != MaxRead {
		t.Errorf("file at the limit: %d %v", len(b), err)
	}
}
