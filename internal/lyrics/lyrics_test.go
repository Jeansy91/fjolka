package lyrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestGet(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	var trackID int64
	err := pool.QueryRow(ctx, `
		WITH ar AS (INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ('A', 'a', 'a', 'a') RETURNING id),
		     al AS (INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) SELECT 'B', id, 'b', 'b', 'b' FROM ar RETURNING id, artist_id)
		INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key)
		SELECT '/x.mp3', 1, 1, 'T', id, artist_id, 'mp3', 't' FROM al RETURNING id`).Scan(&trackID)
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	answer := `{"instrumental":false,"plainLyrics":"one\ntwo","syncedLyrics":"[00:01.00]one\n[00:02.50]two"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if r.URL.Path != "/api/get" || q.Get("track_name") != "Song" || q.Get("artist_name") != "Band" || q.Get("duration") != "1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if answer == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	s := New(pool, true, srv.URL)

	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.flac")
	testaudio.Write(t, plain, map[string]string{"title": "Song"})
	tr := Track{ID: trackID, Path: plain, Title: "Song", Artist: "Band", Album: "B", DurationMS: 1000}

	// Online, then cached: LRCLIB is asked once.
	for range 2 {
		l, err := s.Get(ctx, tr)
		if err != nil || l.Source != "lrclib" || len(l.Lines) != 2 || l.Lines[1].Start != 2500 {
			t.Fatalf("lrclib: %+v, %v", l, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("lrclib asked %d times", calls.Load())
	}

	// Nothing found is remembered too.
	answer = ""
	if _, err := pool.Exec(ctx, `DELETE FROM lyrics`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if l, err := s.Get(ctx, tr); err != nil || l.Source != "" {
			t.Fatalf("not found: %+v, %v", l, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("lrclib asked %d times, want 2", calls.Load())
	}

	// Embedded lyrics win over online ones.
	tagged := filepath.Join(dir, "tagged.flac")
	testaudio.Write(t, tagged, map[string]string{"title": "Song", "lyrics": "From the tags\nsecond line"})
	tr.Path = tagged
	if l, _ := s.Get(ctx, tr); l.Source != "tags" || l.Text != "From the tags\nsecond line" {
		t.Fatalf("tags: %+v", l)
	}

	// An .lrc file next to the audio wins over everything.
	if err := os.WriteFile(filepath.Join(dir, "tagged.lrc"), []byte("[00:03.00]From the file\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Get(ctx, tr); l.Source != "file" || len(l.Lines) != 1 || l.Lines[0].Text != "From the file" {
		t.Fatalf("file: %+v", l)
	}

	// Offline: only local sources.
	tr.Path = plain
	if l, _ := New(pool, false, srv.URL).Get(ctx, tr); l.Source != "" {
		t.Fatalf("offline: %+v", l)
	}
}
