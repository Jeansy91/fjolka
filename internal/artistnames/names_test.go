package artistnames

import (
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func TestClassify(t *testing.T) {
	got := map[string]string{}
	for _, n := range classify(musicbrainz.Artist{Name: "Kesha", Aliases: []musicbrainz.Alias{
		{Name: "Ke$ha", Type: "Artist name", Ended: true},
		{Name: "Kesha Rose Sebert", Type: "Legal name", Ended: true},
		{Name: "KESHA"}, // the current name in other case
		{Name: "Old Name", End: "2001"},
		{Name: "Spelling", Type: "Search hint"},
		{Name: "Twice"},
		{Name: "twice", Type: "Artist name", Ended: true},
	}}) {
		got[n.name] = n.kind
	}
	want := map[string]string{"Kesha": KindCurrent, "Ke$ha": KindFormer, "Kesha Rose Sebert": KindAlias,
		"Old Name": KindFormer, "Spelling": KindAlias, "twice": KindFormer}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
	for n, k := range want {
		if got[n] != k {
			t.Errorf("%s: %q, want %q", n, got[n], k)
		}
	}
}
