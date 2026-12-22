package importer

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Files often have no usable title tag and a name such as
// "Artist-Album-03-Title-16BIT-WEB-FLAC-2024-GRP". cleanTitles reads the title
// out of such a name. What it finds is only ever an additional candidate next to
// the tag and the name as they are, so no score gets worse by it.

// word is a word of a file name or tag, with where it sits in the string.
type word struct {
	key        string // folded, without apostrophes; "&" is "and"
	start, end int
}

func splitWords(s string) []word {
	var out []word
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		k := textnorm.Fold(strings.NewReplacer("'", "", "’", "", "`", "", "´", "").Replace(s[start:end]))
		if k != "" {
			out = append(out, word{k, start, end})
		}
		start = -1
	}
	for i, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("'’`´", r):
			if start < 0 {
				start = i
			}
		default:
			flush(i)
			if r == '&' {
				out = append(out, word{"and", i, i + 1})
			}
		}
	}
	flush(len(s))
	return out
}

// connectors join the names of several artists and are written in many ways.
var connectors = map[string]bool{"and": true, "x": true, "feat": true, "ft": true, "featuring": true, "vs": true, "the": true}

// nameKey is a name as one string without spaces and connectors.
func nameKey(s string) string {
	var b strings.Builder
	for _, w := range splitWords(s) {
		if !connectors[w.key] {
			b.WriteString(w.key)
		}
	}
	return b.String()
}

// leadingName is the number of words at the start of ws that spell the name
// (a nameKey), 0 when they don't. Only whole words count.
func leadingName(ws []word, name string) int {
	if name == "" {
		return 0
	}
	joined := ""
	for i, w := range ws {
		if !connectors[w.key] {
			joined += w.key
		}
		if joined == name {
			return i + 1
		}
		if !strings.HasPrefix(name, joined) {
			break
		}
	}
	return 0
}

var (
	reTechWord = regexp.MustCompile(`^(?:flac|alac|mp3|aac|web|webrip|webflac|cdda|cdrip|vbr|lossless|\d+bits?|\d+khz|\d+kbps)$`)
	reUnitWord = regexp.MustCompile(`^(?:bit|bits|khz|kbps)$`)
	reNumWord  = regexp.MustCompile(`^\d+$`)
	// reDecimalRate is what follows the point of "44.1kHz".
	reDecimalRate = regexp.MustCompile(`^\dkhz$`)
	reTrackNum    = regexp.MustCompile(`^\d{1,3}$`)
	reYearWord    = regexp.MustCompile(`^(?:19|20)\d\d$`)
)

// technical reports whether the word at i can only be release noise ("FLAC",
// "16BIT", "44 KHZ", "44.1kHz").
func technical(ws []word, i int) bool {
	if reTechWord.MatchString(ws[i].key) {
		return true
	}
	if !reNumWord.MatchString(ws[i].key) {
		return false
	}
	// "44.1kHz" reads as "44" and "1khz".
	if i+1 < len(ws) && (reUnitWord.MatchString(ws[i+1].key) || reDecimalRate.MatchString(ws[i+1].key)) {
		return true
	}
	return i+2 < len(ws) && reNumWord.MatchString(ws[i+1].key) && reUnitWord.MatchString(ws[i+2].key)
}

// startsNoise reports whether the release noise may start at i.
func startsNoise(ws []word, i int) bool {
	switch k := ws[i].key; {
	case k == "cd" || k == "vinyl" || k == "lp" || reYearWord.MatchString(k):
		return true
	}
	return technical(ws, i)
}

// versionWords at the end of a name tell another version, they are no group tag.
var versionWords = map[string]bool{"live": true, "remix": true, "mix": true, "edit": true, "acoustic": true, "instrumental": true,
	"demo": true, "reprise": true, "version": true, "remaster": true, "remastered": true, "intro": true, "outro": true, "karaoke": true}

// reGroupTag is the group at the end of a scene name: "-GRP", without spaces.
var reGroupTag = regexp.MustCompile(`[\p{L}\p{N}\)\]]-([\p{L}\p{N}]+)$`)

// cleanTitles are the titles a tag or file name may mean: without a leading
// track number, artist and album, without the release noise at the end.
// artists and album are nameKeys, tracks the nameKeys of the release's titles. fileName says s is a file name, which may end
// in the tag of the scene group.
func cleanTitles(s string, artists []string, album string, tracks map[string]bool, fileName bool) []string {
	ws := splitWords(s)
	if len(ws) == 0 {
		return nil
	}
	tech := false
	for i := range ws {
		tech = tech || technical(ws, i)
	}
	// Each step only strips while something remains.
	i := 0
	for {
		rest := ws[i:]
		if reTrackNum.MatchString(rest[0].key) && len(rest) > 1 && !technical(ws, i) && !technical(ws, i+1) {
			i++
			continue
		}
		n := 0
		for _, a := range artists {
			if k := leadingName(rest, a); k > n && k < len(rest) {
				n = k
			}
		}
		if n == 0 {
			// The album stays when only noise follows it (then it is the title),
			// or one word that is no track: the tag of a scene group.
			if k := leadingName(rest, album); k > 0 && k < len(rest) && !(tech && startsNoise(ws, i+k)) &&
				(!fileName || k < len(rest)-1 || tracks[rest[k].key]) {
				n = k
			}
		}
		if n == 0 {
			break
		}
		i += n
	}
	ends := []int{len(s)}
	if tech {
		for j := i + 1; j < len(ws); j++ {
			if startsNoise(ws, j) {
				ends = append(ends, ws[j].start)
			}
		}
	}
	var out []string
	add := func(v string) {
		v = strings.Trim(strings.ReplaceAll(v, "_", " "), " -.([{")
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, end := range ends {
		add(s[ws[i].start:end])
	}
	// The group tag of a scene name: "title-GRP".
	rest := strings.TrimSpace(s[ws[i].start:])
	if m := reGroupTag.FindStringSubmatchIndex(rest); m != nil && fileName && !strings.Contains(s, " - ") {
		if tag := strings.ToLower(rest[m[2]:m[3]]); !versionWords[tag] && !reNumWord.MatchString(tag) {
			add(rest[:m[2]-1])
		}
	}
	return out
}
