// Package textnorm builds the normalized keys used for matching, sorting and search.
package textnorm

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var replacer = strings.NewReplacer("ß", "ss", "æ", "ae", "ø", "o", "œ", "oe", "ł", "l", "đ", "d", "þ", "th")

// Fold lowercases s, strips diacritics and collapses whitespace,
// so "Björk  " and "bjork" produce the same key.
func Fold(s string) string {
	s = replacer.Replace(strings.ToLower(s))
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range norm.NFD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// SortKey returns the key used to order names alphabetically. An explicit
// sort tag wins; otherwise a leading English or German article is ignored.
func SortKey(name, sortTag string) string {
	if strings.TrimSpace(sortTag) != "" {
		return Fold(sortTag)
	}
	k := Fold(name)
	for _, article := range []string{"the ", "die ", "der ", "das "} {
		if rest, ok := strings.CutPrefix(k, article); ok && rest != "" {
			return rest
		}
	}
	return k
}

// Tokens splits a search query into folded words.
func Tokens(q string) []string {
	return strings.Fields(Fold(q))
}

// Words turns text into a folded, space-padded string of its letter and digit
// runs, so phrases can be found as whole words.
func Words(s string) string {
	s = Fold(s)
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}
