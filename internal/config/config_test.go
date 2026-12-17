package config

import "testing"

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"1024": 1024, "500M": 500 << 20, "2G": 2 << 30, "2gb": 2 << 30, "1 T": 1 << 40, "0": 0} {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "G", "-1", "abc"} {
		if _, err := parseSize(in); err == nil {
			t.Errorf("parseSize(%q) should fail", in)
		}
	}
}

func TestMetadataSettings(t *testing.T) {
	c, err := Load()
	if err != nil || !c.MetadataOnline || c.MusicBrainzURL != "https://musicbrainz.org" || c.MusicBrainzRate != 1 {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	if c.FanartKey != "" || c.CoverArtURL != "https://coverartarchive.org" {
		t.Errorf("artwork defaults: %+v", c)
	}
	t.Setenv("FJOLKA_FANARTTV_KEY", "k")
	t.Setenv("FJOLKA_METADATA_ONLINE", "false")
	t.Setenv("FJOLKA_MUSICBRAINZ_URL", "http://mirror:5000")
	t.Setenv("FJOLKA_MUSICBRAINZ_RATE", "0")
	c, err = Load()
	if err != nil || c.MetadataOnline || c.MusicBrainzURL != "http://mirror:5000" || c.MusicBrainzRate != 0 || c.FanartKey != "k" {
		t.Fatalf("custom: %+v, %v", c, err)
	}
	t.Setenv("FJOLKA_MUSICBRAINZ_RATE", "-1")
	if _, err := Load(); err == nil {
		t.Error("negative rate accepted")
	}
}
