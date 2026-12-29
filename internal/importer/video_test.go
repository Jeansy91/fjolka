package importer

import (
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// withDVD is a release of the songs on a CD and videos on a DVD-Video.
func withDVD(id string, songs, videos []trk) *musicbrainz.Release {
	r := release(id, "OK Computer", "", songs, videos)
	r.Media[1].Format = "DVD-Video"
	return r
}

var videos = []trk{{"Paranoid Android", 390000}, {"Making Of", 900000}}

func TestEvaluateVideos(t *testing.T) {
	digital := release("dig", "OK Computer", "", append(slices.Clone(album12), trk{"Making Of", 900000}))
	digital.Media[0].Format = "Digital Media"
	digital.Media[0].Tracks[12].Recording.Video = true
	ripped := append(filesOf(album12, 1), filesOf(videos, 2)...)
	allVideo := release("av", "OK Computer", "", album12[:3])
	allVideo.Media[0].Format = "DVD-Video"
	cases := []struct {
		name                          string
		rel                           *musicbrainz.Release
		files                         []File
		tracks, pairs, missing, extra int
		auto                          bool
	}{
		{"video on a digital release", digital, filesOf(album12, 0), 12, 12, 0, 0, true},
		{"only the CD", withDVD("dvd", album12, videos), filesOf(album12, 0), 12, 12, 0, 0, true},
		{"only the CD, tagged disc 1", withDVD("dvd", album12, videos), filesOf(album12, 1), 12, 12, 0, 0, true},
		{"audio of the videos", withDVD("dvd", album12, videos), ripped, 14, 14, 0, 0, true},
		{"song missing beside videos", withDVD("dvd", album12, videos), filesOf(album12[:11], 1), 12, 11, 1, 0, false},
		{"only videos", allVideo, filesOf(album12[:2], 0), 3, 2, 1, 0, false},
		{"no files", withDVD("dvd", album12, videos), nil, 12, 0, 12, 0, false},
	}
	for _, c := range cases {
		m := Evaluate(c.files, c.rel)
		if len(m.Tracks) != c.tracks || len(m.Pairs) != c.pairs || len(m.Missing) != c.missing || len(m.Extra) != c.extra ||
			m.Auto() != c.auto || m.DiscMismatch {
			t.Errorf("%s: tracks %d pairs %d missing %v extra %v auto %v discs %v", c.name,
				len(m.Tracks), len(m.Pairs), m.Missing, m.Extra, m.Auto(), m.DiscMismatch)
		}
	}
}

// A video before the songs must neither take the file of the song with its
// title nor shift the indexes.
func TestEvaluateVideoSameTitle(t *testing.T) {
	r := release("r", "OK Computer", "", videos, album12)
	r.Media[0].Format = "DVD-Video"
	files := filesOf(album12, 0)
	files[1].Track, files[1].DurationMS = 1, 390000 // closer to the video
	m := Evaluate(files, r)
	if !m.Auto() || len(m.Tracks) != 12 {
		t.Fatalf("auto %v tracks %d missing %v extra %v", m.Auto(), len(m.Tracks), m.Missing, m.Extra)
	}
	for _, p := range m.Pairs {
		if p.File != p.Track || m.Tracks[p.Track].Video {
			t.Errorf("file %d matched to %+v", p.File, m.Tracks[p.Track])
		}
	}
}

func TestRankPrefersNoVideos(t *testing.T) {
	files := filesOf(album12, 0)
	cd := Evaluate(files, release("cd", "OK Computer", "", album12))
	dvd := Evaluate(files, withDVD("aaa", album12, videos))
	ms := []Match{dvd, cd}
	Rank(ms)
	if ms[0].Release.ID != "cd" {
		t.Errorf("best: %s, want the plain CD", ms[0].Release.ID)
	}
}

func TestRoughVideos(t *testing.T) {
	r := *withDVD("dvd", album12, videos)
	for files, want := range map[int]int{12: 0, 14: 0, 11: 1} {
		if got := Rough(r, files); got != want {
			t.Errorf("%d files: %d, want %d", files, got, want)
		}
	}
}
