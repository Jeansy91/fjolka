package musicbrainz

import (
	"encoding/json"
	"testing"
)

func TestVideos(t *testing.T) {
	var r Release
	err := json.Unmarshal([]byte(`{"media":[
	 {"format":"CD","track-count":3,"tracks":[{"recording":{"video":false}},{"recording":{}},{"recording":{"video":true}}]},
	 {"format":"DVD-Video","track-count":4}]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{false, false, true} {
		if got := r.Media[0].Tracks[i].Recording.Video; got != want {
			t.Errorf("track %d: video %v", i+1, got)
		}
	}
	if r.Songs() != 2 || r.Tracks() != 7 || !r.HasVideos() {
		t.Errorf("songs %d tracks %d videos %v", r.Songs(), r.Tracks(), r.HasVideos())
	}
	for name, c := range map[string]struct {
		r      Release
		songs  int
		videos bool
	}{
		"no media":    {Release{TrackCount: 5}, 5, false},
		"only videos": {Release{Media: []Medium{{Format: "DVD-Video", TrackCount: 6}}}, 6, true},
		"plain DVD":   {Release{Media: []Medium{{Format: "CD", TrackCount: 2}, {Format: "DVD", TrackCount: 3}}}, 5, false},
	} {
		if got := c.r.Songs(); got != c.songs || c.r.HasVideos() != c.videos {
			t.Errorf("%s: songs %d videos %v", name, got, c.r.HasVideos())
		}
	}
	for format, want := range map[string]bool{
		"DVD-Video": true, "dvd-video": true, "VHS": true, "VCD": true, "SVCD": true, "HD-DVD": true, "UMD": true, "Betamax": true,
		"LaserDisc": true, `LaserDisc 12"`: true, "DVD": false, "DVD-Audio": false, "Blu-ray": false, "CD": false, "": false,
	} {
		if got := (Medium{Format: format}).IsVideo(); got != want {
			t.Errorf("%q: %v", format, got)
		}
	}
}
