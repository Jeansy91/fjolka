// Package edition tells explicit from clean editions of songs and albums.
//
// Fjolka prefers the explicit (uncensored) edition everywhere it can choose:
// release search, the MusicBrainz release an import is matched to, and the
// release a song is shown with. This is about the audio only. Covers are a
// separate matter (package artwork): an edition says nothing certain about
// whether a picture carries the Parental Advisory logo.
package edition

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Kind is the edition a text marks.
type Kind int

const (
	// Unknown: nothing says which edition it is. Most releases are this.
	Unknown Kind = iota
	// Explicit marks an uncensored edition.
	Explicit
	// Clean marks a clean, edited or censored edition.
	Clean
)

func (k Kind) String() string {
	switch k {
	case Explicit:
		return "explicit"
	case Clean:
		return "clean"
	}
	return ""
}

// Rank orders editions for a preference for explicit ones: higher is better
// (explicit 2, unknown 1, clean 0).
func (k Kind) Rank() int {
	switch k {
	case Explicit:
		return 2
	case Clean:
		return 0
	}
	return 1
}

// Phrases that mark an edition when they make up a whole segment of a title
// (a bracket, a part between " - ", a token of a scene name).
var (
	cleanSegments = setOf(
		"clean", "clean version", "clean edition", "clean release", "clean album", "clean mix",
		"edited", "edited version", "edited edition", "censored", "censored version", "censored edition",
		"radio edit", "radio edited", "radio version", "sanitized", "sanitised", "non explicit", "no explicit",
		"bereinigt", "bereinigte version", "bereinigte fassung", "zensiert", "zensierte version", "jugendfrei",
	)
	explicitSegments = setOf(
		"explicit", "explicit version", "explicit edition", "explicit content", "explicit lyrics",
		"dirty", "dirty version", "uncensored", "uncensored version", "uncensored edition", "unedited", "uncut",
		"parental advisory", "parental advisory explicit content", "parental advisory explicit",
		"explizit", "explizite version", "unzensiert", "unzensierte version",
	)
	// ownMarkers are words that, when the wanted title or artist contains
	// them, make a marker in a release title meaningless ("Clean" by someone).
	ownMarkers = setOf("clean", "edited", "edit", "censored", "explicit", "dirty", "uncensored", "bereinigt", "zensiert", "explizit", "unzensiert", "uncut", "unedited")

	// Multi-word markers that are unambiguous anywhere in a title.
	reCleanAnywhere    = regexp.MustCompile(`\b(?:clean|edited|censored) (?:version|edition)\b|\bradio edit(?:ed)?\b`)
	reExplicitAnywhere = regexp.MustCompile(`\b(?:explicit|uncensored|dirty) (?:version|edition)\b|\bparental advisory\b`)

	reBracket = regexp.MustCompile(`[\[\(\{]([^\]\)\}]*)[\]\)\}]`)
	reDash    = regexp.MustCompile(`\s[-–—]+\s`)
	reListSep = regexp.MustCompile(`[,;/+&|]`)
)

func setOf(s ...string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}

// norm folds text to lowercase words separated by single spaces.
func norm(s string) string {
	s = textnorm.Fold(s)
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r < 0x80
	}), " ")
}

// OfTitle reads the edition from the title of a release or an indexer result,
// e.g. "Artist - Album (Clean Version) [FLAC]". A marker counts only as a
// bracketed part, as a part between " - ", as a token of a scene name
// ("Artist-Album-CLEAN-WEB-2020-GRP") or as an unambiguous phrase like "clean
// version"; "Clean Bandit" or an album called "Clean" is no marker. own is the
// artist and title that were wanted: when they contain a marker word
// themselves, nothing is read from the title. A title with both kinds of
// marker is Unknown.
func OfTitle(title, own string) Kind {
	for _, w := range strings.Fields(norm(own)) {
		if ownMarkers[w] {
			return Unknown
		}
	}
	var clean, explicit bool
	check := func(seg string) {
		seg = norm(seg)
		if seg == "" {
			return
		}
		clean = clean || cleanSegments[seg]
		explicit = explicit || explicitSegments[seg]
	}
	rest := title
	for _, m := range reBracket.FindAllStringSubmatch(title, -1) {
		for _, part := range reListSep.Split(m[1], -1) {
			check(part)
		}
	}
	rest = reBracket.ReplaceAllString(rest, " | ")
	for _, seg := range strings.Split(rest, "|") {
		if strings.ContainsAny(strings.TrimSpace(seg), " \t") {
			for _, part := range reDash.Split(seg, -1) {
				check(part)
			}
		} else { // a scene name has no spaces: Artist-Album-CLEAN-WEB-2020-GRP
			for _, part := range strings.FieldsFunc(seg, func(r rune) bool { return r == '-' || r == '_' || r == '.' }) {
				check(part)
			}
		}
	}
	n := " " + norm(title) + " "
	if reCleanAnywhere.MatchString(strings.TrimSpace(n)) {
		clean = true
	}
	if reExplicitAnywhere.MatchString(strings.TrimSpace(n)) {
		explicit = true
	}
	return kind(clean, explicit)
}

// Phrases of release disambiguations, matched against text folded to
// lowercase letters and digits (accents removed, punctuation turned into
// spaces), as whole words.
var (
	// cleanPhrases mark a clean edition. They are checked first, because
	// several contain explicit phrases ("no content warning").
	cleanPhrases = []string{
		"no content warning", "without content warning", "no parental advisory", "without parental advisory",
		"no explicit content", "without explicit content", "non explicit", "not explicit",
		"clean", "edited", "censored", "family friendly", "kid friendly",
		// German, French, Spanish, Italian, Dutch.
		"bereinigt", "zensiert", "ohne parental advisory", "ohne warnhinweis", "ohne explicit", "jugendfrei",
		"sans parental advisory", "sans avertissement", "sans mention", "propre", "censure",
		"sin advertencia", "sin contenido explicito", "limpio", "censurado",
		"senza parental advisory", "pulito", "censurato",
		"zonder parental advisory", "schoon",
	}
	explicitPhrases = []string{
		"explicit", "parental advisory", "content warning", "uncensored", "explicit content",
		"explizit", "avec avertissement", "avec parental advisory", "mit parental advisory", "mit warnhinweis",
		"explicito", "con advertencia", "esplicito", "met parental advisory",
	}
)

// words turns text into a space-padded, folded string so phrases can be
// found as whole words.
func words(s string) string {
	s = textnorm.Fold(s)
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

// removePhrases deletes every whole-word occurrence of the phrases from w and
// reports whether there was one.
func removePhrases(w string, phrases []string) (string, bool) {
	found := false
	for _, p := range phrases {
		needle := " " + p + " "
		for strings.Contains(w, needle) {
			w = strings.Replace(w, needle, " ", 1)
			found = true
		}
	}
	return w, found
}

// OfDisambiguation reads the edition from a MusicBrainz release
// disambiguation ("clean", "explicit", "edited version", "mit Parental
// Advisory"). Here a marker counts anywhere, because the text is about the
// edition. Matching is case-insensitive on whole words, so "clean" doesn't
// match "cleaner"; negated phrases such as "no content warning" count as
// clean, not explicit. A bare "PA" (upper case only) is explicit. Both kinds
// in one text, or none, is Unknown.
func OfDisambiguation(s string) Kind {
	rest, clean := removePhrases(words(s), cleanPhrases)
	_, explicit := removePhrases(rest, explicitPhrases)
	if !explicit {
		for _, f := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if f == "PA" {
				explicit = true
			}
		}
	}
	if clean == explicit && reCleanAnywhere.MatchString(norm(s)) {
		return Clean
	}
	return kind(clean, explicit)
}

func kind(clean, explicit bool) Kind {
	switch {
	case clean == explicit:
		return Unknown
	case clean:
		return Clean
	}
	return Explicit
}

// OfAlbumTitle reads the edition from the title of an album in the library
// ("Album (Clean Version)", "Album [Explicit]"). artist is the album artist.
// An album whose whole title is a marker word ("Clean") is Unknown.
func OfAlbumTitle(title, artist string) Kind {
	if n := norm(title); cleanSegments[n] || explicitSegments[n] {
		return Unknown
	}
	return OfTitle(title, artist)
}
