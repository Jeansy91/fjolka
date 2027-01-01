package scanner

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIncrementalScan(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	a1 := filepath.Join(root, "Björk", "Debut", "01.flac")
	a2 := filepath.Join(root, "Björk", "Debut", "02.mp3")
	c1 := filepath.Join(root, "Mix", "01.mp3")
	testaudio.Write(t, a1, map[string]string{"title": "Human Behaviour", "artist": "Björk", "album": "Debut", "track": "1/11", "date": "1993-07-05"})
	testaudio.Write(t, a2, map[string]string{"title": "Crying", "artist": "Björk", "album": "Debut", "track": "2"})
	testaudio.Write(t, c1, map[string]string{"title": "Song", "artist": "Somebody", "album": "Mix", "album_artist": "Various Artists"})
	if err := os.WriteFile(filepath.Join(root, "Björk", "Debut", "cover.jpg"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New(pool, root, 2, log)
	if err := s.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Added != 3 || st.Updated != 0 || st.Failed != 0 {
		t.Fatalf("first scan: %+v", st)
	}
	if got := count(t, pool, "albums"); got != 2 {
		t.Fatalf("albums = %d, want 2", got)
	}
	if got := count(t, pool, "artists"); got != 3 {
		t.Fatalf("artists = %d, want 3 (Björk, Somebody, Various Artists)", got)
	}
	var trackCount, year int
	var cover string
	if err := pool.QueryRow(ctx, `SELECT track_count, year, cover_path FROM albums WHERE title = 'Debut'`).Scan(&trackCount, &year, &cover); err != nil {
		t.Fatal(err)
	}
	if trackCount != 2 || year != 1993 || filepath.Base(cover) != "cover.jpg" {
		t.Fatalf("Debut: tracks=%d year=%d cover=%q", trackCount, year, cover)
	}
	var trackNo, durationMS int
	if err := pool.QueryRow(ctx, `SELECT track_no, duration_ms FROM tracks WHERE path = $1`, a1).Scan(&trackNo, &durationMS); err != nil {
		t.Fatal(err)
	}
	if trackNo != 1 || durationMS < 900 || durationMS > 1100 {
		t.Fatalf("track_no=%d duration=%d", trackNo, durationMS)
	}

	// Unchanged library: nothing is re-read.
	if err := s.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Added+st.Updated+st.Removed != 0 || st.Seen != 3 {
		t.Fatalf("second scan: %+v", st)
	}

	// Changed file is picked up.
	testaudio.Write(t, a2, map[string]string{"title": "Crying (Remix)", "artist": "Björk", "album": "Debut", "track": "2"})
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(a2, later, later); err != nil {
		t.Fatal(err)
	}
	if err := s.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Updated != 1 || st.Added != 0 {
		t.Fatalf("third scan: %+v", st)
	}

	// Removed file drops its album and now unused artists.
	if err := os.RemoveAll(filepath.Join(root, "Mix")); err != nil {
		t.Fatal(err)
	}
	if err := s.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Removed != 1 {
		t.Fatalf("fourth scan: %+v", st)
	}
	if got := count(t, pool, "albums"); got != 1 {
		t.Fatalf("albums = %d, want 1", got)
	}
	if got := count(t, pool, "artists"); got != 1 {
		t.Fatalf("artists = %d, want 1", got)
	}

	// A missing music folder must not wipe the library.
	s2 := New(pool, filepath.Join(root, "gone"), 2, log)
	if err := s2.Run(ctx, false); err == nil {
		t.Fatal("expected error for missing folder")
	}
	if got := count(t, pool, "tracks"); got != 2 {
		t.Fatalf("tracks = %d after failed scan, want 2", got)
	}
}

func TestScanOneFolder(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(pool, root, 2, log)

	old := filepath.Join(root, "Old", "Album", "01.flac")
	testaudio.Write(t, old, map[string]string{"title": "Old Song", "artist": "Old", "album": "Album"})
	if err := s.Run(ctx, false); err != nil {
		t.Fatal(err)
	}

	// Something new in one folder, and something gone elsewhere: only the folder is looked at.
	fresh := filepath.Join(root, "New", "Record", "01.flac")
	testaudio.Write(t, fresh, map[string]string{"title": "New Song", "artist": "New", "album": "Record"})
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := s.RunPath(ctx, filepath.Join(root, "New", "Record")); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Added != 1 || st.Removed != 0 || st.Seen != 1 {
		t.Fatalf("folder scan: %+v", st)
	}
	if got := count(t, pool, "tracks"); got != 2 {
		t.Fatalf("tracks = %d, want the old one kept and the new one added", got)
	}
	if got := count(t, pool, "albums"); got != 2 {
		t.Fatalf("albums = %d", got)
	}

	// What is gone from the folder is removed, nothing else.
	if err := os.Remove(fresh); err != nil {
		t.Fatal(err)
	}
	testaudio.Write(t, filepath.Join(root, "New", "Record", "02.flac"), map[string]string{"title": "Another", "artist": "New", "album": "Record"})
	if err := s.RunPath(ctx, filepath.Join(root, "New", "Record")); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Added != 1 || st.Removed != 1 {
		t.Fatalf("second folder scan: %+v", st)
	}
	if got := count(t, pool, "tracks"); got != 2 {
		t.Fatalf("tracks = %d", got)
	}

	// Outside of the library, or not there: refused.
	if err := s.RunPath(ctx, t.TempDir()); err == nil {
		t.Error("folder outside of the library accepted")
	}
	if err := s.RunPath(ctx, filepath.Join(root, "..", filepath.Base(root)+"x")); err == nil {
		t.Error("sibling folder accepted")
	}
	if err := s.RunPath(ctx, filepath.Join(root, "missing")); err == nil {
		t.Error("missing folder accepted")
	}
	if got := count(t, pool, "tracks"); got != 2 {
		t.Fatalf("a refused scan changed the library: %d", got)
	}
}

func TestRescanPathFindsNewFolderCover(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	s := New(pool, root, 2, slog.New(slog.NewTextHandler(io.Discard, nil)))
	dir := filepath.Join(root, "A", "B")
	testaudio.Write(t, filepath.Join(dir, "01.flac"), map[string]string{"title": "Song", "artist": "A", "album": "B"})
	if err := s.RunPath(ctx, dir); err != nil {
		t.Fatal(err)
	}
	cover := func() string {
		var c *string
		if err := pool.QueryRow(ctx, `SELECT cover_path FROM albums`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		if c == nil {
			return ""
		}
		return filepath.Base(*c)
	}
	if got := cover(); got != "" {
		t.Fatalf("cover before: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "cover.jpg"), []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The unchanged file isn't read again, so a quick scan doesn't see the image.
	if err := s.RunPath(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if got := cover(); got != "" {
		t.Fatalf("a quick scan found the cover: %q", got)
	}
	if err := s.RescanPath(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if got := cover(); got != "cover.jpg" {
		t.Errorf("cover after rescan: %q", got)
	}
	if err := s.RescanPath(ctx, filepath.Join(t.TempDir(), "elsewhere")); err == nil {
		t.Error("a folder outside the library was scanned")
	}
}

func TestBusyWhileHeld(t *testing.T) {
	s := New(nil, t.TempDir(), 1, nil)
	if s.Busy() {
		t.Error("busy at the start")
	}
	release, err := s.Hold()
	if err != nil || !s.Busy() {
		t.Errorf("held: %v %v", s.Busy(), err)
	}
	release()
	if s.Busy() {
		t.Error("busy after the release")
	}
}

func TestScanReadsAllArtistIDs(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	const a, b = "aaaaaaaa-1111-4111-8111-111111111111", "bbbbbbbb-2222-4222-8222-222222222222"

	// Several values, one value as Picard writes it to ID3v2.3, and a first
	// file of an artist without IDs.
	multi := filepath.Join(root, "A", "01.flac")
	testaudio.Write(t, multi, map[string]string{"title": "One", "artist": "A x B", "album": "One"})
	if err := taglib.WriteTags(multi, map[string][]string{taglib.MusicBrainzArtistID: {a, b}}, 0); err != nil {
		t.Fatal(err)
	}
	testaudio.Write(t, filepath.Join(root, "B", "01.mp3"), map[string]string{"title": "Two", "artist": "C x D", "album": "Two"})
	testaudio.Write(t, filepath.Join(root, "B", "02.mp3"), map[string]string{"title": "Three", "artist": "C x D", "album": "Two",
		"MusicBrainz Artist Id": a + "/" + b})
	s := New(pool, root, 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := s.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A x B", "C x D"} {
		var got []string
		if err := pool.QueryRow(ctx, `SELECT tag_mbids::text[] FROM artists WHERE name = $1`, name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []string{a, b}) {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A rescan without IDs keeps the known ones.
	testaudio.Write(t, filepath.Join(root, "B", "02.mp3"), map[string]string{"title": "Three", "artist": "C x D", "album": "Two"})
	if err := s.Run(ctx, true); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT cardinality(tag_mbids) FROM artists WHERE name = 'C x D'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d IDs, %v", n, err)
	}
}
