package lyrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestSidecar(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch answer {
		case "":
			http.NotFound(w, r)
		case "error":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			_, _ = w.Write([]byte(answer))
		}
	}))
	defer srv.Close()
	s := New(nil, true, srv.URL)
	dir := t.TempDir()
	track := func(name string, tags map[string]string) Track {
		p := filepath.Join(dir, name)
		testaudio.Write(t, p, tags)
		return Track{Path: p, Title: "Song", Artist: "Band", Album: "B", DurationMS: 1000}
	}
	read := func(tr Track) string {
		b, _ := os.ReadFile(strings.TrimSuffix(tr.Path, ".flac") + ".lrc")
		return string(b)
	}

	// Synced lyrics become a .lrc that the normal lookup reads back.
	answer = `{"instrumental":false,"plainLyrics":"one\ntwo","syncedLyrics":"[00:01.00]one\n[00:02.50]two"}`
	a := track("a.flac", map[string]string{"title": "Song"})
	if out, err := s.Sidecar(ctx, a); err != nil || out != SidecarWritten {
		t.Fatalf("synced: %s %v", out, err)
	}
	if got := read(a); got != "[00:01.00]one\n[00:02.50]two\n" {
		t.Errorf("lrc = %q", got)
	}
	if l, err := s.Get(ctx, a); err != nil || l.Source != "file" || len(l.Lines) != 2 {
		t.Errorf("read back: %+v %v", l, err)
	}
	// Once there is a file nobody is asked again.
	n := calls.Load()
	if out, _ := s.Sidecar(ctx, a); out != SidecarHave || calls.Load() != n {
		t.Errorf("repeated: %s, %d calls", out, calls.Load()-n)
	}

	// Plain lyrics when that is all there is.
	answer = `{"instrumental":false,"plainLyrics":"one\ntwo","syncedLyrics":null}`
	b := track("b.flac", nil)
	if out, err := s.Sidecar(ctx, b); err != nil || out != SidecarWritten || read(b) != "one\ntwo\n" {
		t.Errorf("plain: %s %v %q", out, err, read(b))
	}
	if l, _ := s.Get(ctx, b); l.Text != "one\ntwo" {
		t.Errorf("plain read back: %+v", l)
	}

	// Lyrics embedded in the file stay and need no request.
	c := track("c.flac", map[string]string{"lyrics": "embedded"})
	n = calls.Load()
	if out, _ := s.Sidecar(ctx, c); out != SidecarHave || calls.Load() != n || read(c) != "" {
		t.Errorf("embedded: %s", out)
	}

	// Nothing found, instrumental, or a broken answer: no file, no panic.
	d := track("d.flac", nil)
	answer = ""
	if out, err := s.Sidecar(ctx, d); err != nil || out != SidecarNone || read(d) != "" {
		t.Errorf("not found: %s %v", out, err)
	}
	answer = `{"instrumental":true,"plainLyrics":null,"syncedLyrics":null}`
	if out, _ := s.Sidecar(ctx, d); out != SidecarNone || read(d) != "" {
		t.Errorf("instrumental: %s", out)
	}
	answer = "error"
	if out, err := s.Sidecar(ctx, d); err == nil || out != SidecarNone {
		t.Errorf("server error: %s %v", out, err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".fjolka-*")); len(m) != 0 {
		t.Errorf("temp files left: %v", m)
	}

	// Offline: only local lyrics count.
	off := New(nil, false, srv.URL)
	n = calls.Load()
	if out, err := off.Sidecar(ctx, d); err != nil || out != SidecarOffline || calls.Load() != n {
		t.Errorf("offline: %s %v", out, err)
	}
}

func TestFromFileIsCapped(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.flac")
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]fine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, ok := fromFile(audio); !ok || len(l.Lines) != 1 {
		t.Fatalf("normal file: %+v %v", l, ok)
	}
	// Too large: not read.
	if err := os.WriteFile(lrc, []byte(strings.Repeat("a", maxLRCBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := fromFile(audio); ok {
		t.Error("oversized file read")
	}
	// A link is not followed.
	target := filepath.Join(dir, "elsewhere.txt")
	if err := os.WriteFile(target, []byte("not lyrics"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(lrc)
	if err := os.Symlink(target, lrc); err != nil {
		t.Skip("no links:", err)
	}
	if _, ok := fromFile(audio); ok {
		t.Error("linked file read")
	}
}
