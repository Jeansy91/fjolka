package importer

import (
	"slices"
	"testing"
)

func TestTagPolicy(t *testing.T) {
	p := DefaultTagPolicy()
	for k, want := range map[string]bool{
		"GENRE": true, "genre": true, "REPLAYGAIN_TRACK_GAIN": true, "R128_ALBUM_GAIN": true, "LYRICS": true, "USLT": true,
		"COMPOSER": true, "MUSICBRAINZ_WORKID": true, "LABEL": true,
		"COMMENT": false, "COMMENT:ITUNNORM": false, "ENCODER": false, "ENCODED_BY": false, "WWW": false, "WWWAUDIOFILE": false,
		"URL": false, "DESCRIPTION": false, "ITUNSMPB": false, "ORGANIZATION": false, "SOMETHINGUNKNOWN": false,
	} {
		if got := p.Keeps(k); got != want {
			t.Errorf("Keeps(%s) = %v, want %v", k, got, want)
		}
	}
	if !(TagPolicy{}).Keeps("ANYTHING") || (TagPolicy{Remove: []string{"X*"}}).Keeps("xyz") {
		t.Error("empty or remove-only policy")
	}
}

func TestPlanTags(t *testing.T) {
	existing := map[string][]string{
		"title": {"Old"}, "ARTIST": {"A", "A"}, "GENRE": {"Rock", "Metal", "Rock"}, "COMMENT": {"spam"},
		"REPLAYGAIN_TRACK_GAIN": {"-3 dB"}, "MUSICBRAINZ_ALBUMID": {"stale"}, "DATE": {"1999"}, "LYRICS": {"la"},
	}
	want := map[string][]string{"TITLE": {"New"}, "ARTIST": {"A"}}
	c := PlanTags(existing, want, DefaultTagPolicy())
	if !slices.Equal(c.Result["TITLE"], []string{"New"}) || !slices.Equal(c.Result["ARTIST"], []string{"A"}) {
		t.Errorf("release tags: %v", c.Result)
	}
	if !slices.Equal(c.Result["GENRE"], []string{"Rock", "Metal"}) {
		t.Errorf("multi-valued genre: %v", c.Result["GENRE"])
	}
	for _, k := range []string{"COMMENT", "MUSICBRAINZ_ALBUMID", "DATE"} {
		if _, ok := c.Result[k]; ok {
			t.Errorf("%s was kept", k)
		}
	}
	if len(c.Result["REPLAYGAIN_TRACK_GAIN"]) != 1 || len(c.Result["LYRICS"]) != 1 {
		t.Error("replay gain or lyrics lost")
	}
	if !slices.Equal(c.Removed, []string{"COMMENT", "DATE", "MUSICBRAINZ_ALBUMID"}) {
		t.Errorf("removed = %v", c.Removed)
	}
	if !slices.Equal(c.Changed, []string{"ARTIST", "TITLE"}) {
		t.Errorf("changed = %v", c.Changed)
	}
	if c.Empty() || SameTags(existing, c) {
		t.Error("a changing plan is empty")
	}
	again := PlanTags(c.Result, want, DefaultTagPolicy())
	if !again.Empty() || !SameTags(c.Result, again) {
		t.Errorf("a clean file is planned to change: %+v", again)
	}
}

func TestPlanCleanup(t *testing.T) {
	existing := map[string][]string{"TITLE": {"T"}, "MUSICBRAINZ_ALBUMID": {"id"}, "COMMENT": {"x"}, "ALBUM": {"A", "A"}}
	c := PlanCleanup(existing, DefaultTagPolicy())
	if c.Result["TITLE"][0] != "T" || c.Result["MUSICBRAINZ_ALBUMID"][0] != "id" || len(c.Result["ALBUM"]) != 1 {
		t.Errorf("cleanup changed the release data: %v", c.Result)
	}
	if _, ok := c.Result["COMMENT"]; ok || !slices.Equal(c.Removed, []string{"COMMENT"}) {
		t.Errorf("junk kept: %v %v", c.Result, c.Removed)
	}
}

func TestPlanRename(t *testing.T) {
	tpl, err := ParseTemplate(DefaultTemplate)
	if err != nil {
		t.Fatal(err)
	}
	rel := release("rel-1", "OK Computer", "1997", album12[:2])
	d := TrackData(rel, Tracks(rel)[1], ".flac")
	p, err := PlanRename(tpl, "/lib", "/lib/old/x.flac", d)
	if err != nil {
		t.Fatal(err)
	}
	if p.To != "/lib/Radiohead/OK Computer (1997)/02 - Paranoid Android.flac" || !p.Moves() {
		t.Errorf("plan = %+v", p)
	}
	if q, _ := PlanRename(tpl, "/lib", p.To, d); q.Moves() {
		t.Error("a file in place moves")
	}
	if _, err := ParseTemplate("../{title}.{ext}"); err == nil {
		t.Error("template leaving the library accepted")
	}
}
