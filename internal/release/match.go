package release

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Wanted is the album a release has to be.
type Wanted struct {
	Artist string
	Title  string
	// Year of the first release, 0 when unknown.
	Year int
	// Kind is the MusicBrainz primary type in lower case: album, ep, single, or "".
	Kind string
	// Compilation and Live come from the MusicBrainz secondary types: a
	// wanted compilation may be found as one.
	Compilation bool
	Live        bool
	// Minutes is the playing time when known (0 = use a typical length for Kind).
	Minutes int
	// AtLeast: a release may well be longer than Minutes (the album in the
	// library may be incomplete), only too small ones are wrong.
	AtLeast bool
	// Editions are the edition words (see EditionWords) of the album in the
	// library an upgrade replaces; a release naming one scores EditionBonus.
	Editions []string
}

// Candidate is a release an indexer found.
type Candidate struct {
	Title      string
	Size       int64
	Torrent    bool
	Seeders    *int
	Categories []int
}

// Profile is the quality an admin wants.
type Profile struct {
	// Formats the profile allows, best first.
	Formats []string
	// Cutoff is the format that is good enough: better ones don't score
	// higher for being better (seeders decide between them).
	Cutoff     string
	MinSeeders int
	// Preferred and Ignored are words or phrases in the release title.
	Preferred []string
	Ignored   []string
	// PreferExplicit ranks releases marked clean, edited or censored below
	// every other release (see CleanPenalty) and explicit ones slightly above.
	PreferExplicit bool
	// SizePercent scales the largest plausible size of a release, in percent;
	// 0 means 100, the usual bound.
	SizePercent int
	// NoMaxSize: no release is too large.
	NoMaxSize bool
}

// Rejection says why a release can't be used. Codes are translated by the
// web app; Detail carries the numbers or words the message needs.
type Rejection struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// Rejection codes.
const (
	WrongArtist   = "wrong_artist"
	WrongAlbum    = "wrong_album"
	Discography   = "discography"
	Compilation   = "compilation"
	LiveRecording = "live"
	Karaoke       = "karaoke"
	FormatUnknown = "format_unknown"
	FormatDenied  = "format_not_allowed"
	FewSeeders    = "few_seeders"
	IgnoredWord   = "ignored_word"
	TooSmall      = "size_small"
	TooLarge      = "size_large"
	Blocklisted   = "blocklisted"
)

// Result is the verdict on one candidate.
type Result struct {
	Info       Info
	Score      int
	Rejections []Rejection
	// Edition is what the title says about clean or explicit.
	Edition edition.Kind
}

// Accepted reports whether the release can be downloaded.
func (r Result) Accepted() bool { return len(r.Rejections) == 0 }

// Evaluate judges a candidate for a wanted album under a quality profile.
func Evaluate(w Wanted, c Candidate, p Profile) Result {
	res := Result{Info: Parse(c.Title, c.Categories)}
	reject := func(code, detail string) {
		res.Rejections = append(res.Rejections, Rejection{code, detail})
	}
	m := matchTitle(w, c.Title)

	// Who and what.
	if !m.artist {
		reject(WrongArtist, "")
	} else if !m.album {
		reject(WrongAlbum, "")
	}
	for _, f := range flags(c.Title) {
		if f.allowed(w) {
			continue
		}
		reject(f.code, "")
	}

	// Format.
	in := res.Info
	rank := indexOf(p.Formats, in.Format)
	switch {
	case in.Format == "":
		reject(FormatUnknown, strings.ToUpper(in.Codec))
	case rank < 0:
		reject(FormatDenied, Label(in.Format))
	}

	// Torrent health.
	if c.Torrent && c.Seeders != nil && *c.Seeders < p.MinSeeders {
		reject(FewSeeders, fmt.Sprintf("%d/%d", *c.Seeders, p.MinSeeders))
	}

	// Words.
	toks := " " + strings.Join(words(c.Title), " ") + " "
	for _, ig := range p.Ignored {
		if hasPhrase(toks, ig) {
			reject(IgnoredWord, ig)
			break
		}
	}

	// Size.
	if in.Format != "" && c.Size > 0 {
		lo, hi := sizeBounds(in.Format, w)
		hi = p.maxSize(lo, hi)
		switch {
		case c.Size < lo:
			reject(TooSmall, fmt.Sprintf("%d/%d", c.Size, lo))
		case c.Size > hi:
			reject(TooLarge, fmt.Sprintf("%d/%d", c.Size, hi))
		}
	}

	res.Score = score(w, c, p, in, rank, m, toks)
	res.Edition = edition.OfTitle(c.Title, w.Artist+" "+w.Title)
	if p.PreferExplicit {
		switch res.Edition {
		case edition.Clean:
			res.Score -= CleanPenalty
		case edition.Explicit:
			res.Score += ExplicitBonus
		}
	}
	return res
}

// CleanPenalty is subtracted from the score of a release marked clean when
// the profile prefers explicit editions. It is larger than anything else that
// goes into a score (all format steps together), so a clean release only wins
// when no other release is acceptable. It stays acceptable: nothing is
// rejected for being clean.
const CleanPenalty = 10000

// ExplicitBonus is added for a release marked explicit: enough to beat an
// otherwise equal release, not enough to beat a better format.
const ExplicitBonus = 40

// EditionBonus is added once for a release naming an edition word of the album
// it upgrades.
const EditionBonus = 60

func score(w Wanted, c Candidate, p Profile, in Info, rank int, m titleMatch, toks string) int {
	s := 0
	if rank >= 0 {
		eff := rank
		if ci := indexOf(p.Formats, p.Cutoff); ci >= 0 && rank < ci {
			eff = ci
		}
		s += (len(p.Formats)-eff)*1000 + (len(p.Formats)-rank)*5
	}
	switch {
	case !c.Torrent:
		s += 50
	case c.Seeders != nil:
		s += min(70, int(10*math.Log2(1+float64(*c.Seeders))))
	}
	if w.Year > 0 && len(in.Years) > 0 {
		d := 1 << 30
		for _, y := range in.Years {
			d = min(d, abs(y-w.Year))
		}
		switch d {
		case 0:
			s += 50
		case 1:
			s += 20
		default:
			s -= 100
		}
	}
	switch {
	case m.leftover == 0:
		s += 40
	case m.leftover > 1:
		s -= 30 * (m.leftover - 1)
	}
	n := 0
	for _, pw := range p.Preferred {
		if hasPhrase(toks, pw) && n < 3 {
			s += 100
			n++
		}
	}
	for _, ed := range w.Editions {
		if hasPhrase(toks, ed) {
			s += EditionBonus
			break
		}
	}
	switch in.Source {
	case "cd":
		s += 30
	case "web":
		s += 20
	case "vinyl":
		s -= 60
	case "tape":
		s -= 100
	}
	return s
}

// Sort orders results: accepted first, then by score, then by seeders.
func Sort[T any](items []T, res func(T) Result, seeders func(T) int) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := res(items[i]), res(items[j])
		if a.Accepted() != b.Accepted() {
			return a.Accepted()
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return seeders(items[i]) > seeders(items[j])
	})
}

// ---- size ----------------------------------------------------------------

// MB per minute of music a format needs: lowest and highest plausible.
var rates = map[string][2]float64{
	FLAC24: {9, 35}, FLAC: {4, 12}, ALAC: {4, 12},
	MP3320: {2.0, 3.5}, MP3V0: {1.2, 2.8}, MP3256: {1.6, 2.6}, AAC256: {1.6, 2.6},
	MP3V2: {0.7, 1.8}, AAC: {0.5, 2.6}, OGG: {0.5, 2.8}, MP3: {0.5, 3.5},
}

// sizeBounds is the smallest and largest size, in bytes, a release of this
// format can have for the wanted album. Without a known playing time, a
// typical range for the kind is used: an album runs 25 to 180 minutes
// (double albums, box sets), an EP 8 to 45, a single 2 to 25.
func sizeBounds(format string, w Wanted) (lo, hi int64) {
	r, ok := rates[format]
	if !ok {
		return 0, math.MaxInt64
	}
	minM, maxM := 25.0, 180.0
	switch w.Kind {
	case "ep":
		minM, maxM = 8, 45
	case "single":
		minM, maxM = 2, 25
	case "":
		minM, maxM = 10, 240
	}
	if w.Minutes > 0 {
		upper := 2 * float64(w.Minutes)
		if w.AtLeast {
			upper = max(upper, maxM)
		}
		minM, maxM = 0.7*float64(w.Minutes), upper
	}
	const mb = 1 << 20
	return int64(minM * r[0] * mb), int64(maxM * r[1] * mb)
}

// maxSize applies the profile's setting to the usual upper bound hi. It never
// goes below the lower bound.
func (p Profile) maxSize(lo, hi int64) int64 {
	switch {
	case p.NoMaxSize:
		return math.MaxInt64
	case p.SizePercent == 0 || hi == math.MaxInt64:
		return hi
	}
	return max(lo, hi*int64(p.SizePercent)/100)
}

// MaxAlbumBytes is the usual largest size of an album in a format, before a
// profile's setting.
func MaxAlbumBytes(format string) int64 {
	_, hi := sizeBounds(format, Wanted{Kind: "album"})
	return hi
}

// ---- words ---------------------------------------------------------------

// words splits a title into folded words. Apostrophes vanish ("don't" is
// "dont"), "&" is "and", every other separator splits.
func words(s string) []string {
	s = textnorm.Fold(s)
	s = strings.NewReplacer("&", " and ", "'", "", "’", "", "`", "", "´", "").Replace(s)
	return strings.FieldsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r <= 0x7f
	})
}

func hasPhrase(toks, phrase string) bool {
	w := words(phrase)
	if len(w) == 0 {
		return false
	}
	return strings.Contains(toks, " "+strings.Join(w, " ")+" ")
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ---- title matching -------------------------------------------------------

type titleMatch struct {
	artist, album bool
	// leftover is the number of words that belong to neither artist, album
	// nor the usual release noise.
	leftover int
}

var (
	reLeadBrackets = regexp.MustCompile(`^(?:\s*[\[\(\{][^\]\)\}]*[\]\)\}])+\s*`)
	reGroup        = regexp.MustCompile(`(?i)\b(?:flac|alac|mp3|aac|web|cd|cdda|vbr|v0|320|256|lossless|ep|single|\d{4})-[a-z0-9]{2,16}\s*$`)
	reBrackets     = regexp.MustCompile(`[\[\(\{][^\]\)\}]*[\]\)\}]`)
)

var noise = setOf(`deluxe expanded edition remastered remaster remastering anniversary limited special bonus tracks track
digipak digipack reissue reissued version japan japanese import original mono stereo cd cdda cdr web vinyl lp rip lossless cue log
flac alac mp3 aac ogg opus m4a wav kbps kbit khz hz bit bits vbr cbr lame itunes qobuz bandcamp tidal amazon digital hires res hi
v0 v2 aps apx scene proper repack internal readnfo nfo dirfix multi disc discs cds the and a of full album albums ost
rutracker retail remixed collectors collector gold platinum super master mastered audio tracks lossy ep single remasters
explicit clean edited censored uncensored dirty explizit unzensiert bereinigt`)

func setOf(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var editionWords = setOf(`deluxe expanded edition remastered remaster anniversary special limited bonus version collectors collector reissue`)

// EditionWords lists the words of a title that name an edition ("deluxe",
// "expanded", "anniversary" ...).
func EditionWords(title string) []string {
	var out []string
	for _, w := range words(title) {
		if editionWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// matchTitle finds the wanted artist and album in a release title.
func matchTitle(w Wanted, title string) titleMatch {
	t := strings.TrimSpace(title)
	t = reLeadBrackets.ReplaceAllString(t, "")
	t = reGroup.ReplaceAllStringFunc(t, func(s string) string {
		i := strings.LastIndex(s, "-")
		return s[:i]
	})
	toks := words(t)

	var m titleMatch
	used := make([]bool, len(toks))
	// Artist: near the start.
	aWords := artistWords(w.Artist)
	artistEnd := 0
	if isVarious(w.Artist) {
		m.artist = true
	} else if s, e, ok := findPhrase(toks, aWords, 0, 3); ok {
		m.artist = true
		artistEnd = e
		mark(used, s, e)
	}
	if !m.artist {
		return m
	}
	// Album: right behind the artist; a few words may sit between them
	// ("Radiohead - 1997 - OK Computer").
	for _, variant := range titleVariants(w.Title) {
		if len(variant) == 0 {
			continue
		}
		if s, e, ok := findPhrase(toks, variant, artistEnd, 3); ok {
			m.album = true
			mark(used, s, e)
			break
		}
	}
	if !m.album {
		return m
	}
	for i, tk := range toks {
		if used[i] || len(tk) < 3 || noise[tk] || isNumber(tk) || reTech.MatchString(tk) {
			continue
		}
		m.leftover++
	}
	return m
}

var reTech = regexp.MustCompile(`^(?:\d+(?:x?cd|bit|bits|khz|hz|kbps|kb|k|lp|disc|cds)|cd\d+|disc\d+)$`)

func isNumber(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func mark(used []bool, s, e int) {
	for i := s; i < e && i < len(used); i++ {
		used[i] = true
	}
}

func isVarious(a string) bool {
	k := strings.Join(words(a), " ")
	return k == "various artists" || k == "various" || k == "va"
}

// artistWords is the artist without a leading "the".
func artistWords(a string) []string {
	w := words(a)
	if len(w) > 1 && w[0] == "the" {
		w = w[1:]
	}
	return w
}

// titleVariants are the ways a wanted title may appear: as is, without
// bracketed parts ("OK Computer (Deluxe)") and without edition words.
func titleVariants(title string) [][]string {
	full := words(title)
	plain := words(reBrackets.ReplaceAllString(title, " "))
	var noEd []string
	for _, w := range plain {
		if !editionWords[w] {
			noEd = append(noEd, w)
		}
	}
	out := [][]string{full}
	if len(plain) > 0 && !equal(plain, full) {
		out = append(out, plain)
	}
	if len(noEd) > 0 && !equal(noEd, plain) {
		out = append(out, noEd)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// findPhrase looks for the words of a phrase in toks, starting at `from`
// and beginning at most `slack` words after it. Words may be split
// differently ("jay z" / "jayz") and small typos are tolerated in longer
// phrases. A leading "the" in the release is ignored.
func findPhrase(toks, phrase []string, from, slack int) (start, end int, ok bool) {
	target := strings.Join(phrase, "")
	if target == "" {
		return 0, 0, false
	}
	tol := len([]rune(target)) / 8
	for s := from; s < len(toks) && s <= from+slack; s++ {
		if toks[s] == "the" && s+1 < len(toks) && (len(phrase) == 0 || phrase[0] != "the") {
			continue
		}
		joined := ""
		for e := s; e < len(toks); e++ {
			joined += toks[e]
			if len([]rune(joined)) > len([]rune(target))+tol {
				break
			}
			if joined == target || (tol > 0 && levenshtein(joined, target) <= tol) {
				return s, e + 1, true
			}
		}
	}
	return 0, 0, false
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// ---- discographies, compilations, live ------------------------------------

type flag struct {
	code string
	// allowed says when the wanted album makes this kind of release fine.
	allowed func(w Wanted) bool
}

var (
	reDiscography = regexp.MustCompile(`(?i)discograph|\bdiscog\b|\bcomplete (?:studio )?(?:albums|collection|works|recordings|discography)\b|\bstudio albums\b|\ball albums\b|\bthe albums\b|\bbox ?set\b|\banthology\b|\bcollection\b|(?:^|[^0-9])(?:19|20)\d\d\s*[-–—~]\s*(?:19|20)\d\d(?:[^0-9]|$)`)
	reCompilation = regexp.MustCompile(`(?i)\bgreatest hits\b|\bbest of\b|\bthe very best\b|\bcompilation\b|\bthe essential\b|\bhits collection\b|\bvarious artists\b|\bva\b|\bsoundtrack\b|\bost\b`)
	reLive        = regexp.MustCompile(`(?i)\blive (?:at|in|from|on|@)\b|[\(\[]live[\)\]]|\bin concert\b|\bunplugged\b|\bbootleg\b|\bsoundboard\b`)
	reKaraoke     = regexp.MustCompile(`(?i)\bkaraoke\b|\btribute\b|\bplayback\b|\binstrumentals?\b|\ba cappella\b|\bin the style of\b`)
)

func flags(title string) []flag {
	var out []flag
	if reDiscography.MatchString(title) {
		out = append(out, flag{Discography, func(w Wanted) bool {
			return wantedHas(w, "discography", "collection", "anthology", "box set", "complete")
		}})
	}
	if reCompilation.MatchString(title) {
		out = append(out, flag{Compilation, func(w Wanted) bool {
			return w.Compilation || wantedHas(w, "greatest hits", "best of", "very best", "compilation", "essential", "collection", "soundtrack", "ost", "various artists")
		}})
	}
	if reLive.MatchString(title) {
		out = append(out, flag{LiveRecording, func(w Wanted) bool {
			return w.Live || wantedHas(w, "live", "in concert", "unplugged", "bootleg", "soundboard")
		}})
	}
	if reKaraoke.MatchString(title) {
		out = append(out, flag{Karaoke, func(w Wanted) bool {
			return wantedHas(w, "karaoke", "tribute", "playback", "instrumental", "instrumentals", "a cappella", "in the style of")
		}})
	}
	return out
}

// wantedHas reports whether title or artist of the wanted album contain one of the phrases.
func wantedHas(w Wanted, phrases ...string) bool {
	toks := " " + strings.Join(words(w.Title+" "+w.Artist), " ") + " "
	for _, p := range phrases {
		if hasPhrase(toks, p) {
			return true
		}
	}
	return false
}
