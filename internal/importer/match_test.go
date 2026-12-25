package importer

import (
	"fmt"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

type trk struct {
	title string
	ms    int
}

func release(id, title, disamb string, media ...[]trk) *musicbrainz.Release {
	r := &musicbrainz.Release{
		ID: id, Title: title, Disambiguation: disamb, Status: "Official", Date: "1997-05-21", Country: "XW",
		ArtistCredit: []musicbrainz.Credit{{Name: "Radiohead", Artist: musicbrainz.Artist{ID: "a74b1b7f-71a5-4011-9441-d0b5e4122711", Name: "Radiohead", SortName: "Radiohead"}}},
		ReleaseGroup: musicbrainz.ReleaseGroup{ID: "b1392450-e666-3926-a536-22c65f834433", FirstReleaseDate: "1997-05-21"},
	}
	for i, m := range media {
		med := musicbrainz.Medium{Position: i + 1, Format: "CD", TrackCount: len(m)}
		for j, t := range m {
			med.Tracks = append(med.Tracks, musicbrainz.Track{
				ID: fmt.Sprintf("%s-t%d-%d", id, i+1, j+1), Position: j + 1, Title: t.title, Length: t.ms,
				Recording: musicbrainz.Recording{ID: fmt.Sprintf("rec-%d-%d", i+1, j+1), Title: t.title},
			})
		}
		r.Media = append(r.Media, med)
	}
	return r
}

var album12 = []trk{
	{"Airbag", 284000}, {"Paranoid Android", 383000}, {"Subterranean Homesick Alien", 267000}, {"Exit Music (For a Film)", 264000},
	{"Let Down", 299000}, {"Karma Police", 261000}, {"Fitter Happier", 117000}, {"Electioneering", 230000},
	{"Climbing Up the Walls", 285000}, {"No Surprises", 229000}, {"Lucky", 259000}, {"The Tourist", 324000},
}

// filesOf makes files for tracks, tagged like a normal rip.
func filesOf(ts []trk, disc int) []File {
	var out []File
	for i, t := range ts {
		out = append(out, File{
			Rel: fmt.Sprintf("%02d - %s.flac", i+1, t.title), Ext: ".flac", Title: t.title, Track: i + 1, Disc: disc, DurationMS: t.ms + 300,
		})
	}
	return out
}

func TestEvaluatePerfect(t *testing.T) {
	m := Evaluate(filesOf(album12, 0), release("r1", "OK Computer", "", album12))
	if !m.Auto() || m.Confidence < 0.95 || len(m.Pairs) != 12 {
		t.Fatalf("perfect: auto %v confidence %.2f pairs %d missing %v extra %v", m.Auto(), m.Confidence, len(m.Pairs), m.Missing, m.Extra)
	}
}

func TestEvaluateTable(t *testing.T) {
	deluxe := append(append([]trk{}, album12...), trk{"Polyethylene (Parts 1 & 2)", 254000}, trk{"Pearly*", 213000})
	multi := [][]trk{album12[:6], album12[6:]}
	cases := []struct {
		name     string
		files    []File
		rel      *musicbrainz.Release
		auto     bool
		missing  int
		extra    int
		mismatch bool
	}{
		{name: "same album", files: filesOf(album12, 0), rel: release("a", "OK Computer", "", album12), auto: true},
		{name: "files lack the last track", files: filesOf(album12[:11], 0), rel: release("a", "OK Computer", "", album12), missing: 1},
		{name: "bonus tracks the release does not list", files: filesOf(deluxe, 0), rel: release("a", "OK Computer", "", album12), extra: 2},
		{name: "deluxe edition fits the bonus tracks", files: filesOf(deluxe, 0), rel: release("a", "OK Computer", "Deluxe", deluxe), auto: true},
		{name: "two discs", files: append(filesOf(multi[0], 1), filesOf(multi[1], 2)...), rel: release("a", "OK Computer", "", multi[0], multi[1]), auto: true},
		{name: "two discs against a one disc release", files: append(filesOf(multi[0], 1), filesOf(multi[1], 2)...), rel: release("a", "OK Computer", "", album12), auto: false, mismatch: true},
		{name: "another album", files: filesOf([]trk{{"Foo", 100000}, {"Bar", 200000}, {"Baz", 300000}}, 0), rel: release("a", "OK Computer", "", album12), missing: 12, extra: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := Evaluate(c.files, c.rel)
			if m.Auto() != c.auto || len(m.Missing) != c.missing || len(m.Extra) != c.extra || m.DiscMismatch != c.mismatch {
				t.Errorf("auto %v (want %v) missing %d (want %d) extra %d (want %d) mismatch %v confidence %.2f", m.Auto(), c.auto, len(m.Missing), c.missing, len(m.Extra), c.extra, m.DiscMismatch, m.Confidence)
			}
		})
	}
}

func TestEvaluateWithoutTags(t *testing.T) {
	files := filesOf(album12, 0)
	for i := range files {
		files[i].Title, files[i].Track = "", 0 // only the file name tells
		files[i].DurationMS = 0
	}
	m := Evaluate(files, release("a", "OK Computer", "", album12))
	if !m.Auto() {
		t.Errorf("file names alone: confidence %.2f missing %v extra %v", m.Confidence, m.Missing, m.Extra)
	}
}

func TestEvaluateWrongDurations(t *testing.T) {
	files := filesOf(album12, 0)
	for i := range files {
		files[i].DurationMS *= 2 // a different, longer version
	}
	m := Evaluate(files, release("a", "OK Computer", "", album12))
	if m.Auto() {
		t.Errorf("durations twice as long still matched with %.2f", m.Confidence)
	}
}

func TestEvaluateShuffledTrackNumbers(t *testing.T) {
	// The numbers in the tags are wrong, but titles and lengths agree.
	files := filesOf(album12, 0)
	for i := range files {
		files[i].Track = 12 - i
	}
	m := Evaluate(files, release("a", "OK Computer", "", album12))
	if len(m.Pairs) != 12 || m.Confidence < 0.75 {
		t.Errorf("pairs %d confidence %.2f", len(m.Pairs), m.Confidence)
	}
	for _, p := range m.Pairs {
		if p.File != p.Track {
			t.Fatalf("file %d matched to track %d", p.File, p.Track)
		}
	}
}

func TestRankPrefersRightEditionAndExplicitOnTies(t *testing.T) {
	deluxe := append(append([]trk{}, album12...), trk{"Polyethylene (Parts 1 & 2)", 254000})
	files := filesOf(album12, 0)
	std := Evaluate(files, release("std", "OK Computer", "", album12))
	dlx := Evaluate(files, release("dlx", "OK Computer", "Deluxe", deluxe))
	explicit := Evaluate(files, release("exp", "OK Computer", "explicit", album12))
	clean := Evaluate(files, release("cln", "OK Computer", "clean", album12))
	ms := []Match{dlx, explicit, std, clean}
	Rank(ms)
	if got := ms[0].Release.ID; got != "exp" {
		t.Errorf("best: %s, want the explicit edition when everything else is equal", got)
	}
	if got := ms[len(ms)-2].Release.ID; got != "cln" {
		t.Errorf("second to last: %s, want the clean edition behind the unmarked one", got)
	}
	if got := ms[len(ms)-1].Release.ID; got != "dlx" {
		t.Errorf("worst: %s, want the deluxe edition that misses a track", got)
	}
	// A release the files are tagged with wins the tie.
	for i := range files {
		files[i].AlbumMBID = "exp"
	}
	ms = []Match{Evaluate(files, release("cln", "OK Computer", "clean", album12)), Evaluate(files, release("exp", "OK Computer", "explicit", album12))}
	Rank(ms)
	if ms[0].Release.ID != "exp" {
		t.Errorf("tagged release should win, got %s", ms[0].Release.ID)
	}
}

func TestDurationScore(t *testing.T) {
	cases := []struct {
		file, track int
		min, max    float64
	}{
		{284000, 284000, 1, 1},
		{286000, 284000, 1, 1},
		{289000, 284000, 0.7, 0.9}, // 5 s off
		{300000, 284000, 0.01, 0.5},
		{400000, 284000, 0, 0},
		{0, 284000, -1, -1},
	}
	for _, c := range cases {
		if got := durationScore(c.file, c.track); got < c.min || got > c.max {
			t.Errorf("durationScore(%d, %d) = %.2f, want %.2f..%.2f", c.file, c.track, got, c.min, c.max)
		}
	}
}

func TestTitleScore(t *testing.T) {
	cases := []struct {
		a, b string
		min  float64
	}{
		{"Airbag", "airbag", 1},
		{"Exit Music (For a Film)", "Exit Music", 0.85},
		{"Björk", "Bjork", 1},
		{"Paranoid Android", "Paranoid Androïd (Remastered)", 0.85},
	}
	for _, c := range cases {
		if got := titleScore(c.a, c.b); got < c.min {
			t.Errorf("titleScore(%q, %q) = %.2f, want >= %.2f", c.a, c.b, got, c.min)
		}
	}
	if got := titleScore("Airbag", "Karma Police"); got > 0.3 {
		t.Errorf("different titles score %.2f", got)
	}
}

func TestNaturalOrder(t *testing.T) {
	got := []string{"CD2/10 x.flac", "CD2/2 y.flac", "CD1/01.flac"}
	for i := 0; i < len(got); i++ {
		for j := i + 1; j < len(got); j++ {
			if naturalLess(got[j], got[i]) {
				got[i], got[j] = got[j], got[i]
			}
		}
	}
	if got[0] != "CD1/01.flac" || got[1] != "CD2/2 y.flac" || got[2] != "CD2/10 x.flac" {
		t.Errorf("order: %v", got)
	}
}

func TestTitleScoreSpelledUmlauts(t *testing.T) {
	for _, c := range [][2]string{{"Claudia hat 'nen Schaeferhund", "Claudia hat 'nen Schäferhund"}, {"Zu spaet", "Zu spät"}} {
		if got := titleScore(c[0], c[1]); got != 1 {
			t.Errorf("%q and %q: %v", c[0], c[1], got)
		}
	}
}
