package library_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestLossless(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	root := t.TempDir()
	write := func(album, name string, opts ...string) string {
		t.Helper()
		path := filepath.Join(root, album, name)
		testaudio.WriteWith(t, path, map[string]string{"title": name, "artist": "A", "album": album}, opts...)
		return path
	}
	alac := []string{"-c:a", "alac"}

	write("flac", "1.flac")
	write("flac", "2.flac", "-sample_fmt", "s32", "-ar", "96000")
	write("mixed", "1.flac")
	write("mixed", "2.m4a", alac...)
	write("partly", "1.flac")
	write("partly", "2.mp3")
	write("alac", "1.m4a", alac...)
	write("aac", "1.m4a")
	write("wav", "1.wav")
	write("wav24", "1.wav", "-c:a", "pcm_s24le")
	write("adpcm", "1.wav", "-c:a", "adpcm_ms")
	write("aiff", "1.aiff", "-write_id3v2", "1")
	write("aif", "1.aif", "-write_id3v2", "1")
	write("wavpack", "1.wv")
	write("oggflac", "1.oga", "-c:a", "flac")
	write("vorbis", "1.ogg", "-c:a", "libvorbis")
	replaced := write("replaced", "1.flac")

	sc := scanner.New(pool, root, 2, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	lib := library.New(pool)
	albums := func() map[string]library.Album {
		t.Helper()
		page, err := lib.Albums(ctx, library.SortTitle, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]library.Album{}
		for _, a := range page.Items {
			out[a.Title] = a
		}
		return out
	}

	// Album title to the album's mark and those of its songs by path order.
	const yes, no = true, false
	want := map[string]struct {
		album  bool
		tracks []bool
	}{
		"flac":     {yes, []bool{yes, yes}},
		"mixed":    {yes, []bool{yes, yes}},
		"partly":   {no, []bool{yes, no}},
		"alac":     {yes, []bool{yes}},
		"aac":      {no, []bool{no}},
		"wav":      {yes, []bool{yes}},
		"wav24":    {yes, []bool{yes}},
		"adpcm":    {no, []bool{no}},
		"aiff":     {yes, []bool{yes}},
		"aif":      {yes, []bool{yes}},
		"wavpack":  {yes, []bool{yes}},
		"oggflac":  {yes, []bool{yes}},
		"vorbis":   {no, []bool{no}},
		"replaced": {yes, []bool{yes}},
	}
	got := albums()
	for title, w := range want {
		a, ok := got[title]
		if !ok {
			t.Fatalf("album %q missing", title)
		}
		if a.Lossless != w.album {
			t.Errorf("album %q: lossless = %v, want %v", title, a.Lossless, w.album)
		}
		d, err := lib.Album(ctx, a.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Tracks) != len(w.tracks) {
			t.Fatalf("album %q: %d tracks", title, len(d.Tracks))
		}
		for i, tr := range d.Tracks {
			if tr.Lossless != w.tracks[i] {
				t.Errorf("album %q track %d (%s): lossless = %v, want %v", title, i, tr.Format, tr.Lossless, w.tracks[i])
			}
		}
	}

	// A file replaced by a lossy one (same album, new path) takes the mark away.
	if err := os.Remove(replaced); err != nil {
		t.Fatal(err)
	}
	write("replaced", "1.mp3")
	if err := sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if albums()["replaced"].Lossless {
		t.Error("still lossless after replacing with MP3")
	}

	// Also when the file keeps its path and only its content changes.
	path := write("wav", "1.wav", "-c:a", "adpcm_ms")
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if err := sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if albums()["wav"].Lossless {
		t.Error("still lossless after rewriting as ADPCM")
	}
}

// ffmpeg can't write these formats, so the database's rule is checked on rows
// inserted directly.
func TestLosslessColumn(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	var albumID, artistID int64
	if err := pool.QueryRow(ctx, `INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ('A', 'a', 'a', 'a') RETURNING id`).Scan(&artistID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO albums (title, album_key, sort_key, search_key, artist_id) VALUES ('B', 'b', 'b', 'b', $1) RETURNING id`, artistID).Scan(&albumID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		format, codec string
		want          bool
	}{
		{"dsf", "dsd", true},
		{"ape", "ape", true},
		{"wma", "wma9lossless", true},
		{"wma", "wma2", false},
		{"m4a", "", false},
	} {
		var got bool
		if err := pool.QueryRow(ctx, `
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, codec, search_key)
			VALUES ($1, 1, 1, 't', $2, $3, $4, $5, 't') RETURNING lossless`,
			c.format+"/"+c.codec, albumID, artistID, c.format, c.codec).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s/%s: lossless = %v, want %v", c.format, c.codec, got, c.want)
		}
	}
}
