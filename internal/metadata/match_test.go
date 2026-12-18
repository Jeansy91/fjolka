package metadata

import (
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func credit(id, name string) musicbrainz.Credit {
	return musicbrainz.Credit{Name: name, Artist: musicbrainz.Artist{ID: id, Name: name}}
}

func release(id, rg, title, artist string, score, tracks int, date string) musicbrainz.Release {
	return musicbrainz.Release{
		ID: id, Title: title, Score: score, TrackCount: tracks, Date: date, Status: "Official",
		ArtistCredit: []musicbrainz.Credit{credit("artist-"+artist, artist)},
		ReleaseGroup: musicbrainz.ReleaseGroup{ID: rg},
	}
}

func TestNorm(t *testing.T) {
	for in, want := range map[string]string{
		"Björk  ":            "bjork",
		"AC/DC":              "ac dc",
		"Guns N' Roses":      "guns n roses",
		"Simon & Garfunkel":  "simon and garfunkel",
		"  Sigur   Rós!!!  ": "sigur ros",
		"Ænima":              "aenima",
	} {
		if got := norm(in); got != want {
			t.Errorf("norm(%q) = %q, want %q", in, got, want)
		}
	}
	if artistNorm("The Beatles") != artistNorm("Beatles") {
		t.Error("leading The should not matter")
	}
	for in, want := range map[string]string{
		"OK Computer (Deluxe Edition)":      "OK Computer",
		"Abbey Road [Remastered]":           "Abbey Road",
		"Rumours - 2004 Remaster":           "Rumours",
		"Album (Bonus Track Version) [CD1]": "Album",
		"Heroes (Live)":                     "Heroes (Live)",
		"(Remastered)":                      "(Remastered)",
	} {
		if got := stripEdition(in); got != want {
			t.Errorf("stripEdition(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSimilarity(t *testing.T) {
	if Similarity("abc", "abc") != 1 || Similarity("", "abc") != 0 {
		t.Error("bounds")
	}
	if s := Similarity("kitten", "sitting"); s < 0.55 || s > 0.58 {
		t.Errorf("kitten/sitting = %v", s)
	}
	if TitleSimilarity("OK Computer", "OK Computer (Deluxe Edition)") < 0.96 {
		t.Error("edition notes should be ignored")
	}
	if TitleSimilarity("OK Computer", "Kid A") > 0.3 {
		t.Error("different titles")
	}
	if NameSimilarity("Beatles", "The Beatles") != 1 {
		t.Error("The")
	}
}

func TestBestRelease(t *testing.T) {
	a := Album{Title: "OK Computer", Artist: "Radiohead", Year: 1997, Tracks: 12}
	good := release("r1", "g1", "OK Computer", "Radiohead", 100, 12, "1997-05-21")

	t.Run("exact", func(t *testing.T) {
		c, ok := BestRelease(a, []musicbrainz.Release{
			release("x", "gx", "OK Computer OKNOTOK 1997 2017", "Radiohead", 80, 23, "2017-06-23"), good})
		if !ok || c.Release.ID != "r1" || c.Total < 0.95 {
			t.Errorf("got %v %+v", ok, c)
		}
	})
	t.Run("reissues of one release group don't compete", func(t *testing.T) {
		other := release("r2", "g1", "OK Computer", "Radiohead", 95, 12, "1997-06-16")
		if c, ok := BestRelease(a, []musicbrainz.Release{other, good}); !ok || c.Release.ID != "r1" {
			t.Errorf("got %v %v", ok, c.Release.ID)
		}
	})
	t.Run("explicit edition beats clean at equal fit", func(t *testing.T) {
		clean := release("rc", "g1", "OK Computer", "Radiohead", 100, 12, "1997-05-21")
		clean.Disambiguation = "clean"
		expl := release("re", "g1", "OK Computer", "Radiohead", 98, 12, "1997-06-16")
		expl.Disambiguation = "explicit"
		for _, rels := range [][]musicbrainz.Release{{clean, expl, good}, {good, expl, clean}, {clean, good}} {
			c, ok := BestRelease(a, rels)
			if !ok || c.Release.Disambiguation == "clean" {
				t.Errorf("picked %q (%v) of %d", c.Release.Disambiguation, ok, len(rels))
			}
		}
		if c, _ := BestRelease(a, []musicbrainz.Release{clean, expl, good}); c.Release.ID != "re" {
			t.Errorf("want the explicit edition, got %s", c.Release.ID)
		}
		// A clean release that fits clearly better (track count) still wins.
		short := release("rs", "g1", "OK Computer", "Radiohead", 100, 6, "1997")
		short.Disambiguation = "explicit"
		if c, ok := BestRelease(a, []musicbrainz.Release{clean, short}); !ok || c.Release.ID != "rc" {
			t.Errorf("a much better fit must win: %v %s", ok, c.Release.ID)
		}
	})
	t.Run("ambiguous release groups", func(t *testing.T) {
		other := release("r2", "g2", "OK Computer", "Radiohead", 100, 12, "1997-05-21")
		if _, ok := BestRelease(a, []musicbrainz.Release{good, other}); ok {
			t.Error("two equal candidates from different release groups must not match")
		}
	})
	t.Run("edition and missing tracks", func(t *testing.T) {
		deluxe := release("d", "gd", "OK Computer (Deluxe Edition)", "Radiohead", 90, 20, "2009-01-01")
		partial := Album{Title: "OK Computer", Artist: "Radiohead", Tracks: 6}
		if c, ok := BestRelease(partial, []musicbrainz.Release{deluxe}); !ok || c.Release.ID != "d" {
			t.Errorf("got %v", ok)
		}
	})
	t.Run("wrong artist", func(t *testing.T) {
		if _, ok := BestRelease(a, []musicbrainz.Release{release("c", "gc", "OK Computer", "Some Cover Band", 100, 12, "2001")}); ok {
			t.Error("artist mismatch accepted")
		}
	})
	t.Run("wrong title", func(t *testing.T) {
		if _, ok := BestRelease(a, []musicbrainz.Release{release("c", "gc", "Kid A", "Radiohead", 100, 10, "2000")}); ok {
			t.Error("title mismatch accepted")
		}
	})
	t.Run("nothing", func(t *testing.T) {
		if _, ok := BestRelease(a, nil); ok {
			t.Error("no candidates")
		}
	})
	t.Run("artist spelling", func(t *testing.T) {
		b := Album{Title: "Homogenic", Artist: "Bjork", Tracks: 10}
		if _, ok := BestRelease(b, []musicbrainz.Release{release("h", "gh", "Homogenic", "Björk", 100, 10, "1997")}); !ok {
			t.Error("accents should not matter")
		}
	})
}

func TestVariousArtists(t *testing.T) {
	a := Album{Title: "Now That's What I Call Music 50", Artist: "Various Artists", Tracks: 40}
	if !a.Various() || !(Album{Artist: "Verschiedene Interpreten"}).Various() || !(Album{Artist: "Unknown Artist"}).Various() {
		t.Error("Various")
	}
	right := release("v1", "gv1", "Now That's What I Call Music 50", "Various Artists", 100, 40, "2001")
	if c, ok := BestRelease(a, []musicbrainz.Release{right}); !ok || c.Artist != 0 {
		t.Errorf("compilation not matched: %v", ok)
	}
	// Same title, but the track count is far off: not trustworthy without an artist.
	wrong := release("v2", "gv2", "Now That's What I Call Music 50", "Various Artists", 100, 20, "2001")
	if _, ok := BestRelease(a, []musicbrainz.Release{wrong}); ok {
		t.Error("compilation matched with wrong track count")
	}
	// Different title is never accepted.
	if _, ok := BestRelease(a, []musicbrainz.Release{release("v3", "gv3", "Now That's What I Call Music 51", "Various Artists", 100, 40, "2001")}); ok {
		t.Error("different volume accepted")
	}
}

func tr(id, title string, pos int) musicbrainz.Track {
	return musicbrainz.Track{ID: "rt-" + id, Position: pos, Title: title, Recording: musicbrainz.Recording{ID: "rec-" + id, Title: title}}
}

func TestMapTracks(t *testing.T) {
	rel := &musicbrainz.Release{Media: []musicbrainz.Medium{
		{Position: 1, Tracks: []musicbrainz.Track{tr("a", "Airbag", 1), tr("b", "Paranoid Android", 2), tr("c", "Subterranean Homesick Alien", 3)}},
		{Position: 2, Tracks: []musicbrainz.Track{tr("d", "Bonus Song", 1)}},
	}}
	local := []LocalTrack{
		{ID: 1, Title: "Airbag", DiscNo: 1, TrackNo: 1},
		{ID: 2, Title: "Paranoid Android", TrackNo: 2},                   // no disc number
		{ID: 3, Title: "Wrong Title At Position", DiscNo: 1, TrackNo: 3}, // title check fails, not found elsewhere
		{ID: 4, Title: "Bonus Song", DiscNo: 1, TrackNo: 9},              // wrong position, found by title
		{ID: 5, Title: "Unrelated", TrackNo: 0},
	}
	got := map[int64]string{}
	for _, m := range MapTracks(local, rel) {
		got[m.TrackID] = m.Recording + "/" + m.ReleaseTrack
	}
	want := map[int64]string{1: "rec-a/rt-a", 2: "rec-b/rt-b", 4: "rec-d/rt-d"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("track %d: %q, want %q", id, got[id], w)
		}
	}

	// A release track is used once.
	dup := MapTracks([]LocalTrack{{ID: 1, Title: "Airbag", TrackNo: 1}, {ID: 2, Title: "Airbag", TrackNo: 1}}, rel)
	if len(dup) != 1 {
		t.Errorf("duplicate local tracks: %v", dup)
	}
}

func TestBestArtist(t *testing.T) {
	a := func(id, name string, score int) musicbrainz.Artist {
		return musicbrainz.Artist{ID: id, Name: name, Score: score}
	}
	if b, ok := BestArtist("Radiohead", []musicbrainz.Artist{a("1", "Radiohead", 100), a("2", "Radiohead Tribute", 70)}); !ok || b.ID != "1" {
		t.Errorf("unique exact: %v %v", ok, b)
	}
	if _, ok := BestArtist("Nirvana", []musicbrainz.Artist{a("1", "Nirvana", 100), a("2", "Nirvana", 100)}); ok {
		t.Error("ambiguous names accepted")
	}
	if _, ok := BestArtist("Nirvana", []musicbrainz.Artist{a("1", "Nirvana", 100), a("2", "Nirvana", 70)}); ok {
		t.Error("same name at a lower rank accepted")
	}
	if _, ok := BestArtist("Radiohed", []musicbrainz.Artist{a("1", "Radiohead", 100)}); ok {
		t.Error("fuzzy name accepted")
	}
	if _, ok := BestArtist("Radiohead", []musicbrainz.Artist{a("1", "Radiohead", 80)}); ok {
		t.Error("low score accepted")
	}
	if _, ok := BestArtist("Beatles", []musicbrainz.Artist{a("1", "The Beatles", 100)}); !ok {
		t.Error("The should not matter")
	}
}
