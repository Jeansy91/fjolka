package textnorm

import (
	"regexp"
	"strings"
	"unicode"
)

// noise lists what streaming services and video sites add to a song title
// without it being another song: "(feat. X)", "- Remastered 2011", "(Explicit)",
// "[Official Video]". Live, remix, acoustic and instrumental versions are
// different songs and are kept.
const noise = `(?:` +
	`feat\.?|ft\.?|featuring|with|prod\.?|` +
	`(?:\d{4}\s+)?(?:digital(?:ly)?\s+)?re-?master(?:ed)?(?:\s+\d{4})?(?:\s+version)?|` +
	`(?:\d{4}\s+)?re-?mix(?:ed)?\s+\d{4}|` +
	`explicit(?:\s+version)?|clean(?:\s+version)?|edited(?:\s+version)?|` +
	`(?:official\s+)?(?:music\s+)?(?:video|audio|lyrics?(?:\s+video)?|visuali[sz]er|hd|hq|4k)|` +
	`(?:official\s+)?(?:music\s+)?video(?:\s+hd)?|lyric\s+video|` +
	`(?:single|album|radio|stereo|mono|original|bonus\s+track)(?:\s+(?:version|edit|track))?|` +
	`radio\s+edit|deluxe(?:\s+(?:edition|version))?` +
	`)`

var (
	// "(feat. X)", "[Remastered]" ... at any place.
	bracketNoise = regexp.MustCompile(`(?i)\s*[(\[]\s*` + noise + `\b[^)\]]*[)\]]`)
	// " - Remastered 2011", " - feat. X" at the end.
	dashNoise = regexp.MustCompile(`(?i)\s+[-–—]\s+` + noise + `\b.*$`)
	// "Song feat. X" at the end, without brackets.
	featNoise = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring)\s+.*$`)
)

// CleanTitle removes the additions of streaming services and video sites from
// a song title but keeps its case and writing: "Song (feat. X) - Remastered
// 2011" becomes "Song".
func CleanTitle(s string) string {
	s = strings.TrimSpace(s)
	for i := 0; i < 4; i++ { // several additions can follow each other
		next := bracketNoise.ReplaceAllString(s, "")
		next = dashNoise.ReplaceAllString(next, "")
		next = featNoise.ReplaceAllString(next, "")
		next = strings.TrimSpace(next)
		if next == s || next == "" {
			break
		}
		s = next
	}
	return s
}

// SongKey is the key two writings of the same song share: CleanTitle, folded,
// with punctuation turned into spaces ("Don't Stop" = "dont stop" = "Don’t
// Stop") and "&" read as "and".
func SongKey(s string) string {
	s = Fold(CleanTitle(s))
	s = strings.NewReplacer("&", " and ", "'", "", "’", "", "`", "").Replace(s)
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
			continue
		}
		space = true
	}
	return b.String()
}

// ArtistKey is Fold with the same punctuation rules as SongKey, for matching
// artist names ("AC/DC" = "ac dc", "Guns N' Roses" = "guns n roses"). A
// leading "the" is dropped.
func ArtistKey(s string) string {
	k := SongKey(s)
	if rest, ok := strings.CutPrefix(k, "the "); ok && rest != "" {
		return rest
	}
	return k
}
