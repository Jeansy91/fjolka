// Package importer turns a finished download into library files: it reads the
// audio files of a download folder, matches them against the tracks of a
// MusicBrainz release, writes the tags of that release, names the files
// with a template and places them in the library.
//
// The logic here is pure or touches the file system only; the database and
// the download clients are the business of package acquisition.
package importer

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// DefaultTemplate names files like "Radiohead/OK Computer (1997)/01 Airbag.flac",
// with the year the album first came out (a 2016 reissue is filed under 1997);
// of several discs "2-03 Title.flac" (and "02-03 Title.flac" of more than nine),
// the way the owner's Picard script "Komplette Alben" does.
//
// The artist folder uses {albumartist_current}: the artist's present name at
// MusicBrainz (an artist that was renamed keeps one folder), while the tags keep
// the name credited on the release. {albumartist} is the credited name.
const DefaultTemplate = "{albumartist_current}/{album} ({original_year})/{disc-}{track:02} {title}.{ext}"

// Limits of names, in bytes. File systems allow 255 bytes per name;
// the shorter limits leave room for the folder of the library and keep the whole
// path below the 260 characters older Windows programs accept for typical library folders.
const (
	maxDirName  = 120
	maxFileName = 150
	maxRelPath  = 230
)

// Data is what a template can use.
type Data struct {
	AlbumArtist string
	// AlbumArtistCurrent is the present name of the album artist; empty means
	// the credited name.
	AlbumArtistCurrent string
	Artist             string
	Album              string
	// Year is 0 when unknown.
	Year int
	// OriginalYear is the year of the first release of the album; 0 falls back to Year.
	OriginalYear int
	// BitDepth and SampleRate (in Hz) are measured from the file; 0 when unknown.
	BitDepth   int
	SampleRate int
	Title      string
	Track      int
	Disc       int
	// Discs is the number of discs of the release.
	Discs int
	// Ext is the extension without the dot.
	Ext string
}

type part struct {
	lit   string // literal text, when name is empty
	name  string // placeholder name
	spec  string // text after the colon
	start int
}

// Template is a parsed file name template.
type Template struct {
	src   string
	parts []part
	repl  Replacements
}

// Placeholders lists the names a template may use.
//
// {bitdepth} and {samplerate} (in kHz) differ from file to file and are only
// allowed in the file name.
//
// {disc-} is the disc number and a dash for a release of several discs and
// nothing for one disc (two digits when the release has more than nine discs).
var Placeholders = []string{"albumartist_current", "albumartist", "artist", "album", "year", "original_year", "bitdepth", "samplerate", "title", "track", "disc", "disc-", "ext"}

func validName(n string) bool {
	for _, p := range Placeholders {
		if p == n {
			return true
		}
	}
	return false
}

// ErrTemplate describes what is wrong with a template.
type ErrTemplate string

func (e ErrTemplate) Error() string { return string(e) }

// ParseTemplate checks and parses a template. A template needs "{track}" or
// "{title}" in its file name part, may not be absolute or go up with "..",
// at least one folder (so files never land directly in the library folder),
// and may use only the Placeholders. When it does not end with "{ext}" the
// extension is added.
func ParseTemplate(src string) (*Template, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, ErrTemplate("the template is empty")
	}
	if len(src) > 300 {
		return nil, ErrTemplate("the template is too long")
	}
	if strings.ContainsAny(src, "\\\x00") || strings.HasPrefix(src, "/") {
		return nil, ErrTemplate("use / between folders and no leading /")
	}
	t := &Template{src: src, repl: DefaultReplacements()}
	rest := src
	pos := 0
	for rest != "" {
		i := strings.IndexByte(rest, '{')
		j := strings.IndexByte(rest, '}')
		if j >= 0 && (i < 0 || j < i) {
			return nil, ErrTemplate("unexpected }")
		}
		if i < 0 {
			t.parts = append(t.parts, part{lit: rest, start: pos})
			break
		}
		if i > 0 {
			t.parts = append(t.parts, part{lit: rest[:i], start: pos})
		}
		end := strings.IndexByte(rest[i:], '}')
		if end < 0 {
			return nil, ErrTemplate("missing }")
		}
		body := rest[i+1 : i+end]
		name, spec, _ := strings.Cut(body, ":")
		name = strings.ToLower(strings.TrimSpace(name))
		if !validName(name) {
			return nil, ErrTemplate(fmt.Sprintf("unknown placeholder {%s}", name))
		}
		if name == "disc-" {
			if spec != "" {
				return nil, ErrTemplate("{disc-} takes no options")
			}
			name, spec = "disc", "?"
		}
		if err := checkSpec(name, spec); err != nil {
			return nil, err
		}
		t.parts = append(t.parts, part{name: name, spec: spec, start: pos + i})
		pos += i + end + 1
		rest = rest[i+end+1:]
	}
	// Folders are the parts before the last "/", the file name the rest.
	last := t.parts
	fileName := ""
	for _, p := range last {
		if p.name == "" {
			fileName += p.lit
		} else {
			fileName += "{" + p.name + "}"
		}
	}
	fileName = fileName[strings.LastIndexByte(fileName, '/')+1:]
	if !strings.Contains(fileName, "{track") && !strings.Contains(fileName, "{title") {
		return nil, ErrTemplate("the file name needs {track} or {title}")
	}
	inFolder := false
	for i := len(t.parts) - 1; i >= 0; i-- {
		p := t.parts[i]
		if p.name == "" && strings.Contains(p.lit, "/") {
			inFolder = true
		}
		if inFolder && (p.name == "bitdepth" || p.name == "samplerate") {
			return nil, ErrTemplate(fmt.Sprintf("{%s} is only allowed in the file name: it differs from file to file and would split an album into several folders (nur im Dateinamen erlaubt)", p.name))
		}
	}
	for _, seg := range strings.Split(strings.ReplaceAll(src, "\\", "/"), "/") {
		if strings.TrimSpace(seg) == "" || seg == ".." || seg == "." {
			return nil, ErrTemplate("empty folder names and .. are not allowed")
		}
	}
	if !strings.Contains(src, "/") {
		return nil, ErrTemplate("the template needs at least one folder, like {albumartist}/{title} (die Vorlage braucht mindestens einen Ordner)")
	}
	if !strings.HasSuffix(src, "{ext}") {
		t.parts = append(t.parts, part{lit: ".", start: len(src)}, part{name: "ext", start: len(src)})
	}
	return t, nil
}

func checkSpec(name, spec string) error {
	switch name {
	case "track", "disc", "year", "original_year":
		if spec == "" || (spec == "?" && name == "disc") {
			return nil
		}
		// Padding is written as zeros and the width: 02, 003.
		if n, err := strconv.Atoi(spec); err != nil || spec[0] != '0' || len(spec) > 4 || n < 0 {
			return ErrTemplate(fmt.Sprintf("{%s:%s}: use padding like 02", name, spec))
		}
		return nil
	}
	if spec != "" {
		return ErrTemplate(fmt.Sprintf("{%s} takes no options", name))
	}
	return nil
}

// String returns the template as written.
func (t *Template) String() string { return t.src }

// Replacements returns the table of replacement characters of the template.
func (t *Template) Replacements() Replacements { return t.repl }

// With returns the template with another table of replacement characters.
func (t *Template) With(r Replacements) *Template {
	c := *t
	c.repl = r
	return &c
}

// Render returns the path below the library folder (with "/" separators).
// Every part is cleaned of characters that file systems don't allow and
// cut to a sane length, so the result is safe to join to the library folder.
func (t *Template) Render(d Data) (string, error) {
	var b strings.Builder
	for _, p := range t.parts {
		if p.name == "" {
			b.WriteString(p.lit)
			continue
		}
		switch p.name {
		case "albumartist":
			b.WriteString(t.repl.apply(d.AlbumArtist, false))
		case "albumartist_current":
			cur := d.AlbumArtistCurrent
			if cur == "" {
				cur = d.AlbumArtist
			}
			b.WriteString(t.repl.apply(cur, false))
		case "artist":
			b.WriteString(t.repl.apply(d.Artist, false))
		case "album":
			b.WriteString(t.repl.apply(d.Album, false))
		case "title":
			b.WriteString(t.repl.apply(d.Title, true))
		case "ext":
			b.WriteString(t.repl.apply(strings.TrimPrefix(d.Ext, "."), false))
		case "year":
			if d.Year > 0 {
				b.WriteString(pad(d.Year, p.spec))
			}
		case "original_year":
			y := d.OriginalYear
			if y <= 0 {
				y = d.Year
			}
			if y > 0 {
				b.WriteString(pad(y, p.spec))
			}
		case "bitdepth":
			if d.BitDepth > 0 {
				b.WriteString(strconv.Itoa(d.BitDepth))
			}
		case "samplerate":
			if d.SampleRate > 0 {
				b.WriteString(strconv.FormatFloat(float64(d.SampleRate)/1000, 'f', -1, 64))
			}
		case "track":
			if d.Track > 0 {
				b.WriteString(pad(d.Track, p.spec))
			}
		case "disc":
			switch {
			case p.spec == "?":
				if d.Discs > 1 && d.Disc > 0 {
					w := ""
					if d.Discs > 9 {
						w = "02"
					}
					b.WriteString(pad(d.Disc, w) + "-")
				}
			case d.Disc > 0:
				b.WriteString(pad(d.Disc, p.spec))
			}
		}
	}
	segs := strings.Split(b.String(), "/")
	out := make([]string, 0, len(segs))
	for i, s := range segs {
		last := i == len(segs)-1
		s = tidy(s)
		if last {
			s = fitFileName(s, t.repl.Windows)
		} else {
			s = sanitize(s, maxDirName, t.repl.Windows)
		}
		if s == "" {
			return "", ErrTemplate("a folder or file name came out empty")
		}
		out = append(out, s)
	}
	rel := strings.Join(out, "/")
	if len(rel) > maxRelPath {
		// Shorten the file name first, then the folders; the extension stays.
		name := out[len(out)-1]
		ext := path.Ext(name)
		keep := max(maxRelPath/3, 24)
		out[len(out)-1] = strings.TrimRight(truncateBytes(strings.TrimSuffix(name, ext), keep), " .") + ext
		rel = strings.Join(out, "/")
		if len(rel) > maxRelPath && len(out) > 1 {
			room := (maxRelPath - len(out[len(out)-1]) - len(out)) / (len(out) - 1)
			for i := 0; i < len(out)-1; i++ {
				out[i] = sanitize(truncateBytes(out[i], max(room, 8)), room, t.repl.Windows)
			}
			rel = strings.Join(out, "/")
		}
		if len(rel) > maxRelPath {
			return "", ErrTemplate("the path is too long")
		}
	}
	return rel, nil
}

func pad(n int, spec string) string {
	if spec == "" || spec == "?" {
		return strconv.Itoa(n)
	}
	w, _ := strconv.Atoi(spec)
	return fmt.Sprintf("%0*d", w, n)
}

// tidy removes what an unknown value leaves behind: empty brackets and doubled spaces.
func tidy(s string) string {
	for _, pair := range [][2]string{{"(", ")"}, {"[", "]"}, {"{", "}"}} {
		for {
			i := strings.Index(s, pair[0]+pair[1])
			if i < 0 {
				break
			}
			s = s[:i] + s[i+2:]
		}
	}
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	s = strings.ReplaceAll(s, " .", ".")
	return strings.TrimSpace(s)
}

var reservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// SanitizeName makes s a safe single file or folder name: characters that
// Windows or Linux forbid become "_" (a colon becomes " -"), control
// characters go, trailing dots and spaces go, reserved Windows names get a
// prefix, and the name is cut to limit bytes (on a character boundary).
func SanitizeName(s string, limit int) string { return sanitize(s, limit, true) }

// sanitize is SanitizeName; without windows only what Linux requires is
// done: "/" and control characters go, a name doesn't start with a dot or end
// with a space, and it is cut to the limit.
func sanitize(s string, limit int, windows bool) string {
	s = norm.NFC.String(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '/':
			b.WriteByte('_')
		case !windows && r != '\uFFFD' && !unicode.IsControl(r):
			b.WriteRune(r)
		case r == ':':
			b.WriteString(" -")
		case strings.ContainsRune(`<>"\|?*`, r):
			b.WriteByte('_')
		case unicode.IsControl(r) || r == '\uFFFD':
		default:
			b.WriteRune(r)
		}
	}
	s = b.String()
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	s = strings.TrimLeft(strings.TrimSpace(s), " ")
	s = truncateBytes(s, limit)
	if windows {
		s = strings.TrimRight(s, " .")
	} else {
		s = strings.TrimRight(s, " ")
	}
	// A name made of dots only, or starting with one, would be hidden or special.
	s = strings.TrimLeft(s, ".")
	s = strings.TrimSpace(s)
	stem, _, _ := strings.Cut(s, ".")
	if windows && reservedNames[strings.ToLower(strings.TrimSpace(stem))] {
		s = "_" + s
	}
	return s
}

// fitFileName sanitizes a file name but keeps its extension intact.
func fitFileName(s string, windows bool) string {
	ext := path.Ext(s)
	if len(ext) > 8 || strings.ContainsAny(ext, " <>:\"/\\|?*") {
		ext = ""
	}
	stem := strings.TrimSuffix(s, ext)
	stem = sanitize(stem, maxFileName-len(ext), windows)
	if stem == "" {
		return ""
	}
	return stem + ext
}

func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}
