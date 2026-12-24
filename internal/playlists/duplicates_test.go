package playlists

import (
	"slices"
	"testing"
)

func TestFindDuplicates(t *testing.T) {
	base := dupSong{ID: 1, Title: "Song", Artist: "Band", DurationMS: 200000}
	other := func(title, artist string, ms int) dupSong {
		return dupSong{ID: 2, Title: title, Artist: artist, DurationMS: ms}
	}
	for _, c := range []struct {
		name string
		have dupSong
		want dupSong
		dup  bool
	}{
		{"same id", base, base, true},
		{"other album", base, other("Song", "Band", 201000), true},
		{"remaster suffix", base, other("Song - Remastered 2011", "Band", 200000), true},
		{"feat in title", base, other("Song (feat. Guest)", "Band", 200000), true},
		{"feat in artist", base, other("Song", "Band feat. Guest", 200000), true},
		{"live", base, other("Song (Live)", "Band", 200000), false},
		{"remix", base, other("Song - Club Remix", "Band", 200000), false},
		{"12 s longer", base, other("Song", "Band", 212000), true},
		{"12 s shorter", base, other("Song", "Band", 188000), true},
		{"over 12 s", base, other("Song", "Band", 212001), false},
		{"unknown duration added", base, other("Song", "Band", 0), true},
		{"unknown duration listed", other("Song", "Band", 0), base, true},
		{"other artist", base, other("Song", "Cover Band", 200000), false},
		{"empty title key", other("???", "Band", 0), dupSong{ID: 3, Title: "???", Artist: "Band"}, false},
		{"empty artist key", other("Song", "", 0), dupSong{ID: 3, Title: "Song"}, false},
		{"same recording", dupSong{ID: 1, Title: "A", Artist: "X", DurationMS: 1000, MBID: "m"},
			dupSong{ID: 2, Title: "B", Artist: "Y", DurationMS: 90000, MBID: "m"}, true},
		{"no recording id", dupSong{ID: 1, Title: "A", Artist: "X"}, dupSong{ID: 2, Title: "B", Artist: "Y"}, false},
	} {
		got := findDuplicates([]dupSong{c.have}, []dupSong{c.want})
		var want []Duplicate
		if c.dup {
			want = []Duplicate{{TrackID: c.want.ID, Existing: c.have.ID}}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", c.name, got, want)
		}
	}
}

func TestFindDuplicatesPicksAndOrder(t *testing.T) {
	song := func(id int64, title string, ms int) dupSong {
		return dupSong{ID: id, Title: title, Artist: "Band", DurationMS: ms}
	}
	have := []dupSong{song(1, "Song", 300000), song(2, "Song", 200000), song(3, "Song", 200000), song(4, "Other", 0)}
	// The same id wins over an earlier match; else the first fitting one. New
	// songs are not compared with each other.
	want := []dupSong{song(4, "Other", 0), song(5, "New", 0), song(6, "New", 0), song(3, "Song", 200000), song(7, "Song", 200000)}
	got := findDuplicates(have, want)
	if w := []Duplicate{{4, 4}, {3, 3}, {7, 2}}; !slices.Equal(got, w) {
		t.Errorf("%v, want %v", got, w)
	}
}
