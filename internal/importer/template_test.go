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
		// The examples of the owner's Picard script "Komplette Alben".
		{"single disc", Data{AlbumArtist: "Radiohead", Album: "OK Computer", Year: 1997, Title: "Titel", Track: 3, Disc: 1, Discs: 1, Ext: "flac"},
			"Radiohead/OK Computer (1997)/03 Titel.flac"},
		{"two discs", Data{AlbumArtist: "Radiohead", Album: "OK Computer OKNOTOK", Year: 2017, Title: "Titel", Track: 3, Disc: 2, Discs: 2, Ext: "mp3"},
			"Radiohead/OK Computer OKNOTOK (2017)/2-03 Titel.mp3"},
		{"more than nine discs", Data{AlbumArtist: "Various", Album: "Box", Year: 2017, Title: "Titel", Track: 3, Disc: 2, Discs: 12, Ext: "mp3"},
			"Various/Box (2017)/02-03 Titel.mp3"},
		{"nine discs stay one digit", Data{AlbumArtist: "Various", Album: "Box", Title: "Titel", Track: 3, Disc: 9, Discs: 9, Ext: "mp3"},
			"Various/Box/9-03 Titel.mp3"},
		{"no track number", Data{AlbumArtist: "Radiohead", Album: "Mystery Tape", Title: "Intro", Disc: 1, Discs: 1, Ext: "flac"},
			"Radiohead/Mystery Tape/Intro.flac"},
		{"title characters as Picard", Data{AlbumArtist: "AC/DC", Album: "Who Made Who", Year: 1986, Title: `a\b ∕ c/d "e" f*g: h<i>j?k|l`, Track: 12, Disc: 1, Discs: 1, Ext: "flac"},
			"AC∕DC/Who Made Who (1986)/12 a⧵b ∕ c∕d ″e″ f＊g꞉ h＜i＞j？kǀl.flac"},
		{"existing U+2215 gets spaces", Data{AlbumArtist: "X", Album: "Y", Title: "a∕b", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"X/Y/01 a ∕ b.flac"},
		{"trailing dots and spaces", Data{AlbumArtist: "Dots...", Album: "Space ", Year: 2000, Title: "End.", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"Dots/Space (2000)/01 End.flac"},
		{"reserved windows name", Data{AlbumArtist: "CON", Album: "NUL", Year: 2000, Title: "x", Track: 1, Disc: 1, Discs: 1, Ext: "flac"},
			"_CON/NUL (2000)/01 x.flac"},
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

func TestReplacementTable(t *testing.T) {
	d := Data{AlbumArtist: "AC/DC", Album: `Who: "Made" Who?`, Title: `a\b|c`, Track: 1, Disc: 1, Discs: 1, Ext: "flac"}
	tpl, _ := ParseTemplate("{albumartist}/{album}/{track:02} {title}.{ext}")
	// Windows compatibility off: only "/" is replaced.
	got, err := tpl.With(Replacements{Windows: false, Table: DefaultReplacements().Table}).Render(d)
	if err != nil || got != `AC∕DC/Who: "Made" Who?/01 a\b|c.flac` {
		t.Errorf("windows off: %q %v", got, err)
	}
	// A table of your own.
	own := Replacements{Windows: true, Table: []Replacement{{"/", "-"}, {":", " -"}, {"?", ""}, {"|", "_"}}}
	if err := own.Validate(); err != nil {
		t.Fatal(err)
	}
	got, _ = tpl.With(own).Render(d)
	if got != `AC-DC/Who -"Made"_ Who/01 a_b_c.flac` && got != `AC-DC/Who - _Made_ Who/01 a_b_c.flac` {
		t.Errorf("own table: %q", got)
	}
	// Without a row for "/" it is still replaced.
	got, _ = tpl.With(Replacements{Windows: true}).Render(d)
	if strings.Contains(got, "AC/DC") || !strings.HasPrefix(got, "AC∕DC/") {
		t.Errorf("no slash row: %q", got)
	}
}

func TestValidateReplacements(t *testing.T) {
	if err := DefaultReplacements().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Replacement{{"", "x"}, {"ab", "x"}, {"*", "a/b"}, {"*", "a\\b"}, {"*", "a\nb"}, {"*", "x\x00"}, {"*", "123456789"}, {"\n", "x"}}
	for _, r := range bad {
		if (Replacements{Table: []Replacement{r}}).Validate() == nil {
			t.Errorf("%q accepted", r)
		}
	}
	if (Replacements{Table: []Replacement{{"*", "a"}, {"*", "b"}}}).Validate() == nil {
		t.Error("a character replaced twice accepted")
	}
	if (Replacements{Table: []Replacement{{"*", ""}, {" ", "\u00a0"}}}).Validate() != nil {
		t.Error("an empty replacement or a non-breaking space refused")
	}
}

// A renamed artist keeps one folder; the tags keep the credited name.
func TestCurrentArtistFolder(t *testing.T) {
	tpl, _ := ParseTemplate(DefaultTemplate)
	old := Data{AlbumArtist: "Eskimo Callboy", AlbumArtistCurrent: "Electric Callboy", Album: "Crystals", Year: 2015, Title: "A", Track: 1, Disc: 1, Discs: 1, Ext: "flac"}
	newer := Data{AlbumArtist: "Electric Callboy", AlbumArtistCurrent: "Electric Callboy", Album: "Tekkno", Year: 2022, Title: "B", Track: 1, Disc: 1, Discs: 1, Ext: "flac"}
	a, _ := tpl.Render(old)
	b, _ := tpl.Render(newer)
	if a != "Electric Callboy/Crystals (2015)/01 A.flac" || b != "Electric Callboy/Tekkno (2022)/01 B.flac" {
		t.Errorf("%q %q", a, b)
	}
	// Without a current name the credited one is used; {albumartist} stays the credit.
	old.AlbumArtistCurrent = ""
	if got, _ := tpl.Render(old); !strings.HasPrefix(got, "Eskimo Callboy/") {
		t.Errorf("fallback: %q", got)
	}
	credited, _ := ParseTemplate("{albumartist}/{album}/{track:02} {title}")
	old.AlbumArtistCurrent = "Electric Callboy"
	if got, _ := credited.Render(old); !strings.HasPrefix(got, "Eskimo Callboy/") {
		t.Errorf("credited token: %q", got)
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
		"{albumartist_current}/{album}/{disc-}{track:02} {title}",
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
