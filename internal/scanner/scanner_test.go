package scanner

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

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
