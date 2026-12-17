package importer

import (
	"slices"
	"testing"
)

func TestTagPolicy(t *testing.T) {
	p := DefaultTagPolicy()
	for k, want := range map[string]bool{
		"GENRE": true, "genre": true, "REPLAYGAIN_TRACK_GAIN": true, "R128_ALBUM_GAIN": true,
		"COMPOSER": true, "MUSICBRAINZ_WORKID": true, "LABEL": true, "ORGANIZATION": true, "PUBLISHER": true, "ISRC": true, "CATALOGNUMBER": true,
		"BARCODE": true, "ACOUSTID_ID": true, "RELEASETYPE": true, "ALBUMARTISTSORT": true, "METADATA_BLOCK_PICTURE": true,
		"LYRICS": false, "USLT": false, "UNSYNCEDLYRICS": false, "lyrics:eng": false,
		"COMMENT": false, "COMMENT:ITUNNORM": false, "ENCODER": false, "ENCODED_BY": false, "WWW": false, "WWWAUDIOFILE": false,
		"URL": false, "DESCRIPTION": false, "ITUNSMPB": false, "SOMETHINGUNKNOWN": false,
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
	if len(c.Result["REPLAYGAIN_TRACK_GAIN"]) != 1 || len(c.Result["LYRICS"]) != 0 {
		t.Error("replay gain lost or lyrics kept")
	}
	if !slices.Equal(c.Removed, []string{"COMMENT", "DATE", "LYRICS", "MUSICBRAINZ_ALBUMID"}) {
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
	if p.To != "/lib/Radiohead/OK Computer (1997)/02 Paranoid Android.flac" || !p.Moves() {
		t.Errorf("plan = %+v", p)
	}
	if q, _ := PlanRename(tpl, "/lib", p.To, d); q.Moves() {
		t.Error("a file in place moves")
	}
	if _, err := ParseTemplate("../{title}.{ext}"); err == nil {
		t.Error("template leaving the library accepted")
	}
}

// The owner's Picard "Delete Comments" script: every tag it deletes is in the defaults.
func TestDefaultRemoveCoversPicardList(t *testing.T) {
	p := DefaultTagPolicy()
	for _, k := range []string{
		"ACCURATE RIP+CRC+PEAK", "ACCURATERIPCOUNT", "ACCURATERIPCOUNTALLOFFSETS", "AccurateRipCRC", "ACCURATERIPDISCID", "ACCURATERIPID", "ACCURATERIPTOTAL",
		"AUCDTECT -V -M0", "CodingHistory", "coding_history", "DYNAMIC RANGE", "EAC LOGFILE", "encoder", "ENCODER", "Encoder", "ENCODINGTIME", "encodersettings",
		"encodedby", "encoded_by", "comment", "comment:deu", "comment:ENG", "comment:spa", "comment:XXX", "comment:ENG:TOTALDISCS", "comment:ENG:TRACKTOTAL", "COMM",
		"compatible_brands", "major_brand", "minor_version", "moovPosition", "LOCATION", "LOG", "LOSSLESSBEST RELEASES", "lyrics", "MP3GAIN_MINMAX", "MP3GAIN_UNDO",
		"MQAENCODER", "originator_reference", "RELEASER", "RIP DATE", "Rip Date", "Ripping tool", "RIPPING TOOL", "SOURCE", "TELEGRAM", "time_reference", "TRKLST",
		"WWWPUBLISHER", "website", "©too",
	} {
		if p.Keeps(k) {
			t.Errorf("%q is kept", k)
		}
	}
}

// Whatever an admin puts into the list, MusicBrainz, ReplayGain, credits and the
// like stay; "unknown" removal doesn't touch them either.
func TestProtectedTagsNeverRemoved(t *testing.T) {
	p := TagPolicy{Remove: []string{"MUSICBRAINZ_*", "REPLAYGAIN_*", "ISRC", "LABEL*", "COMPOSER", "GENRE", "ACOUSTID_*", "R128_*"}, RemoveUnknown: true}
	for _, k := range []string{
		"MUSICBRAINZ_TRACKID", "musicbrainz_albumartistid", "MUSICBRAINZ_ALBUMTYPE", "REPLAYGAIN_ALBUM_PEAK", "R128_TRACK_GAIN", "ACOUSTID_FINGERPRINT", "ISRC", "TCMP",
		"LABEL", "CATALOGNUMBER", "BARCODE", "ASIN", "COMPOSER", "ARRANGER", "PERFORMER:guitar", "TITLESORT", "ALBUMARTISTSORT", "GENRE", "RELEASETYPE",
	} {
		if !p.Keeps(k) {
			t.Errorf("%s was removed", k)
		}
	}
	if p.Keeps("SOMETHINGELSE") {
		t.Error("RemoveUnknown ignored")
	}
	// Without it unknown tags stay and only the list acts.
	q := TagPolicy{Remove: DefaultRemove()}
	if !q.Keeps("SOMETHINGELSE") || q.Keeps("COMMENT") {
		t.Error("RemoveUnknown off")
	}
	// Matching is case-insensitive and understands prefixes.
	if q.Keeps("accuraterip*x") || q.Keeps("Comment:Eng") {
		t.Error("prefix or case not matched")
	}
}

func TestValidRemoveEntry(t *testing.T) {
	for _, ok := range []string{"COMMENT", "comment:*", "ACCURATERIP*", "RIP DATE", "©too"} {
		if why := ValidRemoveEntry(ok); why != "" {
			t.Errorf("%q refused: %s", ok, why)
		}
	}
	for _, bad := range []string{"", " X", "*", "A*B", "MUSICBRAINZ_TRACKID", "ISRC", "a=b", "x\ny"} {
		if ValidRemoveEntry(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}
