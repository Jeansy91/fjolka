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
