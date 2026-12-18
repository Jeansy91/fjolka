package metadata

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Thresholds for accepting a match. They favour precision: a wrong ID is
// worse than a missing one, because everything built on MBIDs later
// (covers, bios, recommendations) would show the wrong thing.
const (
	// minTitle and minArtist are the least similarity of an album title and
	// album artist (0..1) for a release to be considered at all.
	minTitle  = 0.85
	minArtist = 0.85
	// minScore is the least combined score (0..1) of the best release.
	minScore = 0.85
	// minMargin is how far the best release must be ahead of the best one
	// from a different release group. Reissues of the same release group
	// don't compete with each other.
	minMargin = 0.03

	// Compilations by "Various Artists" can't be checked by artist, so they
	// have to agree on title and track count more closely.
	minScoreVA      = 0.90
	minTitleVA      = 0.95
	minTrackCountVA = 0.6 // at most two tracks apart

	// minTrackTitle is the title similarity needed to take a track from the
	// same disc and position; minTrackTitleAny when it is found elsewhere.
	minTrackTitle    = 0.6
	minTrackTitleAny = 0.9

	// minCreditName is how well the name of a single artist credit must
	// agree with the name in the library before its ID is used.
	minCreditName = 0.85
)

// VariousArtistsMBID is MusicBrainz' special artist for compilations.
const VariousArtistsMBID = "89ad4ac3-39f7-470e-963a-56509c546377"

var (
	editionGroup = regexp.MustCompile(`(?i)\s*[(\[][^)\]]*\b(deluxe|edition|remaster(ed)?|expanded|anniversary|bonus|reissue|version|mono|stereo|explicit|disc\s*\d*|disk\s*\d*|cd\s*\d*)\b[^)\]]*[)\]]\s*$`)
	editionDash  = regexp.MustCompile(`(?i)\s+-\s+(\d{4}\s+)?(remaster(ed)?|deluxe|expanded|anniversary|bonus).*$`)
)

// various lists the names compilation artists go by.
var various = map[string]bool{
	"various artists": true, "various": true, "va": true, "v.a.": true, "v/a": true,
	"verschiedene interpreten": true, "verschiedene": true, "diverse": true, "diverse interpreten": true,
}

// unknownNames are placeholders from untagged files.
var unknownNames = map[string]bool{
	"unknown artist": true, "unknown album": true, "[unknown]": true, "<unknown>": true, "unknown": true,
	"[unknown artist]": true, "<unknown artist>": true, "[unknown album]": true, "<unknown album>": true,
}

// IsVarious reports whether an artist name stands for "many artists".
func IsVarious(name string) bool { return various[textnorm.Fold(name)] }

// IsUnknown reports whether a name is the placeholder for missing tags.
func IsUnknown(name string) bool {
	n := textnorm.Fold(name)
	return n == "" || unknownNames[n]
}

// norm folds a title or name for comparison: no case, accents or punctuation,
// "&" as "and".
func norm(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "&", " and ")
	s = textnorm.Fold(s)
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		} else {
			space = true
		}
	}
	return b.String()
}

// stripEdition removes trailing edition notes such as "(Deluxe Edition)",
// "[Remastered]" or "- 2011 Remaster".
func stripEdition(s string) string {
	for {
		t := editionGroup.ReplaceAllString(s, "")
		t = editionDash.ReplaceAllString(t, "")
		if t == s || strings.TrimSpace(t) == "" {
			return s
		}
		s = t
	}
}

// artistNorm is norm without a leading "the".
func artistNorm(s string) string {
	return strings.TrimPrefix(norm(s), "the ")
}

// Similarity compares two normalized strings: 1 for equal, otherwise one
// minus the edit distance relative to the longer one.
func Similarity(a, b string) float64 {
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	n := max(len(ra), len(rb))
	if n == 0 || len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	return 1 - float64(levenshtein(ra, rb))/float64(n)
}

func levenshtein(a, b []rune) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// TitleSimilarity compares two album or track titles. Edition notes on
// either side are ignored (at a small discount), so "OK Computer (Deluxe
// Edition)" still matches "OK Computer". Titles with different numbers
// ("Hits 50" and "Hits 51") are never close.
func TitleSimilarity(a, b string) float64 {
	best := Similarity(norm(a), norm(b))
	sa, sb := stripEdition(a), stripEdition(b)
	if best < 1 && (sa != a || sb != b) {
		best = max(best, 0.97*Similarity(norm(sa), norm(sb)))
	}
	if best < 1 && !sameNumbers(norm(sa), norm(sb)) {
		best *= 0.8
	}
	return best
}

// sameNumbers reports whether two normalized titles contain the same
// numbers, in the same order.
func sameNumbers(a, b string) bool {
	num := func(s string) []string {
		var out []string
		for f := range strings.FieldsSeq(s) {
			if f[0] >= '0' && f[0] <= '9' {
				out = append(out, f)
			}
		}
		return out
	}
	return slices.Equal(num(a), num(b))
}

// NameSimilarity compares two artist names, ignoring a leading "The".
func NameSimilarity(a, b string) float64 {
	return Similarity(artistNorm(a), artistNorm(b))
}

// creditSimilarity compares a library artist with an artist credit: the full
// credit ("A & B"), each single name and the names MusicBrainz knows.
func creditSimilarity(name string, cs []musicbrainz.Credit) float64 {
	best := NameSimilarity(name, musicbrainz.CreditName(cs))
	for _, c := range cs {
		best = max(best, NameSimilarity(name, c.Name), NameSimilarity(name, c.Artist.Name))
	}
	return best
}

// SingleCredit returns the artist of a credit that names exactly one artist.
func SingleCredit(cs []musicbrainz.Credit) (musicbrainz.Credit, bool) {
	if len(cs) != 1 || cs[0].Artist.ID == "" {
		return musicbrainz.Credit{}, false
	}
	return cs[0], true
}

// Album is what the library knows about an album.
type Album struct {
	Title  string
	Artist string
	Year   int // 0 if unknown
	Tracks int
}

// Various reports whether the album has no single artist to compare: a
// compilation by "Various Artists", or an album without a known artist.
func (a Album) Various() bool { return IsVarious(a.Artist) || IsUnknown(a.Artist) }

// Score says how well a release fits an album. All values are 0..1.
type Score struct {
	Total  float64
	Title  float64
	Artist float64
	Tracks float64
}

// trackCountScore is 1 for equal counts and falls off with the difference.
func trackCountScore(local, mb int) float64 {
	if local <= 0 || mb <= 0 {
		return -1 // unknown
	}
	switch d := abs(local - mb); {
	case d == 0:
		return 1
	case d == 1:
		return 0.8
	case d == 2:
		return 0.6
	case d <= 5:
		return 0.3
	}
	return 0
}

func yearScore(local, mb int) float64 {
	if local <= 0 || mb <= 0 {
		return -1
	}
	switch d := abs(local - mb); {
	case d == 0:
		return 1
	case d == 1:
		return 0.7
	case d <= 3:
		return 0.3
	}
	return 0
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ScoreRelease rates a search result against an album: a weighted average of
// title (0.45), artist (0.30, left out for compilations), track count (0.12),
// year (0.05) and MusicBrainz' own search score (0.08). Components that
// can't be judged (no year, no track count) don't count.
func ScoreRelease(a Album, r musicbrainz.Release) Score {
	s := Score{Title: TitleSimilarity(a.Title, r.Title), Tracks: trackCountScore(a.Tracks, r.Tracks())}
	type part struct{ w, v float64 }
	parts := []part{{0.45, s.Title}, {0.08, float64(r.Score) / 100}}
	if !a.Various() {
		s.Artist = creditSimilarity(a.Artist, r.ArtistCredit)
		parts = append(parts, part{0.30, s.Artist})
	}
	if s.Tracks >= 0 {
		parts = append(parts, part{0.12, s.Tracks})
	}
	if y := yearScore(a.Year, r.Year()); y >= 0 {
		parts = append(parts, part{0.05, y})
	}
	var sum, w float64
	for _, p := range parts {
		sum += p.w * p.v
		w += p.w
	}
	s.Total = sum / w
	return s
}

func isOfficial(r musicbrainz.Release) bool { return strings.EqualFold(r.Status, "Official") }

// Candidate is a scored search result.
type Candidate struct {
	Release musicbrainz.Release
	Score
}

// editionTie is how close two scores of releases of one release group have
// to be to count as equally good when choosing between editions. The
// difference between releases of one group is mostly MusicBrainz' own search
// score, which says nothing about the files.
const editionTie = 0.005

// betterCandidate reports whether c beats best. A higher total wins; among
// releases of the same release group with practically equal totals the
// explicit edition beats an unmarked one beats a clean, edited or censored one
// (audio only, covers are chosen elsewhere), then an official release beats
// an unofficial one.
func betterCandidate(c, best Candidate) bool {
	sameGroup := c.Release.ReleaseGroup.ID != "" && c.Release.ReleaseGroup.ID == best.Release.ReleaseGroup.ID
	if sameGroup && math.Abs(c.Total-best.Total) < editionTie {
		ce := edition.OfDisambiguation(c.Release.Disambiguation).Rank()
		be := edition.OfDisambiguation(best.Release.Disambiguation).Rank()
		if ce != be {
			return ce > be
		}
	}
	return c.Total > best.Total || (c.Total == best.Total && isOfficial(c.Release) && !isOfficial(best.Release))
}

// BestRelease picks the release to use for an album, or false if none is
// confident enough. See the constants above for the rules.
func BestRelease(a Album, releases []musicbrainz.Release) (Candidate, bool) {
	var best Candidate
	found := false
	cands := make([]Candidate, 0, len(releases))
	for _, r := range releases {
		if r.ID == "" {
			continue
		}
		c := Candidate{Release: r, Score: ScoreRelease(a, r)}
		cands = append(cands, c)
		if !found || betterCandidate(c, best) {
			best, found = c, true
		}
	}
	if !found {
		return Candidate{}, false
	}
	if best.Title < minTitle || best.Total < minScore {
		return Candidate{}, false
	}
	if a.Various() {
		if best.Title < minTitleVA || best.Total < minScoreVA || best.Tracks < minTrackCountVA {
			return Candidate{}, false
		}
	} else if best.Artist < minArtist {
		return Candidate{}, false
	}
	for _, c := range cands {
		if c.Release.ID == best.Release.ID || c.Release.ReleaseGroup.ID == best.Release.ReleaseGroup.ID {
			continue
		}
		// A strong competitor from another release group makes it ambiguous.
		if c.Title >= minTitle && best.Total-c.Total < minMargin {
			return Candidate{}, false
		}
	}
	return best, true
}

// LocalTrack is a song of the album in the library.
type LocalTrack struct {
	ID       int64
	Title    string
	Artist   string
	ArtistID int64
	DiscNo   int // 0 if unknown
	TrackNo  int // 0 if unknown
}

// TrackMatch pairs a local track with a track of the release.
type TrackMatch struct {
	TrackID      int64
	Recording    string
	ReleaseTrack string
	// Track is the matched track of the release (for its artist credit).
	Track musicbrainz.Track
}

// MapTracks assigns the tracks of a release to local tracks. A local track
// takes the one at the same disc and position if the titles are similar
// enough, otherwise a unique, very similar title elsewhere on the release.
// Each release track is used once.
func MapTracks(local []LocalTrack, rel *musicbrainz.Release) []TrackMatch {
	type pos struct{ disc, track int }
	type entry struct {
		t    musicbrainz.Track
		used bool
	}
	var all []*entry
	byPos := map[pos]*entry{}
	for mi, m := range rel.Media {
		disc := m.Position
		if disc == 0 {
			disc = mi + 1
		}
		for ti, t := range m.Tracks {
			if t.Recording.ID == "" && t.ID == "" {
				continue
			}
			p := t.Position
			if p == 0 {
				p = ti + 1
			}
			e := &entry{t: t}
			all = append(all, e)
			byPos[pos{disc, p}] = e
		}
	}
	title := func(e *entry) string {
		if e.t.Title != "" {
			return e.t.Title
		}
		return e.t.Recording.Title
	}
	// Strongest candidates first: positional matches claim their track
	// before the fallback by title can take it.
	out := make([]TrackMatch, 0, len(local))
	rest := make([]LocalTrack, 0, len(local))
	for _, lt := range local {
		disc := lt.DiscNo
		if disc == 0 {
			disc = 1
		}
		if e := byPos[pos{disc, lt.TrackNo}]; e != nil && !e.used && lt.TrackNo > 0 &&
			TitleSimilarity(lt.Title, title(e)) >= minTrackTitle {
			e.used = true
			out = append(out, TrackMatch{lt.ID, e.t.Recording.ID, e.t.ID, e.t})
			continue
		}
		rest = append(rest, lt)
	}
	for _, lt := range rest {
		var hit *entry
		n := 0
		for _, e := range all {
			if !e.used && TitleSimilarity(lt.Title, title(e)) >= minTrackTitleAny {
				hit = e
				n++
			}
		}
		if n == 1 {
			hit.used = true
			out = append(out, TrackMatch{lt.ID, hit.t.Recording.ID, hit.t.ID, hit.t})
		}
	}
	return out
}

// BestArtist picks the artist for a name from search results, or false
// unless exactly one result has a name equal to it after normalization and
// that result's search score is at least 95. A second artist with the same
// name, however low it ranks, makes the name ambiguous ("Nirvana").
func BestArtist(name string, found []musicbrainz.Artist) (musicbrainz.Artist, bool) {
	want := artistNorm(name)
	if want == "" {
		return musicbrainz.Artist{}, false
	}
	var hit musicbrainz.Artist
	n := 0
	for _, a := range found {
		if a.ID != "" && artistNorm(a.Name) == want {
			hit = a
			n++
		}
	}
	if n != 1 || hit.Score < 95 {
		return musicbrainz.Artist{}, false
	}
	return hit, true
}
