package importer

import (
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func single(artist, album string, tracks ...trk) *musicbrainz.Release {
	r := release("r", album, "", tracks)
	r.ArtistCredit = []musicbrainz.Credit{{Name: artist, Artist: musicbrainz.Artist{Name: artist}}}
	return r
}

func TestEvaluateSceneNames(t *testing.T) {
	blade := single("D'Angello & Francis", "Blade", trk{"Blade", 168000})
	head := []trk{{"Airbag", 284000}}
	cases := []struct {
		name  string
		files []File
		rel   *musicbrainz.Release
		auto  bool
	}{
		{"one track without tags", []File{{Rel: "D'Angello & Francis-Blade-16BIT-44-KHZ-WEB-FLAC-2024-WALKMAN.flac", DurationMS: 168000}}, blade, true},
		{"other spelling of the artists", []File{{Rel: "DAngello_and_Francis-Blade-24bit-WEB-2024.flac", DurationMS: 168000}}, blade, true},
		{"noise in the title tag", []File{{Rel: "x.flac", Title: "D'Angello x Francis - Blade [FLAC 16bit]", DurationMS: 168000}}, blade, true},
		{"scene name with group", []File{{Rel: "01-radiohead-airbag-grp.mp3", Track: 1, DurationMS: 284000}}, single("Radiohead", "Airbag", head...), true},
		{"underscores", []File{{Rel: "radiohead_-_airbag.mp3", DurationMS: 284000}}, single("Radiohead", "Airbag", head...), true},
		{"a title that is a year", []File{{Rel: "Prince - 1999 - FLAC.flac", DurationMS: 200000}}, single("Prince", "1999", trk{"1999", 200000}), true},
		{"a title that is a noise word", []File{{Rel: "Band-Web-FLAC-2020.flac", DurationMS: 200000}}, single("Band", "Web", trk{"Web", 200000}), true},
		{"a title that is a number", []File{{Rel: "Band - 24.flac", DurationMS: 200000}}, single("Band", "Other", trk{"24", 200000}), true},
		{"another single of the same length", []File{{Rel: "D'Angello & Francis-Sunrise-16BIT-WEB-FLAC-2024-WALKMAN.flac", DurationMS: 168000}}, blade, false},
		{"another single without artist in the name", []File{{Rel: "Sunrise.flac", Title: "Sunrise", DurationMS: 168000}}, blade, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if m := Evaluate(c.files, c.rel); m.Auto() != c.auto {
				t.Errorf("auto %v, want %v (confidence %.2f, pairs %+v)", m.Auto(), c.auto, m.Confidence, m.Pairs)
			}
		})
	}
}

// Cleaned names must not give a track to the wrong file.
func TestEvaluateSceneNamesKeepTracksApart(t *testing.T) {
	cases := []struct {
		name   string
		tracks []trk
		files  []string // in the order of the tracks they belong to
	}{
		{"self titled track", []trk{{"Album", 200000}, {"Second", 200000}, {"Other Song", 200000}},
			[]string{"Artist-Album-Album-GRP", "Artist-Album-Second-GRP", "Artist-Album-Other Song-GRP"}},
		{"artist, album and track alike", []trk{{"Artist", 200000}, {"Second", 200000}},
			[]string{"Artist-Artist-Artist-WEB-FLAC", "Artist-Artist-Second-WEB-FLAC"}},
		{"remix next to the original", []trk{{"Blade (X Remix)", 200000}, {"Blade", 200000}},
			[]string{"Artist-Blade (X Remix)-WEB-FLAC", "Artist-Blade-WEB-FLAC"}},
		{"remix in a scene name", []trk{{"Blade (Remix)", 200000}, {"Blade", 200000}},
			[]string{"artist-blade-remix", "artist-blade-grp"}},
		{"hyphenated title", []trk{{"Wind", 200000}, {"Wind-Up", 200000}},
			[]string{"artist-wind-grp", "artist-wind-up"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Both orders of the files: the result doesn't depend on it.
			for _, reverse := range []bool{false, true} {
				var files []File
				for _, n := range c.files {
					files = append(files, File{Rel: n + ".flac", DurationMS: 200000})
				}
				if reverse {
					slices.Reverse(files)
				}
				m := Evaluate(files, single("Artist", "Album", c.tracks...))
				for _, p := range m.Pairs {
					if got, want := files[p.File].Rel, c.files[p.Track]+".flac"; got != want {
						t.Errorf("reverse %v: track %q got %q", reverse, m.Tracks[p.Track].Title, got)
					}
				}
				if len(m.Pairs) != len(c.files) {
					t.Errorf("reverse %v: pairs %+v", reverse, m.Pairs)
				}
			}
		})
	}
}

func TestCleanTitles(t *testing.T) {
	artists := []string{nameKey("D'Angello & Francis")}
	got := cleanTitles("03_DAngello_and_Francis_-_Blade_(X_Remix)_-_44.1kHz_FLAC", artists, nameKey("Album"), nil, true)
	if !slices.Contains(got, "Blade (X Remix)") {
		t.Errorf("got %q", got)
	}
	// Without a technical word nothing is cut.
	if got := cleanTitles("Summer 1999", nil, "", nil, false); !slices.Equal(got, []string{"Summer 1999"}) {
		t.Errorf("got %q", got)
	}
}
