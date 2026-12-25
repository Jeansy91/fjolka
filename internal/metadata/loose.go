package metadata

// The tolerant half of finding an album: which release groups could be meant
// although the names are not the same. It only proposes; whoever asks has to
// let the files decide.

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// minLooseTitle is the least title similarity of a plausible release.
const minLooseTitle = 0.6

var (
	// Edition notes at the end of a title. Unlike editionGroup also re-releases,
	// but never a bracket that names another recording (reOtherTake).
	reNoteGroup = regexp.MustCompile(`(?i)\s*[(\[][^)\]]*\b(deluxe|edition|remaster(ed)?|expanded|anniversary|bonus|reissue|re-?release|version|mono|stereo|explicit|(cd|dis[ck])\s*\d*)\b[^)\]]*[)\]]\s*$`)
	reOtherTake = regexp.MustCompile(`(?i)\b(live|acoustic|remix(es|ed)?|instrumental|demo|karaoke)\b`)
	// ": Bonus Track Version"
	reNoteColon = regexp.MustCompile(`(?i)\s*:\s*(the\s+)?((\d{4}\s+)?(bonus|deluxe|expanded|remaster(ed)?|special|anniversary))\b[^:]*\b(version|edition)\s*$`)
	reNoteBare  = regexp.MustCompile(`(?i)\s+(cd|ep|lp|single)\s*$`)
	reLive      = regexp.MustCompile(`(?i)\blive\b`)
	reNumber    = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	reThousands = regexp.MustCompile(`^\d{1,3}(?:[.,]\d{3})+$`)
)

// BaseTitle is a title without its edition notes: "(Expanded Edition)",
// "(Debil Re-Release)", ": Bonus Track Version", a trailing "CD" or "EP".
func BaseTitle(title string) string {
	for {
		t := title
		if m := reNoteGroup.FindString(t); m != "" && !reOtherTake.MatchString(m) {
			t = strings.TrimSuffix(t, m)
		}
		t = editionDash.ReplaceAllString(t, "")
		t = reNoteColon.ReplaceAllString(t, "")
		t = reNoteBare.ReplaceAllString(t, "")
		if t == title || strings.TrimSpace(t) == "" {
			return title
		}
		title = t
	}
}

var digraphs = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// spellOut writes umlauts as two letters.
func spellOut(s string) string { return digraphs.Replace(strings.ToLower(s)) }

// Umlauts writes "ae", "oe" and "ue" as umlauts ("die aerzte" as "die
// ärzte"), and reports whether there was any.
func Umlauts(s string) (string, bool) {
	r := []rune(s)
	out := make([]rune, 0, len(r))
	found := false
	for i := 0; i < len(r); i++ {
		u := map[rune]rune{'a': 'ä', 'o': 'ö', 'u': 'ü', 'A': 'Ä', 'O': 'Ö', 'U': 'Ü'}[r[i]]
		// "qu" is no umlaut.
		if u != 0 && i+1 < len(r) && unicode.ToLower(r[i+1]) == 'e' && (i == 0 || unicode.ToLower(r[i-1]) != 'q') {
			out, found = append(out, u), true
			i++
			continue
		}
		out = append(out, r[i])
	}
	return string(out), found
}

// titleForms are the ways a title may be written: as it is and without its
// edition notes, each also without a leading artist name: one of artists
// followed by punctuation or a wider gap (a ":" lost from a tag).
func titleForms(title string, artists ...string) []string {
	out := []string{title}
	add := func(s string) {
		if strings.TrimSpace(s) != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(stripEdition(title))
	add(BaseTitle(title))
	for _, artist := range artists {
		if artist == "" {
			continue
		}
		lead := regexp.MustCompile(`(?i)^\s*` + regexp.QuoteMeta(artist) + `(\s*[,:|\-–—]\s*|\s{2,})`)
		for _, f := range slices.Clone(out) {
			add(lead.ReplaceAllString(f, ""))
		}
	}
	return out
}

var romans = map[string]string{"ii": "2", "iii": "3", "iv": "4", "vi": "6", "vii": "7", "viii": "8", "ix": "9"}

// numbers are the numbers of a title: "6.0" is 6, "Vol. II" is 2, and a
// closing "I" is 1.
func numbers(title string) []string {
	var out []string
	for _, n := range reNumber.FindAllString(title, -1) {
		if reThousands.MatchString(n) {
			out = append(out, strings.NewReplacer(".", "", ",", "").Replace(n))
			continue
		}
		parts := strings.FieldsFunc(n, func(r rune) bool { return r == '.' || r == ',' })
		for len(parts) > 1 && strings.Trim(parts[len(parts)-1], "0") == "" {
			parts = parts[:len(parts)-1]
		}
		for _, p := range parts {
			out = append(out, cmp.Or(strings.TrimLeft(p, "0"), "0"))
		}
	}
	words := strings.Fields(norm(title))
	for i, w := range words {
		if n := romans[w]; n != "" {
			out = append(out, n)
		} else if w == "i" && i == len(words)-1 && i > 0 {
			out = append(out, "1")
		}
	}
	return out
}

// contradict reports whether both titles have numbers but none in common.
func contradict(a, b string) bool {
	x, y := numbers(a), numbers(b)
	return len(x) > 0 && len(y) > 0 && !slices.ContainsFunc(x, func(n string) bool { return slices.Contains(y, n) })
}

// wordDice is the share of words two normalized titles have in common.
func wordDice(a, b string) float64 {
	set := func(s string) map[string]bool {
		m := map[string]bool{}
		for f := range strings.FieldsSeq(s) {
			m[f] = true
		}
		return m
	}
	x, y := set(a), set(b)
	if len(x) == 0 || len(y) == 0 {
		return 0
	}
	n := 0
	for w := range x {
		if y[w] {
			n++
		}
	}
	return 2 * float64(n) / float64(len(x)+len(y))
}

// looseTitle compares two album titles tolerantly, 0 when their numbers
// contradict each other. Either title may start with one of artists.
func looseTitle(a, b string, artists ...string) float64 {
	best := 0.0
	for _, x := range titleForms(a, artists...) {
		for _, y := range titleForms(b, artists...) {
			if contradict(x, y) {
				continue
			}
			for _, p := range [][2]string{{norm(x), norm(y)}, {norm(spellOut(x)), norm(spellOut(y))}} {
				best = max(best, Similarity(p[0], p[1]), wordDice(p[0], p[1]))
			}
		}
	}
	return best
}

// looseArtist is creditSimilarity that also reads "ae" as "ä".
func looseArtist(name string, cs []musicbrainz.Credit) float64 {
	best := max(creditSimilarity(name, cs), NameSimilarity(spellOut(name), spellOut(musicbrainz.CreditName(cs))))
	for _, c := range cs {
		best = max(best, NameSimilarity(spellOut(name), spellOut(c.Artist.Name)))
	}
	return best
}

// studioForLive reports whether a live album would be taken for a release
// that says nowhere that it is one.
func studioForLive(title string, r musicbrainz.Release) bool {
	g := r.ReleaseGroup
	return reLive.MatchString(title) &&
		!reLive.MatchString(strings.Join(append([]string{r.Title, r.Disambiguation, g.Title, g.Disambiguation}, g.SecondaryTypes...), " "))
}

// GroupCandidate is a release group that could be the album.
type GroupCandidate struct {
	Group string
	// Title is the title of the best release of the group among the results.
	Title string
	// Score ranks the groups, 0 to 1.
	Score float64
}

// RankGroups are the release groups among search results that plausibly are
// the album, the likeliest first: the artist has to agree, the title roughly,
// and their numbers must not contradict. It is empty for compilations and
// unknown artists, as there is nothing to check a rough title with. A
// candidate is not a match; the files have to decide.
func RankGroups(a Album, releases []musicbrainz.Release) []GroupCandidate {
	if a.Various() {
		return nil
	}
	type group struct {
		GroupCandidate
		tracks, names float64
	}
	groups := map[string]*group{}
	var order []string
	for _, r := range releases {
		id := r.ReleaseGroup.ID
		if id == "" || studioForLive(a.Title, r) {
			continue
		}
		artist := looseArtist(a.Artist, r.ArtistCredit)
		// "A x B: Title" starts with the release's whole credit.
		title := looseTitle(a.Title, r.Title, a.Artist, musicbrainz.CreditName(r.ArtistCredit))
		if artist < minArtist || title < minLooseTitle {
			continue
		}
		g := groups[id]
		if g == nil {
			g = &group{GroupCandidate: GroupCandidate{Group: id}}
			groups[id], order = g, append(order, id)
		}
		if names := 0.65*title + 0.15*artist + 0.05*float64(r.Score)/100; names > g.names {
			g.names, g.Title = names, r.Title
		}
		g.tracks = max(g.tracks, trackCountScore(a.Tracks, r.Tracks()))
	}
	out := make([]GroupCandidate, 0, len(order))
	for _, id := range order {
		g := groups[id]
		g.Score = g.names + 0.15*g.tracks
		out = append(out, g.GroupCandidate)
	}
	slices.SortStableFunc(out, func(x, y GroupCandidate) int { return cmp.Compare(y.Score, x.Score) })
	return out
}

// LooseQuery searches the words of a title in any order and number, by one
// artist. It is "" when the title has no words.
func LooseQuery(title, artist string) string {
	// Only letters and digits, so no character means anything to the search;
	// lower case, so no word is an operator.
	words := strings.FieldsFunc(strings.ToLower(strings.ToValidUTF8(title, " ")), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && r != '\'' && r != '’'
	})
	if len(words) == 0 {
		return ""
	}
	q := "release:(" + strings.Join(words[:min(len(words), 16)], " ") + ")"
	if artist != "" {
		q += " AND artist:" + musicbrainz.Quote(artist)
	}
	return q
}
