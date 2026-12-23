package importer

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/testaudio"
)

func TestOriginalYearName(t *testing.T) {
	rel := release("rel-1", "OK Computer", "", album12[:2])
	rel.Date = "2016-06-24" // a reissue of 1997
	tpl, err := ParseTemplate(DefaultTemplate)
	if err != nil {
		t.Fatal(err)
	}
	d := TrackData(rel, Tracks(rel)[0], ".flac")
	if got, _ := tpl.Render(d); got != "Radiohead/OK Computer (1997)/01 Airbag.flac" {
		t.Errorf("reissue: %q", got)
	}
	rel.ReleaseGroup.FirstReleaseDate = ""
	if got, _ := tpl.Render(TrackData(rel, Tracks(rel)[0], ".flac")); got != "Radiohead/OK Computer (2016)/01 Airbag.flac" {
		t.Errorf("fallback to the release year: %q", got)
	}
	both, err := ParseTemplate("{albumartist}/{album} [{year}]/{original_year:04} {title} {bitdepth}-{samplerate}.{ext}")
	if err != nil {
		t.Fatal(err)
	}
	d.BitDepth, d.SampleRate = 24, 96000
	if got, _ := both.Render(d); got != "Radiohead/OK Computer [2016]/1997 Airbag 24-96.flac" {
		t.Errorf("all placeholders: %q", got)
	}
	d.BitDepth, d.SampleRate = 0, 44100
	paren, _ := ParseTemplate("a/{title} ({bitdepth}) {samplerate}")
	if got, _ := paren.Render(d); got != "a/Airbag 44.1.flac" {
		t.Errorf("unknown bit depth: %q", got)
	}
}

func TestStreamValuesOnlyInFileNames(t *testing.T) {
	for _, src := range []string{
		"{albumartist}/{album} {bitdepth}/{title}", "{albumartist}/{samplerate}/{title}", "{bitdepth}/x/{track} {title}", "{albumartist}/{album} ({samplerate} kHz)/{title}",
	} {
		_, err := ParseTemplate(src)
		var bad ErrTemplate
		if !errors.As(err, &bad) || !strings.Contains(err.Error(), "file name") {
			t.Errorf("%s: %v", src, err)
		}
	}
	if _, err := ParseTemplate("{albumartist}/{title} {bitdepth} {samplerate}"); err != nil {
		t.Error(err)
	}
}

func fullRelease() *musicbrainz.Release {
	rel := release("rel-1", "OK Computer", "", album12[:2])
	rel.Date = "2016-06-24"
	rel.Barcode = "0634904086824"
	rel.LabelInfo = []musicbrainz.LabelInfo{
		{CatalogNumber: "XLCD868", Label: &musicbrainz.Label{Name: "XL Recordings"}},
		{CatalogNumber: "[none]", Label: &musicbrainz.Label{Name: "[no label]"}},
	}
	rel.Media[0].Title = "Remastered"
	rel.Media[0].Tracks[0].Recording.ISRCs = musicbrainz.ISRCs{"GBAYE9700001", "GBAYE9700002"}
	rel.ReleaseGroup.PrimaryType = "Album"
	rel.ReleaseGroup.SecondaryTypes = []string{"Compilation", "Live"}
	return rel
}

func TestReleaseTagsRoundTrip(t *testing.T) {
	rel := fullRelease()
	want := ReleaseTags(rel, Tracks(rel)[0])
	expect := map[string][]string{
		"ORIGINALYEAR": {"1997"}, "DISCSUBTITLE": {"Remastered"}, "LABEL": {"XL Recordings"}, "CATALOGNUMBER": {"XLCD868"},
		"BARCODE": {"0634904086824"}, "ISRC": {"GBAYE9700001", "GBAYE9700002"}, "RELEASETYPE": {"album", "compilation", "live"},
	}
	for k, v := range expect {
		if !slices.Equal(want[k], v) {
			t.Errorf("%s = %v, want %v", k, want[k], v)
		}
	}
	for _, ext := range []string{".flac", ".mp3", ".m4a"} {
		p := filepath.Join(t.TempDir(), "a"+ext)
		testaudio.Write(t, p, nil)
		if err := WriteTags(p, want); err != nil {
			t.Fatal(ext, err)
		}
		got := tagsOf(t, p)
		for k, v := range want {
			if !slices.Equal(got[k], v) {
				t.Errorf("%s: %s = %v, want %v", ext, k, got[k], v)
			}
		}
	}
	// Without a value at MusicBrainz the file keeps its own.
	bare := release("rel-1", "OK Computer", "", album12[:2])
	bare.ReleaseGroup.FirstReleaseDate = ""
	own := map[string][]string{"LABEL": {"Mine"}, "ORIGINALYEAR": {"1990"}, "BARCODE": {"1"}}
	c := BuildTags(own, bare, Tracks(bare)[0], DefaultTagPolicy())
	for k, v := range own {
		if !slices.Equal(c.Result[k], v) {
			t.Errorf("%s = %v, want %v", k, c.Result[k], v)
		}
	}
}

func TestAliases(t *testing.T) {
	existing := map[string][]string{
		"TITLE": {"x"}, "ORIG YEAR": {"1997"}, "ORIGINAL RELEASE DATE": {"1997-05-21"}, "DISK": {"2/3"}, "DISC": {"2/3"},
		"SAMPLINGRATE": {"44100"}, "BITS PER SAMPLE": {"16"},
	}
	c := PlanCleanup(existing, DefaultTagPolicy())
	for k, v := range map[string]string{"ORIGINALYEAR": "1997", "ORIGINALDATE": "1997-05-21", "DISCNUMBER": "2", "DISCTOTAL": "3"} {
		if !slices.Equal(c.Result[k], []string{v}) || !slices.Contains(c.Changed, k) {
			t.Errorf("%s: %v %v", k, c.Result[k], c.Changed)
		}
	}
	for _, k := range []string{"ORIG YEAR", "ORIGINAL RELEASE DATE", "DISK", "DISC", "SAMPLINGRATE", "BITS PER SAMPLE"} {
		if _, ok := c.Result[k]; ok || !slices.Contains(c.Removed, k) {
			t.Errorf("%s not removed: %v", k, c.Removed)
		}
	}
	// The standard tag wins; the alias goes.
	c = PlanCleanup(map[string][]string{"ORIGINALYEAR": {"1990"}, "ORIGYEAR": {"1997"}, "DISCNUMBER": {"1"}, "DISKNUMBER": {"4/5"}}, DefaultTagPolicy())
	if c.Result["ORIGINALYEAR"][0] != "1990" || c.Result["DISCNUMBER"][0] != "1" || c.Result["DISCTOTAL"] != nil || len(c.Changed) != 0 || !slices.Equal(c.Removed, []string{"DISKNUMBER", "ORIGYEAR"}) {
		t.Errorf("standard wins: %v %v %v", c.Result, c.Removed, c.Changed)
	}
	// A value that says nothing is an ordinary tag, here kept.
	c = PlanCleanup(map[string][]string{"DISC": {"Bonus"}}, TagPolicy{})
	if c.Result["DISC"] == nil || c.Result["DISCNUMBER"] != nil || len(c.Removed) != 0 {
		t.Errorf("no number: %v %v", c.Result, c.Removed)
	}
	// Containers leave the spellings alone.
	c = PlanCleanup(map[string][]string{"ORIGYEAR": {"1997"}}, TagPolicy{KeepAliases: true})
	if c.Result["ORIGYEAR"] == nil || len(c.Removed)+len(c.Changed) != 0 {
		t.Errorf("keep aliases: %+v", c)
	}
	// In an import the release wins; what it lacks is carried over.
	rel := release("rel-1", "OK Computer", "", album12[:2])
	have := map[string][]string{"ORIGINALYEAR": nil, "ORIGYEAR": {"1980"}, "TOTALDISKS": {"9"}}
	delete(have, "ORIGINALYEAR")
	c = BuildTags(have, rel, Tracks(rel)[0], DefaultTagPolicy())
	if c.Result["ORIGINALYEAR"][0] != "1997" || c.Result["DISCTOTAL"][0] != "1" || c.Result["ORIGYEAR"] != nil {
		t.Errorf("release wins: %v", c.Result)
	}
	rel.ReleaseGroup.FirstReleaseDate = ""
	c = BuildTags(have, rel, Tracks(rel)[0], DefaultTagPolicy())
	if c.Result["ORIGINALYEAR"][0] != "1980" || !slices.Contains(c.Changed, "ORIGINALYEAR") {
		t.Errorf("carried: %v %v", c.Result, c.Changed)
	}
}

func TestPlanFill(t *testing.T) {
	cases := []struct {
		name  string
		have  map[string][]string
		album string
		added map[string]string
		gone  []string
	}{
		{"nothing known", map[string][]string{"TITLE": {"x"}}, "", nil, nil},
		{"from the album", map[string][]string{}, "1997-05-21", map[string]string{"ORIGINALDATE": "1997-05-21", "ORIGINALYEAR": "1997"}, nil},
		{"year from the date", map[string][]string{"ORIGINALDATE": {"1996-02"}}, "1997", map[string]string{"ORIGINALYEAR": "1996"}, nil},
		{"date never contradicts the year", map[string][]string{"ORIGINALYEAR": {"1995"}}, "1997-05", map[string]string{"ORIGINALDATE": "1995"}, nil},
		{"precise date for the same year", map[string][]string{"ORIGINALYEAR": {"1997"}}, "1997-05", map[string]string{"ORIGINALDATE": "1997-05"}, nil},
		{"aliases", map[string][]string{"ORIG_YEAR": {"1997"}, "DISC": {"1"}, "COMMENT": {"c"}}, "",
			map[string]string{"ORIGINALDATE": "1997", "ORIGINALYEAR": "1997", "DISCNUMBER": "1"}, []string{"DISC", "ORIG_YEAR"}},
		{"alias beside its standard stays", map[string][]string{"ORIGINALYEAR": {"1997"}, "ORIGINALDATE": {"1997"}, "ORIGYEAR": {"1980"}}, "1970", nil, nil},
	}
	for _, c := range cases {
		got := PlanFill(c.have, c.album)
		added := map[string]string{}
		for _, k := range got.Changed {
			added[k] = got.Result[k][0]
		}
		if !maps.Equal(added, c.added) && len(added)+len(c.added) > 0 {
			t.Errorf("%s: added %v, want %v", c.name, added, c.added)
		}
		if !slices.Equal(got.Removed, c.gone) {
			t.Errorf("%s: removed %v, want %v", c.name, got.Removed, c.gone)
		}
		for k, v := range c.have {
			if !slices.Contains(c.gone, k) && !slices.Equal(got.Result[k], v) {
				t.Errorf("%s: %s changed to %v", c.name, k, got.Result[k])
			}
		}
	}
	if d := OriginalDateOf(map[string][]string{"originaldate": {"junk"}, "Original Year": {"1987"}}); d != "1987" {
		t.Errorf("OriginalDateOf = %q", d)
	}
}
