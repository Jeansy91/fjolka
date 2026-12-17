package subsonic

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// openSubsonicAttrs are attributes that OpenSubsonic adds to the original
// schema. The official schema (strict about unknown attributes) doesn't know
// them, so they are removed before validating; everything else must match.
var openSubsonicAttrs = map[string]bool{
	"played": true, "bpm": true, "comment": true, "sortName": true, "mediaType": true, "musicBrainzId": true,
	"displayArtist": true, "displayAlbumArtist": true, "samplingRate": true, "bitDepth": true, "channelCount": true,
	"isCompilation": true, "artistImageUrl": true,
}

// openSubsonicChildren are OpenSubsonic elements inside songs and albums.
// (genres and artists are also the answers of getGenres and getArtists, which
// are children of the envelope, so only deeper ones are dropped.)
var openSubsonicChildren = map[string]bool{"genres": true, "artists": true, "albumArtists": true}

// stripOpenSubsonic removes OpenSubsonic additions from an XML answer.
func stripOpenSubsonic(t *testing.T, in []byte) []byte {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(in))
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	depth, skip := 0, 0
	for {
		tok, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, in)
		}
		switch tk := tok.(type) {
		case xml.StartElement:
			depth++
			if skip > 0 || (depth > 2 && openSubsonicChildren[tk.Name.Local]) {
				skip++
				continue
			}
			var attrs []xml.Attr
			for _, a := range tk.Attr {
				if openSubsonicAttrs[a.Name.Local] || (depth == 1 && (a.Name.Local == "type" || a.Name.Local == "serverVersion" || a.Name.Local == "openSubsonic")) {
					continue
				}
				attrs = append(attrs, a)
			}
			tk.Attr = attrs
			_ = enc.EncodeToken(tk)
		case xml.EndElement:
			depth--
			if skip > 0 {
				skip--
				continue
			}
			_ = enc.EncodeToken(tk)
		default:
			if skip == 0 {
				_ = enc.EncodeToken(xml.CopyToken(tok))
			}
		}
	}
	if err := enc.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestXMLMatchesSchema validates the XML answers of every endpoint against the
// Subsonic schema (testdata/subsonic-rest-api.xsd) with xmllint.
func TestXMLMatchesSchema(t *testing.T) {
	xmllint, err := exec.LookPath("xmllint")
	if err != nil {
		t.Skip("xmllint not installed")
	}
	e := newEnv(t)
	// Fill in what the answers can show: likes, plays, artist info, similar artists, album info.
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, e.ids["Crying"])
	e.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
	        VALUES ($1, $2, 'Crying', 'Björk', 'Debut', now(), 1000, 1000, false)`, e.user.ID, e.ids["Crying"])
	e.exec(`UPDATE artists SET mbid = '87c5dedd-371d-4a53-9f7f-80522fb7f3cb' WHERE id = $1`, e.ids["Björk"])
	e.exec(`INSERT INTO artist_info (artist_id, bio_en, image_source, image_path, image_url) VALUES ($1, 'Icelandic <singer> & "more".', 'fanart', 'x.jpg', 'https://a.example/b.jpg')`, e.ids["Björk"])
	e.exec(`INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score) VALUES ($1, 'local', 'the beatles', 'The Beatles', $2, 0.8)`, e.ids["Björk"], e.ids["The Beatles"])
	e.exec(`UPDATE albums SET mbid = '11111111-2222-3333-4444-555555555555', art_url = 'https://a.example/c.jpg' WHERE id = $1`, e.ids["Debut"])

	bjork, debut, crying := ids("ar", e.ids["Björk"]), ids("al", e.ids["Debut"]), ids("tr", e.ids["Crying"])
	calls := [][]string{
		{"ping"}, {"getLicense"}, {"getMusicFolders"}, {"getIndexes"}, {"getArtists"},
		{"getArtist", "id", bjork}, {"getAlbum", "id", debut}, {"getAlbum", "id", ids("al", e.ids["Hits"])}, {"getSong", "id", crying},
		{"getMusicDirectory", "id", "1"}, {"getMusicDirectory", "id", bjork}, {"getMusicDirectory", "id", debut},
		{"getAlbumList", "type", "newest"}, {"getAlbumList2", "type", "newest"}, {"getAlbumList2", "type", "starred"},
		{"getRandomSongs", "size", "20"}, {"getSongsByGenre", "genre", "Electronic"}, {"getGenres"},
		{"getArtistInfo", "id", bjork}, {"getArtistInfo2", "id", bjork}, {"getAlbumInfo", "id", debut}, {"getAlbumInfo2", "id", debut},
		{"getUser"}, {"getUsers"},
		// Errors.
		{"getArtist", "id", "ar-999999"}, {"getAlbum"}, {"getUser", "username", "nobody"}, {"unknownMethod"},
	}
	dir := t.TempDir()
	schema, err := filepath.Abs("testdata/subsonic-rest-api.xsd")
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range calls {
		_, body := e.raw(c[0], c[1:]...)
		clean := stripOpenSubsonic(t, body)
		file := filepath.Join(dir, c[0]+"-"+string(rune('a'+i))+".xml")
		if err := os.WriteFile(file, clean, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(xmllint, "--noout", "--schema", schema, file).CombinedOutput(); err != nil {
			t.Errorf("%v: %v\n%s\n%s", c, err, out, clean)
		}
	}
	// And a login failure, which has no user.
	_, body := e.rawAs(map[string][]string{"v": {"1.16.1"}, "c": {"x"}, "u": {"jens"}, "p": {"bad"}}, "ping")
	file := filepath.Join(dir, "denied.xml")
	if err := os.WriteFile(file, stripOpenSubsonic(t, body), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(xmllint, "--noout", "--schema", schema, file).CombinedOutput(); err != nil {
		t.Errorf("error answer: %v\n%s", err, out)
	}
}
