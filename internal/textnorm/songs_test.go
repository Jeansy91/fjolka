package textnorm

import "testing"

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Song":                              "Song",
		"Song (feat. Rihanna)":              "Song",
		"Song (with Rihanna)":               "Song",
		"Song [Explicit]":                   "Song",
		"Song - Remastered 2011":            "Song",
		"Song - 2011 Remaster":              "Song",
		"Song (Remastered)":                 "Song",
		"Song (2009 Remaster) (feat. X)":    "Song",
		"Song - Radio Edit":                 "Song",
		"Song (Official Video)":             "Song",
		"Song [Official Music Video HD]":    "Song",
		"Song (Lyrics)":                     "Song",
		"Song feat. Someone":                "Song",
		"Song - Single Version":             "Song",
		"Song (Live at Wembley)":            "Song (Live at Wembley)",
		"Song (Acoustic)":                   "Song (Acoustic)",
		"Song - Live":                       "Song - Live",
		"Song (Remix)":                      "Song (Remix)",
		"Lost Without You (Deluxe Edition)": "Lost Without You",
		"(Don't Fear) The Reaper":           "(Don't Fear) The Reaper",
		"Cleaner":                           "Cleaner",
		"Withdrawal":                        "Withdrawal",
		"Feat Me":                           "Feat Me",
		"Song (Clean Version)":              "Song",
		"Song - Mono Version":               "Song",
		"Song (feat. A) [Remastered 2015]":  "Song",
		"Song - Bonus Track":                "Song",
		"Dance (Edited)":                    "Dance",
		"Hello (Explicit) - Remastered":     "Hello",
		"  Spaces (Explicit)  ":             "Spaces",
		"Only (Explicit)":                   "Only",
		"(Explicit)":                        "(Explicit)",
	} {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSongKeyAndArtistKey(t *testing.T) {
	same := [][2]string{
		{"Don't Stop Me Now", "Don’t Stop Me Now (Remastered 2011)"},
		{"Björk", "bjork"},
		{"Rock & Roll", "Rock and Roll [Explicit]"},
		{"Café del Mar", "Cafe Del Mar - Radio Edit"},
	}
	for _, c := range same {
		if SongKey(c[0]) != SongKey(c[1]) {
			t.Errorf("SongKey(%q)=%q != SongKey(%q)=%q", c[0], SongKey(c[0]), c[1], SongKey(c[1]))
		}
	}
	if SongKey("Song (Live)") == SongKey("Song") {
		t.Error("live version must stay a different song")
	}
	if ArtistKey("AC/DC") != "ac dc" || ArtistKey("The Beatles") != "beatles" || ArtistKey("Guns N' Roses") != "guns n roses" {
		t.Errorf("artist keys: %q %q %q", ArtistKey("AC/DC"), ArtistKey("The Beatles"), ArtistKey("Guns N' Roses"))
	}
	if SongKey("日本語の歌") == "" {
		t.Error("non-latin titles keep their letters")
	}
}
