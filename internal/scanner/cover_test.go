package scanner

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

const (
	wmpSmall = "AlbumArtSmall.jpg"
	wmpLarge = "AlbumArt_{11111111-2222-3333-4444-555555555555}_Large.jpg"
)

// picture is a square PNG; the decoders go by content, not by file name.
func picture(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// track writes an audio file, with embedded art of the given size unless 0.
func track(t *testing.T, path string, side int, tags map[string]string) {
	t.Helper()
	testaudio.Write(t, path, tags)
	if side > 0 {
		if err := taglib.WriteImage(path, picture(t, side)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindCover(t *testing.T) {
	for _, tc := range []struct {
		name   string
		images map[string]int // file name -> side, 0 for an undecodable file
		art    []int          // embedded art of 01.mp3, 02.mp3, ...
		want   string
		small  bool
	}{
		{name: "embedded beats small folder", images: map[string]int{"Folder.jpg": 200}, art: []int{600}, want: "01.mp3"},
		{name: "later file has the art", images: map[string]int{"Folder.jpg": 200}, art: []int{0, 0, 600}, want: "03.mp3"},
		{name: "only three files asked", images: map[string]int{"Folder.jpg": 200}, art: []int{0, 0, 0, 600}, want: "Folder.jpg", small: true},
		{name: "larger named image", images: map[string]int{"Folder.jpg": 200, "front.jpg": 1000}, art: []int{600}, want: "front.jpg"},
		{name: "no embedded art", images: map[string]int{"Folder.jpg": 200}, art: []int{0}, want: "Folder.jpg", small: true},
		{name: "tie keeps the folder image", images: map[string]int{"Folder.jpg": 200}, art: []int{200}, want: "Folder.jpg", small: true},
		{name: "large enough preferred", images: map[string]int{"cover.jpg": 600}, art: []int{1400}, want: "cover.jpg"},
		{name: "unknown size preferred", images: map[string]int{"cover.jpg": 0}, art: []int{1400}, want: "cover.jpg"},
		{name: "media player files", images: map[string]int{wmpSmall: 75, wmpLarge: 200}, want: wmpLarge, small: true},
		{name: "media player files count as named", images: map[string]int{wmpLarge: 200, "aaa.jpg": 1000}, want: wmpLarge, small: true},
		{name: "back cover not picked", images: map[string]int{"Folder.jpg": 200, "back.jpg": 1000}, want: "Folder.jpg", small: true},
		{name: "other image as last resort", images: map[string]int{"back.jpg": 1000}, art: []int{1400}, want: "back.jpg"},
		{name: "no image", art: []int{600}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, side := range tc.images {
				data := []byte("img")
				if side > 0 {
					data = picture(t, side)
				}
				write(t, filepath.Join(dir, name), data)
			}
			for i, side := range tc.art {
				track(t, filepath.Join(dir, "0"+string(rune('1'+i))+".mp3"), side, nil)
			}
			got := findCover(dir)
			name := ""
			if got.path != "" {
				name = filepath.Base(got.path)
			}
			if name != tc.want || got.small != tc.small {
				t.Errorf("findCover = %q small=%v, want %q small=%v", name, got.small, tc.want, tc.small)
			}
		})
	}
}

func TestSmallFolderCovers(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	s := New(pool, root, 4, slog.New(slog.NewTextHandler(io.Discard, nil)))
	dir := filepath.Join(root, "A", "B")
	tags := map[string]string{"title": "Song", "artist": "A", "album": "B"}
	a1, a2 := filepath.Join(dir, "01.mp3"), filepath.Join(dir, "02.mp3")
	track(t, a1, 600, tags)
	track(t, a2, 0, tags)
	folder := filepath.Join(dir, "Folder.jpg")
	write(t, folder, picture(t, 200))

	scan := func() {
		t.Helper()
		if err := s.Run(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	albumCover := func() string {
		t.Helper()
		var c string
		if err := pool.QueryRow(ctx, `SELECT cover_path FROM albums`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	scan()
	if got := albumCover(); got != a1 {
		t.Fatalf("cover = %q, want the embedded art of %q", got, a1)
	}

	// A library scanned by the old rule, fixed by the migration and the next scan.
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	migration, err := os.ReadFile("../db/migrations/0031_small_folder_covers.sql")
	if err != nil {
		t.Fatal(err)
	}
	rev := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT art_rev FROM albums`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	old := func(width int, source string) {
		t.Helper()
		exec(`UPDATE tracks SET cover_path = $1`, folder)
		exec(`UPDATE albums SET cover_path = $1`, folder)
		exec(`ALTER TABLE tracks DROP COLUMN cover_small`)
		exec(`DELETE FROM cover_check`)
		if width > 0 {
			exec(`INSERT INTO cover_check (album_id, fingerprint, version, status, width, height, source)
			      SELECT id, 'x', 1, 'ok', $1, $1, $2 FROM albums`, width, source)
		}
		exec(string(migration))
		scan()
	}
	old(1000, "local")
	if st := s.Status(); st.Updated != 0 {
		t.Fatalf("a large cover was read again: %+v", st)
	}
	for _, c := range []struct {
		width  int
		source string
	}{{0, ""}, {200, "local"}, {1000, "online"}, {1000, "retouch"}} {
		before := rev()
		old(c.width, c.source)
		if st := s.Status(); st.Updated != 2 {
			t.Fatalf("check %+v: %+v", c, st)
		}
		if got := albumCover(); got != a1 {
			t.Fatalf("check %+v: cover = %q", c, got)
		}
		if r := rev(); r != before+1 {
			t.Errorf("check %+v: art_rev went from %d to %d", c, before, r)
		}
	}

	// A second disc with a small folder image doesn't take over, wherever it sorts.
	disc0 := filepath.Join(root, "A", "B disc", "01.mp3")
	track(t, disc0, 0, map[string]string{"title": "Other", "artist": "A", "album": "B", "disc": "1"})
	write(t, filepath.Join(filepath.Dir(disc0), "Folder.jpg"), picture(t, 200))
	exec(`UPDATE tracks SET disc_no = 2`)
	scan()
	if got := albumCover(); got != a1 {
		t.Fatalf("multi disc: cover = %q", got)
	}

	// The file the art came from is gone: the others are read again.
	if err := os.Rename(a1, filepath.Join(dir, "03.mp3")); err != nil {
		t.Fatal(err)
	}
	scan()
	if got, want := albumCover(), filepath.Join(dir, "03.mp3"); got != want {
		t.Fatalf("after rename: cover = %q, want %q", got, want)
	}
}
