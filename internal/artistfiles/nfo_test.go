package artistfiles

import (
	"slices"
	"strings"
	"testing"
	"time"
)

const mbid = "87c5dedd-371d-4a53-9f7f-80522fb7f3cb"

const jellyfinNFO = `<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<artist>
  <biography>Björk is a &lt;b&gt;singer&lt;/b&gt;.

Born in Reykjavík.</biography>
  <outline />
  <lockdata>false</lockdata>
  <dateadded>2024-01-02 03:04:05</dateadded>
  <title>Björk</title>
  <runtime>0</runtime>
  <genre>Pop</genre>
  <genre> Art Pop </genre>
  <genre>pop</genre>
  <musicbrainzartistid>87C5DEDD-371D-4A53-9F7F-80522FB7F3CB</musicbrainzartistid>
  <album><title>Debut</title><year>1993</year></album>
</artist>`

func TestParseNFO(t *testing.T) {
	n, err := parseNFO([]byte(jellyfinNFO))
	if err != nil || n.Name != "Björk" || n.Biography != "Björk is a singer . Born in Reykjavík." || n.MBID != mbid ||
		!slices.Equal(n.Genres, []string{"pop", "art pop"}) || n.Ours {
		t.Errorf("Jellyfin: %+v %v", n, err)
	}
	kodi := "\ufeff<artist><name>Björk</name><uniqueid type=\"MusicBrainzArtist\">" + mbid + "</uniqueid><thumb aspect=\"poster\">x</thumb></artist>\nhttps://musicbrainz.org/artist/" + mbid + "?a=1&b=2\n"
	if n, err = parseNFO([]byte(kodi)); err != nil || n.Name != "Björk" || n.MBID != mbid {
		t.Errorf("Kodi with trailing address: %+v %v", n, err)
	}
	for _, charset := range []string{"ISO-8859-1", "windows-1252"} {
		latin := "<?xml version=\"1.0\" encoding=\"" + charset + "\"?><artist><title>Bj\xf6rk</title></artist>"
		if n, err = parseNFO([]byte(latin)); err != nil || n.Name != "Björk" {
			t.Errorf("%s: %+v %v", charset, n, err)
		}
	}
	for name, bad := range map[string]string{
		"unclosed": "<artist><title>x</title>", "other root": "<album><title>x</title></album>",
		"text": "https://example.org", "empty": "", "huge": "<artist>" + strings.Repeat(" ", maxNFOBytes) + "</artist>",
		"not UTF-8": "<artist><title>Bj\xf6rk</title></artist>",
	} {
		if _, err := parseNFO([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	long := "<artist><biography>" + strings.Repeat("A sentence. ", 1000) + "</biography></artist>"
	if n, err = parseNFO([]byte(long)); err != nil || len(n.Biography) > 2000 {
		t.Errorf("long biography: %d %v", len(n.Biography), err)
	}
}

func TestRenderNFO(t *testing.T) {
	in := nfo{
		Name: "Tom & Jerry <\x01>", MBID: mbid, Biography: "A \"duo\" & friends\x02.", Genres: []string{"Pop", "r&b"},
		Lang: "de", SourceURL: "https://de.wikipedia.org/wiki/A--B",
	}
	b := renderNFO(in, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	for _, want := range []string{`<?xml version="1.0" encoding="utf-8" standalone="yes"?>`, "<title>Tom &amp; Jerry &lt;&gt;</title>",
		"<lockdata>false</lockdata>", "<dateadded>2026-01-02 03:04:05</dateadded>", "CC BY-SA 4.0", "wiki/A-%2DB"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in:\n%s", want, b)
		}
	}
	out, err := parseNFO(b)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if !out.Ours || out.Lang != "de" || out.SourceURL != "https://de.wikipedia.org/wiki/A-%2DB" || out.Name != "Tom & Jerry <>" ||
		out.Biography != `A "duo" & friends.` || out.BioHash != bioHash(out.Biography) || out.GenreHash != genreHash(out.Genres) || out.MBID != mbid {
		t.Errorf("round trip: %+v", out)
	}
}

func TestArtistFileNames(t *testing.T) {
	for name, want := range map[string]bool{"Artist.NFO": true, "folder.JPG": true, "backdrop.webp": true, "logo.png": true,
		"cover.gif": false, "album.nfo": false, "booklet.pdf": false} {
		if IsArtistFile(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
	for name, want := range map[string]bool{"CD1": true, "Disc 2": true, "disk-03 Live": true, "Discovery": false, "CD1234": false} {
		if IsDiscFolder(name) != want {
			t.Errorf("disc %s: %v", name, !want)
		}
	}
}
