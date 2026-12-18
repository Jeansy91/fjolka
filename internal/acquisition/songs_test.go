package acquisition

import (
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func relOf(id, status, date, rgID, primary string, secondary ...string) musicbrainz.Release {
	return musicbrainz.Release{ID: id, Status: status, Date: date,
		ReleaseGroup: musicbrainz.ReleaseGroup{ID: rgID, Title: rgID, PrimaryType: primary, SecondaryTypes: secondary}}
}

func relDis(r musicbrainz.Release, d string) musicbrainz.Release {
	r.Disambiguation = d
	return r
}

func TestPickRelease(t *testing.T) {
	tests := []struct {
		name string
		rels []musicbrainz.Release
		want string // release ID, "" for none
	}{
		{"none", nil, ""},
		{"no group", []musicbrainz.Release{{ID: "a"}}, ""},
		{"earliest official album", []musicbrainz.Release{
			relOf("late", "Official", "1997-06-16", "g1", "Album"),
			relOf("early", "Official", "1997-05-21", "g1", "Album"),
			relOf("none", "Official", "", "g1", "Album")}, "early"},
		{"compilation and live lose against a later album", []musicbrainz.Release{
			relOf("comp", "Official", "1990", "g2", "Album", "Compilation"),
			relOf("live", "Official", "1991", "g3", "Album", "Live"),
			relOf("album", "Official", "1999", "g1", "Album")}, "album"},
		{"album beats earlier single", []musicbrainz.Release{
			relOf("single", "Official", "1992", "g2", "Single"),
			relOf("album", "Official", "1993", "g1", "Album")}, "album"},
		{"single or EP before unofficial album", []musicbrainz.Release{
			relOf("boot", "Bootleg", "1990", "g2", "Album"),
			relOf("ep", "Official", "1995", "g3", "EP")}, "ep"},
		{"explicit before earlier clean", []musicbrainz.Release{
			relDis(relOf("clean", "Official", "1997-05-21", "g1", "Album"), "clean"),
			relDis(relOf("expl", "Official", "1997-06-16", "g1", "Album"), "explicit"),
			relOf("plain", "Official", "1997-05-01", "g1", "Album")}, "expl"},
		{"unmarked before earlier clean", []musicbrainz.Release{
			relDis(relOf("clean", "Official", "1997-05-21", "g1", "Album"), "edited"),
			relOf("plain", "Official", "1997-06-01", "g1", "Album")}, "plain"},
		{"tier still wins over explicit", []musicbrainz.Release{
			relDis(relOf("expl-single", "Official", "1997", "g2", "Single"), "explicit"),
			relOf("album", "Official", "1998", "g1", "Album")}, "album"},
		{"only compilations: first", []musicbrainz.Release{
			relOf("c1", "Official", "2000", "g2", "Album", "Compilation"),
			relOf("c2", "Official", "", "g3", "Album", "Compilation")}, "c1"},
	}
	for _, tc := range tests {
		got, ok := pickRelease(tc.rels)
		if (tc.want == "") == ok || got.ID != tc.want {
			t.Errorf("%s: got %q %v, want %q", tc.name, got.ID, ok, tc.want)
		}
	}
}

func TestDedupeSongs(t *testing.T) {
	cr := []musicbrainz.Credit{{Name: "Radiohead", Artist: musicbrainz.Artist{ID: "A1", Name: "Radiohead"}}}
	other := []musicbrainz.Credit{{Name: "Muse", Artist: musicbrainz.Artist{ID: "A2", Name: "Muse"}}}
	rel := []musicbrainz.Release{relOf("r", "Official", "1997", "G1", "Album")}
	recs := []musicbrainz.Recording{
		{ID: "R1", Title: "Karma Police", Score: 90, ArtistCredit: cr},
		{ID: "R2", Title: "karma police", Score: 100, ArtistCredit: cr, Releases: rel},
		{ID: "R3", Title: "Creep", Score: 80, ArtistCredit: cr},
		{ID: "R4", Title: "Creep", Score: 80, ArtistCredit: cr, Releases: rel},
		{ID: "R5", Title: "Creep", Score: 80, ArtistCredit: other},
	}
	got := dedupeSongs(recs)
	if len(got) != 3 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[0].MBID != "r2" || got[1].MBID != "r4" || got[2].MBID != "r5" {
		t.Errorf("ids: %s %s %s", got[0].MBID, got[1].MBID, got[2].MBID)
	}
	if got[0].Album == nil || got[0].Album.MBID != "g1" || got[0].Album.Artist != "Radiohead" || got[0].ArtistMBID == nil || *got[0].ArtistMBID != "a1" {
		t.Errorf("first: %+v", got[0])
	}
}

func TestOnImportedHook(t *testing.T) {
	s := &Service{}
	s.notifyImported() // no hook: nothing happens
	n := 0
	s.SetOnImported(func() { n++ })
	s.notifyImported()
	s.notifyImported()
	if n != 2 {
		t.Errorf("hook called %d times", n)
	}
}
