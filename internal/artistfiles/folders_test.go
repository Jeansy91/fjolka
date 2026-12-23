package artistfiles

import (
	"maps"
	"testing"
)

func TestFolderDetection(t *testing.T) {
	type track struct {
		artist, album int64
		path          string
	}
	for _, c := range []struct {
		name    string
		artists map[int64][]string // the album artists and their folder names
		tracks  []track
		want    map[int64]string
	}{
		{"artist folder", map[int64][]string{1: {"Björk"}},
			[]track{{1, 1, "Bjork/Debut/01.flac"}, {1, 2, "Bjork/Post/01.flac"}}, map[int64]string{1: "Bjork"}},
		{"one album and discs", map[int64][]string{1: {"Muse"}},
			[]track{{1, 1, "Rock/Muse/Live/CD1/01.flac"}, {1, 1, "Rock/Muse/Live/Disc 2/01.flac"}}, map[int64]string{1: "Rock/Muse"}},
		{"common parent with another name", map[int64][]string{1: {"Ludwig van Beethoven"}},
			[]track{{1, 1, "Beethoven/Fifth/CD1/01.flac"}, {1, 2, "Beethoven/Ninth/01.flac"}}, map[int64]string{1: "Beethoven"}},
		{"one album under another name", map[int64][]string{1: {"Hans Zimmer"}},
			[]track{{1, 1, "Soundtracks/Dune/01.flac"}}, map[int64]string{}},
		{"two discs are one album", map[int64][]string{1: {"Hans Zimmer"}},
			[]track{{1, 1, "Scores/Dune/CD1/01.flac"}, {1, 1, "Scores/Dune/CD2/01.flac"}}, map[int64]string{}},
		{"genre folder is shared", map[int64][]string{1: {"A"}, 2: {"B"}},
			[]track{{1, 1, "Jazz/x/01.flac"}, {1, 2, "Jazz/y/01.flac"}, {2, 3, "Jazz/z/01.flac"}}, map[int64]string{}},
		{"shared with an artist that gets none", map[int64][]string{1: {"A"}},
			[]track{{1, 1, "Mix/x/01.flac"}, {1, 2, "Mix/y/01.flac"}, {9, 3, "Mix/z/01.flac"}}, map[int64]string{}},
		{"two artists with one folder name", map[int64][]string{1: {"Nirvana"}, 2: {"NIRVANA"}},
			[]track{{1, 1, "Nirvana/a/01.flac"}, {2, 2, "Nirvana/b/01.flac"}}, map[int64]string{}},
		{"loose tracks", map[int64][]string{1: {"Moby"}},
			[]track{{1, 1, "Moby/01.flac"}, {1, 2, "Moby/Play/01.flac"}}, map[int64]string{1: "Moby"}},
		{"flat layout below the root", map[int64][]string{1: {"Moby"}},
			[]track{{1, 1, "01.flac"}, {1, 2, "Play/01.flac"}, {1, 3, "18/01.flac"}}, map[int64]string{}},
		{"sort name", map[int64][]string{1: {"The Beatles", "Beatles, The"}},
			[]track{{1, 1, "Beatles, The/Help/01.flac"}}, map[int64]string{1: "Beatles, The"}},
		{"trailing dot", map[int64][]string{1: {"R.E.M."}},
			[]track{{1, 1, "R.E.M/Green/01.flac"}}, map[int64]string{1: "R.E.M"}},
		{"the folder with most tracks", map[int64][]string{1: {"Air"}},
			[]track{{1, 1, "Air/Moon/01.flac"}, {1, 1, "Air/Moon/02.flac"}, {1, 2, "Old/Air/x/01.flac"}}, map[int64]string{1: "Air"}},
		{"self-titled album", map[int64][]string{1: {"Metallica"}},
			[]track{{1, 1, "Metallica/Metallica/01.flac"}}, map[int64]string{1: "Metallica"}},
	} {
		x := newFolderIndex()
		for id, names := range c.artists {
			x.addArtist(id, names)
		}
		for _, tr := range c.tracks {
			x.addTrack(tr.artist, tr.album, tr.path)
		}
		if got := x.folders(); !maps.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFolderNames(t *testing.T) {
	names := folderNames(&artist{name: "AC/DC: Live?", catName: "The Who", sortKey: "bowie, david"}, nil)
	set := map[string]bool{}
	for _, n := range names {
		set[folderKey(n)] = true
	}
	for _, want := range []string{"ac_dc - live_", "who, the", "bowie, david", "the who"} {
		if !set[want] {
			t.Errorf("no %q in %q", want, names)
		}
	}
}
