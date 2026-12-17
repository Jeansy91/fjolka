package importer

import (
	"strings"
	"testing"
)

func TestDefaultTemplate(t *testing.T) {
	tpl, err := ParseTemplate(DefaultTemplate)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		d    Data
		want string
	}{
		{"single disc", Data{AlbumArtist: "Radiohead", Album: "OK Computer", Year: 1997, Title: "Airbag", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"Radiohead/OK Computer (1997)/01 - Airbag.flac"},
		{"two discs", Data{AlbumArtist: "Radiohead", Album: "OK Computer OKNOTOK", Year: 2017, Title: "The Tourist", Track: 3, Disc: 2, Discs: 2, Ext: "mp3"},
			"Radiohead/OK Computer OKNOTOK (2017)/2-03 - The Tourist.mp3"},
		{"no year leaves no brackets", Data{AlbumArtist: "Radiohead", Album: "Mystery Tape", Title: "Intro", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"Radiohead/Mystery Tape/01 - Intro.flac"},
		{"forbidden characters", Data{AlbumArtist: "AC/DC", Album: `Who Made Who: "Best" <of>?`, Year: 1986, Title: "For Those About to Rock | Salute*", Track: 12, Disc: 1, Discs: 1, Ext: "flac"},
			"AC_DC/Who Made Who - _Best_ _of__ (1986)/12 - For Those About to Rock _ Salute_.flac"},
		{"trailing dots and spaces", Data{AlbumArtist: "Dots...", Album: "Space ", Year: 2000, Title: "End.", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"Dots/Space (2000)/01 - End.flac"},
		{"reserved windows name", Data{AlbumArtist: "CON", Album: "NUL", Year: 2000, Title: "x", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"_CON/NUL (2000)/01 - x.flac"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := tpl.Render(c.d)
			if err != nil || got != c.want {
				t.Errorf("got %q, %v\nwant %q", got, err, c.want)
			}
		})
	}
}

func TestTemplateLimits(t *testing.T) {
	tpl, _ := ParseTemplate(DefaultTemplate)
	long := strings.Repeat("ä", 200)
	got, err := tpl.Render(Data{AlbumArtist: long, Album: long, Year: 2000, Title: long, Track: 1, Disc: 1, Discs: 1, Ext: "flac"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > maxRelPath {
		t.Errorf("path is %d bytes", len(got))
	}
	for _, seg := range strings.Split(got, "/") {
		if len(seg) > 255 || !strings.HasSuffix(got, ".flac") {
			t.Errorf("segment %q (%d bytes), path %q", seg, len(seg), got)
		}
	}
	// Names are cut on character boundaries.
	if strings.ContainsRune(got, '\uFFFD') {
		t.Error("cut inside a character")
	}
}

func TestParseTemplate(t *testing.T) {
	good := []string{
		DefaultTemplate,
		"{artist}/{artist} - {title}",
		"{albumartist}/{album}/{track:02}. {title}.{ext}",
		"{albumartist}/{year} - {album}/CD{disc}/{track:003} {title}",
	}
	for _, s := range good {
		if _, err := ParseTemplate(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := []string{
		"", "   ", "/abs/{title}", "{album}/{foo}", "{album}/{title", "{album}}/{title}", "../{title}", "{album}//{title}",
		"{albumartist}/{album}/cover", "{artist} - {title}", "{title}", "{track:x}", "{title:02}", "{track:2}", "a\\b/{title}", "{album}/./{title}",
	}
	for _, s := range bad {
		if _, err := ParseTemplate(s); err == nil {
			t.Errorf("%q should be refused", s)
		}
	}
	// The extension is added when the template does not end with it.
	tpl, _ := ParseTemplate("{artist}/{artist} - {title}")
	if got, _ := tpl.Render(Data{Artist: "A", Title: "B", Ext: "ogg"}); got != "A/A - B.ogg" {
		t.Errorf("got %q", got)
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"plain":           "plain",
		"a/b\\c":          "a_b_c",
		"con":             "_con",
		"aux.txt":         "_aux.txt",
		"  spaced   out ": "spaced out",
		"...":             "",
		".hidden":         "hidden",
		"tab\there\x00":   "tabhere",
		"a:b":             "a -b",
		"e\u0301":         "\u00e9", // normalized to one character
	}
	for in, want := range cases {
		if got := SanitizeName(in, 100); got != want {
			t.Errorf("SanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}
