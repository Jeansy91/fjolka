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

// str renders an optional lossless type; "" is null.
func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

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

	// Album title to the album's type and the types of its songs by path order.
	want := map[string]struct {
		album  string
		tracks []string
	}{
		"flac":     {"FLAC", []string{"FLAC", "FLAC"}},
		"mixed":    {"mixed", []string{"FLAC", "ALAC"}},
		"partly":   {"", []string{"FLAC", ""}},
		"alac":     {"ALAC", []string{"ALAC"}},
		"aac":      {"", []string{""}},
		"wav":      {"WAV", []string{"WAV"}},
		"wav24":    {"WAV", []string{"WAV"}},
		"adpcm":    {"", []string{""}},
		"aiff":     {"AIFF", []string{"AIFF"}},
		"aif":      {"AIFF", []string{"AIFF"}},
		"wavpack":  {"WavPack", []string{"WavPack"}},
		"oggflac":  {"FLAC", []string{"FLAC"}},
		"vorbis":   {"", []string{""}},
		"replaced": {"FLAC", []string{"FLAC"}},
	}
	got := albums()
	for title, w := range want {
		a, ok := got[title]
		if !ok {
			t.Fatalf("album %q missing", title)
		}
		if str(a.Lossless) != w.album {
			t.Errorf("album %q: lossless = %q, want %q", title, str(a.Lossless), w.album)
		}
		d, err := lib.Album(ctx, a.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Tracks) != len(w.tracks) {
			t.Fatalf("album %q: %d tracks", title, len(d.Tracks))
		}
		for i, tr := range d.Tracks {
			if str(tr.Lossless) != w.tracks[i] {
				t.Errorf("album %q track %d (%s): lossless = %q, want %q", title, i, tr.Format, str(tr.Lossless), w.tracks[i])
			}
		}
	}

	hires, err := lib.Album(ctx, got["flac"].ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if tr := hires.Tracks[1]; tr.BitDepth == nil || *tr.BitDepth != 24 || tr.SampleRate == nil || *tr.SampleRate != 96000 {
		t.Errorf("hi-res detail: bit depth %v, sample rate %v", tr.BitDepth, tr.SampleRate)
	}

	// A file replaced by a lossy one (same album, new path) takes the mark away.
	if err := os.Remove(replaced); err != nil {
		t.Fatal(err)
	}
	write("replaced", "1.mp3")
	if err := sc.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if a := albums()["replaced"]; a.Lossless != nil {
		t.Errorf("after replacing with MP3: lossless = %q", *a.Lossless)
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
	if a := albums()["wav"]; a.Lossless != nil {
		t.Errorf("after rewriting as ADPCM: lossless = %q", *a.Lossless)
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
	for _, c := range []struct{ format, codec, want string }{
		{"dsf", "dsd", "DSD"},
		{"ape", "ape", "APE"},
		{"wma", "wma9lossless", "WMA Lossless"},
		{"wma", "wma2", ""},
	} {
		var got *string
		if err := pool.QueryRow(ctx, `
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, codec, search_key)
			VALUES ($1, 1, 1, 't', $2, $3, $4, $5, 't') RETURNING lossless`,
			c.format+"/"+c.codec, albumID, artistID, c.format, c.codec).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if str(got) != c.want {
			t.Errorf("%s/%s: lossless = %q, want %q", c.format, c.codec, str(got), c.want)
		}
	}
}
