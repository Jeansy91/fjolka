package subsonic

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jeansy91/fjolka/internal/lyrics"
)

func TestLyrics(t *testing.T) {
	e := newEnv(t)
	write := func(rel, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.root, rel), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Bjork/Debut/02.lrc", "[offset:+0]\n[00:01.50]Crying line one\n[00:05.00]Line two\n[01:02.25]Last line\n")
	write("Bjork/Homogenic/01.lrc", "Plain first line\nSecond line\n\nAfter a gap\n")

	crying, hunter, joga := ids("tr", e.ids["Crying"]), ids("tr", e.ids["Hunter"]), ids("tr", e.ids["Joga"])

	// Synced lyrics from the .lrc file next to the song.
	r := e.ok("getLyricsBySongId", "id", crying).obj("lyricsList")
	sl := r.list("structuredLyrics")
	if len(sl) != 1 || sl[0]["synced"] != true || sl[0].str("lang") != "xxx" || sl[0].str("displayArtist") != "Björk" || sl[0].str("displayTitle") != "Crying" {
		t.Fatalf("structured lyrics = %v", r)
	}
	lines := sl[0].list("line")
	if len(lines) != 3 || lines[0].num("start") != 1500 || lines[0].str("value") != "Crying line one" || lines[2].num("start") != 62250 {
		t.Errorf("lines = %v", lines)
	}
	// A line at 0 ms keeps its start.
	write("Bjork/Debut/02.lrc", "[00:00.00]Zero\n[00:02.00]Two\n")
	lines = e.ok("getLyricsBySongId", "id", crying).obj("lyricsList").list("structuredLyrics")[0].list("line")
	if _, has := lines[0]["start"]; !has || lines[0].num("start") != 0 {
		t.Errorf("zero start = %v", lines[0])
	}

	// Plain lyrics: not synced, lines without start.
	sl = e.ok("getLyricsBySongId", "id", hunter).obj("lyricsList").list("structuredLyrics")
	if len(sl) != 1 || sl[0]["synced"] != false || len(sl[0].list("line")) != 4 || sl[0].list("line")[0]["start"] != nil || sl[0].list("line")[3].str("value") != "After a gap" {
		t.Errorf("plain = %v", sl)
	}
	// No lyrics: an empty list; unknown song: error 70.
	if r := e.ok("getLyricsBySongId", "id", joga).obj("lyricsList"); len(r.list("structuredLyrics")) != 0 {
		t.Errorf("no lyrics = %v", r)
	}
	e.fail(CodeNotFound, "getLyricsBySongId", "id", "tr-99999")
	e.fail(CodeNotFound, "getLyricsBySongId", "id", "al-1")
	e.fail(CodeMissingParam, "getLyricsBySongId")

	// The classic call finds the song by artist and title, case ignored, and answers with text.
	l := e.ok("getLyrics", "artist", "BJÖRK", "title", "crying").obj("lyrics")
	if l.str("value") != "Zero\nTwo" || l.str("artist") != "BJÖRK" || l.str("title") != "crying" {
		t.Errorf("getLyrics = %v", l)
	}
	if l := e.ok("getLyrics", "artist", "Björk", "title", "Hunter").obj("lyrics"); l.str("value") != "Plain first line\nSecond line\n\nAfter a gap" {
		t.Errorf("getLyrics plain = %v", l)
	}
	if l := e.ok("getLyrics", "title", "Hunter").obj("lyrics"); l.str("value") == "" { // artist is optional
		t.Errorf("getLyrics without artist = %v", l)
	}
	for _, kv := range [][]string{{"artist", "Björk", "title", "Nothing"}, {"artist", "The Beatles", "title", "Crying"}, {"artist", "Björk"}, {"title", "%"}, {}} {
		if l := e.ok("getLyrics", kv...).obj("lyrics"); l.str("value") != "" {
			t.Errorf("getLyrics %v = %v", kv, l)
		}
	}

	// A song whose file is outside the music folder has no lyrics.
	e.exec(`UPDATE tracks SET path = '/elsewhere/x.mp3' WHERE id = $1`, e.ids["Crying"])
	if r := e.ok("getLyricsBySongId", "id", crying).obj("lyricsList"); len(r.list("structuredLyrics")) != 0 {
		t.Errorf("outside the folder = %v", r)
	}
}

// TestLyricsOnline checks that lyrics missing locally are fetched from LRCLIB
// on demand, as the web app does, and then served from the database.
func TestLyricsOnline(t *testing.T) {
	e := newEnv(t)
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"instrumental":false,"plainLyrics":"a\nb","syncedLyrics":"[00:01.00]a\n[00:02.00]b\n"}`))
	}))
	defer ts.Close()
	e.inner.lyrics = lyrics.New(e.pool, true, ts.URL)

	joga := ids("tr", e.ids["Joga"])
	for range 2 {
		sl := e.ok("getLyricsBySongId", "id", joga).obj("lyricsList").list("structuredLyrics")
		if len(sl) != 1 || sl[0]["synced"] != true || len(sl[0].list("line")) != 2 || sl[0].list("line")[1].num("start") != 2000 {
			t.Fatalf("online lyrics = %v", sl)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("LRCLIB asked %d times, want 1 (the second answer comes from the database)", hits.Load())
	}
	// Without a lyrics service there are none.
	e.inner.lyrics = nil
	if r := e.ok("getLyricsBySongId", "id", ids("tr", e.ids["Hunter"])).obj("lyricsList"); len(r.list("structuredLyrics")) != 0 {
		t.Errorf("without service = %v", r)
	}
}
