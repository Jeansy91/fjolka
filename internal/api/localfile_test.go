package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalFileRejectsEscapingSymlinks(t *testing.T) {
	root := t.TempDir()
	music := filepath.Join(root, "music")
	outside := filepath.Join(root, "secret.txt")
	for _, d := range []string{music} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	inside := filepath.Join(music, "real.jpg")
	for _, f := range []string{outside, inside} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(music, "cover.jpg")); err != nil {
		t.Skip("symlinks unsupported")
	}
	if err := os.Symlink(inside, filepath.Join(music, "folder.jpg")); err != nil {
		t.Fatal(err)
	}
	s := &Server{musicDir: music}
	if _, ok := s.localFile(filepath.Join(music, "cover.jpg")); ok {
		t.Error("symlink to outside the library accepted")
	}
	if _, ok := s.localFile(filepath.Join(music, "folder.jpg")); !ok {
		t.Error("symlink inside the library rejected")
	}
	if _, ok := s.localFile(inside); !ok {
		t.Error("regular file rejected")
	}
	if _, ok := s.localFile(music); ok {
		t.Error("directory accepted")
	}
}
