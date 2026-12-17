package importer

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Replacement says which text takes the place of a character that file names
// must not contain.
type Replacement struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Replacements is the table of characters that are replaced in the values of
// a template (artist, album, title, ...), like the Windows compatibility of
// MusicBrainz Picard. Without Windows only "/" (which would end the name) and
// NUL are replaced: those two Linux requires.
type Replacements struct {
	// Windows switches the whole table on. When off, only the row for "/" is used.
	Windows bool          `json:"windows"`
	Table   []Replacement `json:"table"`
}

// slashDefault takes the place of "/" when the table has no row for it.
const slashDefault = "\u2215"

// DefaultReplacements are the replacements of Picard with Windows compatibility.
func DefaultReplacements() Replacements {
	return Replacements{Windows: true, Table: []Replacement{
		{"\"", "\u2033"}, {"*", "\uFF0A"}, {":", "\uA789"}, {"<", "\uFF1C"}, {">", "\uFF1E"}, {"?", "\uFF1F"}, {"|", "\u01C0"},
		{"/", slashDefault}, {"\\", "\u29F5"},
	}}
}

const (
	maxReplacements   = 64
	maxReplacementLen = 8
)

// Validate checks a table: every "from" is one printable character that
// appears once, every "to" is short and holds no path separator and no control
// character. Values are kept as typed, because a replacement may be a space.
func (r Replacements) Validate() error {
	if len(r.Table) > maxReplacements {
		return ErrTemplate("too many replacements")
	}
	seen := map[string]bool{}
	for _, row := range r.Table {
		if utf8.RuneCountInString(row.From) != 1 {
			return ErrTemplate(fmt.Sprintf("replacement %q: the character to replace must be exactly one character", row.From))
		}
		if c, _ := utf8.DecodeRuneInString(row.From); unicode.IsControl(c) || c == utf8.RuneError {
			return ErrTemplate("a control character can't be replaced here, it is removed anyway")
		}
		if seen[row.From] {
			return ErrTemplate(fmt.Sprintf("%q is replaced twice", row.From))
		}
		seen[row.From] = true
		if len(row.To) > maxReplacementLen || !utf8.ValidString(row.To) {
			return ErrTemplate(fmt.Sprintf("replacement of %q: too long (at most %d bytes) or not text", row.From, maxReplacementLen))
		}
		for _, c := range row.To {
			if c == '/' || c == '\\' || unicode.IsControl(c) {
				return ErrTemplate(fmt.Sprintf("replacement of %q must not contain a path separator or a control character", row.From))
			}
		}
	}
	return nil
}

func (r Replacements) lookup() map[rune]string {
	m := make(map[rune]string, len(r.Table))
	for _, row := range r.Table {
		if c, n := utf8.DecodeRuneInString(row.From); n == len(row.From) && n > 0 {
			if !r.Windows && c != '/' {
				continue
			}
			m[c] = row.To
		}
	}
	if _, ok := m['/']; !ok {
		m['/'] = slashDefault
	}
	return m
}

// apply replaces the characters of a value. NUL always goes. In a title an
// U+2215 that is there already gets spaces around it, as Picard's script does,
// so it can still be told from a replaced "/".
func (r Replacements) apply(s string, title bool) string {
	m := r.lookup()
	if title && m['/'] == slashDefault {
		s = strings.ReplaceAll(s, slashDefault, " "+slashDefault+" ")
	}
	var b strings.Builder
	for _, c := range s {
		if c == 0 {
			continue
		}
		if to, ok := m[c]; ok {
			b.WriteString(to)
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}
