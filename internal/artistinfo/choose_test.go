package artistinfo

import (
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func rel(typ, resource string) musicbrainz.Relation {
	r := musicbrainz.Relation{Type: typ}
	r.URL.Resource = resource
	return r
}

func TestLinks(t *testing.T) {
	rels := []musicbrainz.Relation{
		rel("social network", "https://twitter.com/radiohead"),
		rel("wikidata", "https://www.wikidata.org/wiki/Q44190"),
		rel("wikipedia", "https://en.wikipedia.org/wiki/Bj%C3%B6rk"),
		rel("wikipedia", "https://de.wikipedia.org/wiki/The_Smashing_Pumpkins"),
		rel("wikipedia", "https://fr.wikipedia.org/wiki/Radiohead"),
		rel("official homepage", "javascript:alert(1)"),
		rel("official homepage", "https://radiohead.com/"),
	}
	if got := WikidataID(rels); got != "Q44190" {
		t.Errorf("wikidata %q", got)
	}
	if got := WikidataID([]musicbrainz.Relation{rel("wikidata", "https://evil.example/wiki/Q1"), rel("wikidata", "https://www.wikidata.org/wiki/Special:Foo")}); got != "" {
		t.Errorf("bad wikidata links accepted: %q", got)
	}
	titles := WikipediaTitles(rels)
	if len(titles) != 2 || titles["en"] != "Björk" || titles["de"] != "The Smashing Pumpkins" {
		t.Errorf("titles %v", titles)
	}
	if got := Homepage(rels); got != "https://radiohead.com/" {
		t.Errorf("homepage %q", got)
	}
}

func TestPickImage(t *testing.T) {
	const bjorkThumb = "https://thumb.wikimedia.org/wikipedia/commons/thumb/0/0f/Bjork_Orkestral_Paris_%28cropped%29.png/330px-Bjork_Orkestral_Paris_%28cropped%29.png?utm_source=en.wikipedia.org&utm_campaign=api&utm_content=thumbnail"
	tests := []struct {
		name        string
		thumb, orig *img
		want        string
	}{
		{"large original becomes a 960 px thumbnail on the upload host",
			&img{bjorkThumb, 330, 426},
			&img{"https://upload.wikimedia.org/wikipedia/commons/0/0f/Bjork_Orkestral_Paris_%28cropped%29.png?utm_source=en.wikipedia.org", 1047, 1351},
			"https://upload.wikimedia.org/wikipedia/commons/thumb/0/0f/Bjork_Orkestral_Paris_%28cropped%29.png/960px-Bjork_Orkestral_Paris_%28cropped%29.png"},
		{"wide original, the summary names a thumb host original",
			&img{"https://thumb.wikimedia.org/wikipedia/commons/thumb/a/a1/RadioheadO2211125_composite.jpg/330px-RadioheadO2211125_composite.jpg?utm_source=x", 330, 120},
			&img{"https://thumb.wikimedia.org/wikipedia/commons/thumb/a/a1/RadioheadO2211125_composite.jpg/3840px-RadioheadO2211125_composite.jpg?utm_source=x", 5940, 2160},
			"https://upload.wikimedia.org/wikipedia/commons/thumb/a/a1/RadioheadO2211125_composite.jpg/960px-RadioheadO2211125_composite.jpg"},
		{"small original is used as is",
			&img{"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Band.jpg/330px-Band.jpg", 330, 247},
			&img{"https://upload.wikimedia.org/wikipedia/commons/a/ab/Band.jpg", 600, 449},
			"https://upload.wikimedia.org/wikipedia/commons/a/ab/Band.jpg"},
		{"small SVG original: the PNG thumbnail",
			&img{"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Logo.svg/330px-Logo.svg.png", 330, 100},
			&img{"https://upload.wikimedia.org/wikipedia/commons/a/ab/Logo.svg", 800, 240},
			"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Logo.svg/330px-Logo.svg.png"},
		{"thumbnail only", &img{"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Band.jpg/330px-Band.jpg", 330, 247}, nil,
			"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Band.jpg/330px-Band.jpg"},
		{"no image", nil, nil, ""},
	}
	for _, tt := range tests {
		if got := pickImage(tt.thumb, tt.orig); got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", tt.name, got, tt.want)
		}
	}
}

func TestChooseImage(t *testing.T) {
	const mbid = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	thumbs := []artwork.FanartImage{
		{ID: "1", URL: "http://assets.fanart.tv/fanart/music/a/artistthumb/1.jpg", Likes: 3},
		{ID: "2", URL: "http://assets.fanart.tv/fanart/music/a/artistthumb/2.jpg", Likes: 9},
		{ID: "3", URL: "http://assets.fanart.tv/fanart/music/a/artistthumb/3.jpg", Likes: 9},
		{ID: "4", URL: "", Likes: 50},
	}
	wiki := []wikiImage{{}, {URL: "https://upload.wikimedia.org/a.jpg", PageURL: "https://de.wikipedia.org/wiki/A"}, {URL: "https://upload.wikimedia.org/b.jpg"}}

	c, ok := chooseImage(mbid, thumbs, wiki)
	if !ok || c.Source != SourceFanart || c.URL != "https://assets.fanart.tv/fanart/music/a/artistthumb/2.jpg" ||
		c.CreditURL != "https://fanart.tv/artist/"+mbid+"/" {
		t.Errorf("fanart wins with the most likes, first on a tie: %+v", c)
	}
	c, ok = chooseImage(mbid, nil, wiki)
	if !ok || c.Source != SourceWikipedia || c.URL != "https://upload.wikimedia.org/a.jpg" || c.CreditURL != "https://de.wikipedia.org/wiki/A" {
		t.Errorf("first Wikipedia picture: %+v", c)
	}
	if _, ok := chooseImage(mbid, []artwork.FanartImage{{ID: "x"}}, []wikiImage{{}}); ok {
		t.Error("a choice without any picture")
	}
}

func TestTidyExtract(t *testing.T) {
	if got := tidyExtract("  Björk  ist\u00a0eine\n Sängerin. "); got != "Björk ist eine Sängerin." {
		t.Errorf("whitespace: %q", got)
	}
	long := strings.Repeat("Ein Satz mit Worten. ", 200)
	got := tidyExtract(long)
	if len([]rune(got)) > 2000 || !strings.HasSuffix(got, ".") {
		t.Errorf("long text cut to %d runes, ends %q", len([]rune(got)), got[len(got)-10:])
	}
}

func TestCleanWebsite(t *testing.T) {
	for in, want := range map[string]string{
		"https://bjork.com":   "https://bjork.com",
		" http://a.example/x": "http://a.example/x",
		"javascript:alert(1)": "",
		"ftp://a.example":     "",
		"//a.example":         "",
		"https://":            "",
	} {
		if got := cleanWebsite(in); got != want {
			t.Errorf("cleanWebsite(%q) = %q, want %q", in, got, want)
		}
	}
}
