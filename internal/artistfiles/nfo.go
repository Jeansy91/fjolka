package artistfiles

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/jeansy91/fjolka/internal/artistinfo"
)

const (
	// maxNFOBytes is the largest NFO that is read.
	maxNFOBytes = 1 << 20
	maxGenres   = 20
	maxGenreLen = 60
	// ourMark starts the comment Fjolka puts into its own NFO files.
	ourMark = "Created by Fjolka"
)

// nfo is what Fjolka reads from and writes to an artist.nfo.
type nfo struct {
	Name      string
	Biography string
	MBID      string
	// Genres are lower case and without duplicates.
	Genres []string
	// Ours is set for a file that carries Fjolka's comment. The other fields
	// below come from that comment.
	Ours      bool
	Lang      string // language of a Wikipedia biography, "de" or "en"
	SourceURL string // Wikipedia article of the biography
	BioHash   string // hash of the biography as written
	GenreHash string // hash of the genres as written
}

var (
	uuidRe    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	markupRe  = regexp.MustCompile(`<[^<>]*>`)
	commentRe = regexp.MustCompile(`(language|biography-sha256|genres-sha256|source)=(\S+)`)
)

// cleanText turns a biography into plain text: no markup or control
// characters, one paragraph, of a sane length.
func cleanText(s string) string {
	s = html.UnescapeString(markupRe.ReplaceAllString(s, " "))
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || !xmlChar(r):
			return -1
		}
		return r
	}, s)
	return artistinfo.TidyExtract(s)
}

// xmlChar reports whether r may appear in an XML 1.0 document.
func xmlChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD || (r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD && r != utf8.RuneError) || (r >= 0x10000 && r <= 0x10FFFF)
}

func cleanName(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && !unicode.IsSpace(r)) || !xmlChar(r) {
			return -1
		}
		return r
	}, s)), " ")
}

func cleanGenres(in []string) []string {
	var out []string
	for _, g := range in {
		g = strings.ToLower(cleanName(g))
		if g == "" || len(g) > maxGenreLen || slices.Contains(out, g) {
			continue
		}
		if out = append(out, g); len(out) == maxGenres {
			break
		}
	}
	return out
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

// bioHash identifies a biography regardless of white space and markup.
func bioHash(bio string) string { return hashOf(cleanText(bio)) }

// genreHash identifies a set of genres.
func genreHash(genres []string) string {
	g := cleanGenres(genres)
	slices.Sort(g)
	return hashOf(strings.Join(g, "\n"))
}

func charsetReader(label string, r io.Reader) (io.Reader, error) {
	switch strings.ToLower(label) {
	case "utf-8", "utf8", "us-ascii":
		return r, nil
	case "iso-8859-1", "latin1", "iso_8859-1":
		return charmap.ISO8859_1.NewDecoder().Reader(r), nil
	case "windows-1252", "cp1252":
		return charmap.Windows1252.NewDecoder().Reader(r), nil
	}
	return nil, fmt.Errorf("unsupported charset %q", label)
}

type nfoElement struct {
	XMLName xml.Name
	Type    string `xml:"type,attr"`
	Text    string `xml:",chardata"`
}

// parseNFO reads an artist NFO. Whatever follows the root element (Kodi
// appends addresses) is ignored, as are unknown elements.
func parseNFO(b []byte) (nfo, error) {
	var out nfo
	if len(b) > maxNFOBytes {
		return out, errors.New("file too large")
	}
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte("\ufeff"))))
	d.CharsetReader = charsetReader
	d.Entity = xml.HTMLEntity
	var root struct {
		Elements []nfoElement `xml:",any"`
	}
	for {
		tok, err := d.Token()
		if err != nil {
			return out, fmt.Errorf("no artist element: %w", err)
		}
		if c, ok := tok.(xml.Comment); ok {
			out.readComment(string(c))
			continue
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !strings.EqualFold(start.Name.Local, "artist") {
			return out, fmt.Errorf("root element is %q, not artist", start.Name.Local)
		}
		if err := d.DecodeElement(&root, &start); err != nil {
			return out, err
		}
		break
	}
	var name, title, uniqueid string
	var genres []string
	for _, e := range root.Elements {
		switch strings.ToLower(e.XMLName.Local) {
		case "title":
			title = cleanName(e.Text)
		case "name":
			name = cleanName(e.Text)
		case "biography":
			out.Biography = cleanText(e.Text)
		case "genre":
			genres = append(genres, e.Text)
		case "musicbrainzartistid":
			out.MBID = validMBID(e.Text)
		case "uniqueid":
			if strings.EqualFold(e.Type, "MusicBrainzArtist") {
				uniqueid = validMBID(e.Text)
			}
		}
	}
	if out.Name = title; out.Name == "" {
		out.Name = name
	}
	if out.MBID == "" {
		out.MBID = uniqueid
	}
	out.Genres = cleanGenres(genres)
	return out, nil
}

func validMBID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !uuidRe.MatchString(s) {
		return ""
	}
	return s
}

func (n *nfo) readComment(c string) {
	if !strings.Contains(c, ourMark) {
		return
	}
	n.Ours = true
	for _, m := range commentRe.FindAllStringSubmatch(c, -1) {
		switch m[1] {
		case "language":
			if v := strings.TrimRight(m[2], ".,"); v == "de" || v == "en" {
				n.Lang = v
			}
		case "biography-sha256":
			n.BioHash = m[2]
		case "genres-sha256":
			n.GenreHash = m[2]
		case "source":
			// Shown as a link later, so only an article on Wikipedia.
			if u, err := url.Parse(m[2]); err == nil && u.Scheme == "https" && strings.HasSuffix(u.Hostname(), ".wikipedia.org") {
				n.SourceURL = m[2]
			}
		}
	}
}

// renderNFO writes an NFO the way Jellyfin does, with a comment that names the
// source of a Wikipedia biography.
func renderNFO(n nfo, added time.Time) []byte {
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\" standalone=\"yes\"?>\n")
	bio := cleanText(n.Biography)
	genres := cleanGenres(n.Genres)
	fmt.Fprintf(&b, "<!-- %s. biography-sha256=%s genres-sha256=%s", ourMark, bioHash(bio), genreHash(genres))
	if bio != "" && n.SourceURL != "" {
		// "--" may not appear inside a comment.
		src := strings.ReplaceAll(n.SourceURL, " ", "%20")
		for strings.Contains(src, "--") {
			src = strings.ReplaceAll(src, "--", "-%2D")
		}
		fmt.Fprintf(&b, "\n     Biography from Wikipedia, CC BY-SA 4.0. language=%s source=%s", n.Lang, src)
	}
	b.WriteString(" -->\n<artist>\n")
	elem := func(name, value string) {
		b.WriteString("  <" + name + ">")
		_ = xml.EscapeText(&b, []byte(value)) // writing to a buffer can't fail
		b.WriteString("</" + name + ">\n")
	}
	if bio != "" {
		elem("biography", bio)
	}
	elem("lockdata", "false")
	elem("dateadded", added.Format("2006-01-02 15:04:05"))
	name := cleanName(n.Name)
	elem("title", name)
	elem("name", name)
	for _, g := range genres {
		elem("genre", g)
	}
	if n.MBID != "" {
		elem("musicbrainzartistid", n.MBID)
	}
	b.WriteString("</artist>\n")
	return b.Bytes()
}
