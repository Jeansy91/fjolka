package acquisition

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestImportTellsTheAlbumFolder(t *testing.T) {
	e := newImportEnv(t)
	var dirs []string
	e.svc.SetOnAlbum(func(_ context.Context, dir string) { dirs = append(dirs, dir) })
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("download: %s %q", st, code)
	}
	if want := []string{filepath.Join(e.lib, "Radiohead", "OK Computer (1997)")}; !slices.Equal(dirs, want) {
		t.Errorf("hook got %v, want %v", dirs, want)
	}
}
