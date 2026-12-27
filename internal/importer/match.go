package importer

import (
	"cmp"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// Confident is the confidence from which a download is imported without
// asking an admin, provided no track is missing and no file is left over.
const Confident = 0.8

// pairMin is the lowest score at which a file counts as a track.
const pairMin = 0.5

// Track is a track of a MusicBrainz release.
type Track struct {
	Disc, Pos int
	// Total is the number of tracks on its disc.
	Total    int
	Title    string
	LengthMS int
	// ID is the release track ID, Recording the recording ID.
	ID, Recording string
	Credit        []musicbrainz.Credit
	// ISRCs are the codes of the recording.
	ISRCs []string
	// Video marks a music video; it may be without a file.
	Video bool
}

// Tracks flattens the media of a release. On a release of nothing but videos
// no track is marked as one: then they are what is wanted.
func Tracks(rel *musicbrainz.Release) []Track {
	var out []Track
	for _, m := range rel.Media {
		for _, t := range m.Tracks {
			title := t.Title
			if title == "" {
				title = t.Recording.Title
			}
			length := t.Length
			if length == 0 {
				length = t.Recording.Length
			}
			credit := t.ArtistCredit
			if len(credit) == 0 {
				credit = t.Recording.ArtistCredit
			}
			if len(credit) == 0 {
				credit = rel.ArtistCredit
			}
			total := m.TrackCount
			if total == 0 {
				total = len(m.Tracks)
			}
			out = append(out, Track{Disc: max(m.Position, 1), Pos: t.Position, Total: total, Title: title, LengthMS: length, ID: t.ID, Recording: t.Recording.ID, Credit: credit, ISRCs: t.Recording.ISRCs, Video: t.Recording.Video || m.IsVideo()})
		}
	}
	if !slices.ContainsFunc(out, func(t Track) bool { return !t.Video }) {
		for i := range out {
			out[i].Video = false
		}
	}
	return out
}

// Pair says which track a file was matched to.
type Pair struct {
	File, Track int
	Score       float64
}

// dropVideos removes the videos that have no file: they are not missing.
func (m *Match) dropVideos() {
	at := make([]int, len(m.Tracks)) // the new index of a track
	for _, p := range m.Pairs {
		at[p.Track] = 1
	}
	var kept []Track
	for i, t := range m.Tracks {
		if t.Video && at[i] == 0 {
			continue
		}
		at[i] = len(kept)
		kept = append(kept, t)
	}
	m.Tracks = kept
	for i := range m.Pairs {
		m.Pairs[i].Track = at[m.Pairs[i].Track]
	}
}

// songDiscs is the number of discs that have tracks other than videos.
func songDiscs(tracks []Track) int {
	discs := map[int]bool{}
	for _, t := range tracks {
		if !t.Video {
			discs[t.Disc] = true
		}
	}
	return len(discs)
}

// Match is how well the files of a download fit one release.
type Match struct {
	Release *musicbrainz.Release
	Tracks  []Track
	// Pairs has one entry per matched file.
	Pairs []Pair
	// Missing are indexes of tracks without a file, Extra of files without a track.
	Missing, Extra []int
	// Quality is the mean score of the matched pairs, Completeness the share
	// of tracks that have a file, Coverage the share of files that have a track.
	Quality, Completeness, Coverage float64
	// DiscMismatch is set when the files seem to come from another number of discs.
	DiscMismatch bool
	// Confidence is the overall verdict, 0 to 1.
	Confidence float64
	// Prefer ranks releases of equal confidence, higher is better.
	Prefer []int
	// Unproven is set by a caller that found the release by a rough name and
	// has too little to check it with; such a match is never Auto.
	Unproven bool
}

// Complete reports whether every track has a file and every file a track.
func (m Match) Complete() bool { return len(m.Missing) == 0 && len(m.Extra) == 0 && len(m.Pairs) > 0 }

// Auto reports whether the import needs no human decision: every track has
// a file, every file a track, the number of discs fits and the files are
// close enough.
func (m Match) Auto() bool {
	return m.Complete() && !m.DiscMismatch && !m.Unproven && m.Confidence >= Confident
}

// FileOf returns the pair of a track, if it has a file.
func (m Match) FileOf(track int) (Pair, bool) {
	for _, p := range m.Pairs {
		if p.Track == track {
			return p, true
		}
	}
	return Pair{}, false
}

// durationScore compares lengths: within 2 seconds (or 1 %) is perfect,
// then the score falls to 0 at three times the tolerance of 5 seconds (or 3 %).
func durationScore(fileMS, trackMS int) float64 {
	if fileMS <= 0 || trackMS <= 0 {
		return -1 // unknown
	}
	d := math.Abs(float64(fileMS - trackMS))
	if d <= 2000 || d <= 0.01*float64(trackMS) {
		return 1
	}
	tol := math.Max(5000, 0.03*float64(trackMS))
	switch {
	case d <= tol:
		return 1 - 0.5*(d-2000)/(tol-2000)
	case d <= 3*tol:
		return 0.5 * (1 - (d-tol)/(2*tol))
	}
	return 0
}

// titleScore compares two titles: 1 for the same words, 0.85 when one is the
// other plus a bracket or suffix ("Airbag" and "Airbag (Remastered)"),
// otherwise the share of shared letter pairs.
func titleScore(a, b string) float64 {
	best := 0.0
	for _, x := range variants(a) {
		for _, y := range variants(b) {
			best = max(best, titleSim(x, y))
		}
	}
	return best
}

func variants(s string) []string {
	out := []string{fold(s)}
	if i := strings.IndexAny(s, "([{"); i > 0 {
		if v := fold(s[:i]); v != "" && v != out[0] {
			out = append(out, v)
		}
	}
	// "Schaeferhund" and "Schäferhund" are the same word.
	for _, v := range []string{s, strings.TrimSpace(strings.SplitN(s, "(", 2)[0])} {
		if w := fold(digraphs.Replace(strings.ToLower(v))); w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

var digraphs = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

func titleSim(a, b string) float64 {
	switch {
	case a == "" || b == "":
		return 0
	case a == b:
		return 1
	case strings.HasPrefix(a, b+" ") || strings.HasPrefix(b, a+" "):
		return 0.85
	}
	return dice(a, b)
}

func dice(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	if len(ra) < 2 || len(rb) < 2 {
		return 0
	}
	grams := map[[2]rune]int{}
	for i := 0; i+1 < len(ra); i++ {
		grams[[2]rune{ra[i], ra[i+1]}]++
	}
	shared := 0
	for i := 0; i+1 < len(rb); i++ {
		g := [2]rune{rb[i], rb[i+1]}
		if grams[g] > 0 {
			grams[g]--
			shared++
		}
	}
	return 2 * float64(shared) / float64(len(ra)-1+len(rb)-1)
}

// titles are the ways the title of a file may read: its tag, its name, and both
// without what scene names put around a title (see cleanTitles). rel and its
// tracks tell which artists and album that may be.
func titles(f File, rel *musicbrainz.Release, tracks []Track) []string {
	var artists []string
	add := func(name string) {
		if k := nameKey(name); k != "" && !slices.Contains(artists, k) {
			artists = append(artists, k)
		}
	}
	credit := func(cs []musicbrainz.Credit) {
		add(musicbrainz.CreditName(cs))
		for _, c := range cs {
			add(c.Name)
			add(c.Artist.Name)
		}
	}
	credit(rel.ArtistCredit)
	for _, t := range tracks {
		credit(t.Credit)
	}
	add(f.Artist)
	add(f.AlbumArtist)
	album := nameKey(rel.Title)
	known := map[string]bool{}
	for _, t := range tracks {
		known[nameKey(t.Title)] = true
	}

	name := f.NameTitle()
	out := []string{f.Title, name}
	// The whole name, so that a number that is the artist or title isn't lost.
	base := strings.TrimSuffix(filepath.Base(f.Rel), filepath.Ext(f.Rel))
	out = append(out, cleanTitles(f.Title, artists, album, known, false)...)
	return append(out, cleanTitles(base, artists, album, known, true)...)
}

// pairScore rates a file against a track: title 50 %, length 30 %, track
// number 20 %. A part that is unknown on either side is left out. names are
// the titles the file may have. exact is the length of the longest of them
// that is the track's title as written, to tell "Song" from "Song (Remix)"
// when both score the same.
func pairScore(f File, names []string, t Track) (score float64, exact int) {
	var sum, weight float64
	// The tag wins, but a good file name saves a file with a wrong or missing tag.
	title, want := 0.0, fold(t.Title)
	for _, n := range names {
		title = max(title, titleScore(n, t.Title))
		if want != "" && fold(n) == want {
			exact = len(want)
		}
	}
	sum += 0.5 * title
	weight += 0.5
	if d := durationScore(f.DurationMS, t.LengthMS); d >= 0 {
		sum += 0.3 * d
		weight += 0.3
	}
	if f.Track > 0 {
		same := 0.0
		if f.Track == t.Pos && (f.Disc == 0 || f.Disc == t.Disc) {
			same = 1
		}
		sum += 0.2 * same
		weight += 0.2
	}
	return sum / weight, exact
}

// Evaluate matches files to the tracks of a release. Every track gets at
// most one file and every file at most one track; the best pairs win, songs
// before videos. Videos without a file are left out of the match.
func Evaluate(files []File, rel *musicbrainz.Release) Match {
	m := Match{Release: rel, Tracks: Tracks(rel)}
	if len(files) == 0 || len(m.Tracks) == 0 {
		m.Extra = seq(len(files))
		m.dropVideos()
		m.Missing = seq(len(m.Tracks))
		m.Prefer = Prefer(rel, files)
		return m
	}
	type cand struct {
		f, t  int
		s     float64
		exact int
	}
	var cands []cand
	for i, f := range files {
		names := titles(f, rel, m.Tracks)
		for j, t := range m.Tracks {
			if s, exact := pairScore(f, names, t); s >= pairMin {
				cands = append(cands, cand{i, j, s, exact})
			}
		}
	}
	slices.SortStableFunc(cands, func(a, b cand) int {
		// A video must not take the file of a song with the same title.
		if av, bv := m.Tracks[a.t].Video, m.Tracks[b.t].Video; av != bv {
			if av {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(b.s, a.s); c != 0 {
			return c
		}
		if c := cmp.Compare(b.exact, a.exact); c != 0 {
			return c
		}
		if c := cmp.Compare(a.t, b.t); c != 0 {
			return c
		}
		return cmp.Compare(a.f, b.f)
	})
	usedF, usedT := make([]bool, len(files)), make([]bool, len(m.Tracks))
	var sum float64
	for _, c := range cands {
		if usedF[c.f] || usedT[c.t] {
			continue
		}
		usedF[c.f], usedT[c.t] = true, true
		m.Pairs = append(m.Pairs, Pair{File: c.f, Track: c.t, Score: c.s})
		sum += c.s
	}
	slices.SortFunc(m.Pairs, func(a, b Pair) int { return cmp.Compare(a.Track, b.Track) })
	for i, u := range usedF {
		if !u {
			m.Extra = append(m.Extra, i)
		}
	}
	// A download of the CD alone is fine when the other discs are videos.
	songsOn := songDiscs(m.Tracks)
	m.dropVideos()
	usedT = make([]bool, len(m.Tracks))
	for _, p := range m.Pairs {
		usedT[p.Track] = true
	}
	for j, u := range usedT {
		if !u {
			m.Missing = append(m.Missing, j)
		}
	}
	n := float64(len(m.Pairs))
	if n > 0 {
		m.Quality = sum / n
	}
	m.Completeness = n / float64(len(m.Tracks))
	m.Coverage = n / float64(len(files))
	m.Confidence = m.Quality * m.Completeness * m.Coverage

	if d := fileDiscs(files); d > 0 && d != len(rel.Media) && d != songsOn {
		m.DiscMismatch = true
		m.Confidence *= 0.9
	}
	m.Prefer = Prefer(rel, files)
	return m
}

func seq(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// fileDiscs is the number of discs the tags and folders of the files tell, 0 when unknown.
func fileDiscs(files []File) int {
	n := 0
	for _, f := range files {
		n = max(n, f.Disc)
	}
	return n
}

// Prefer ranks releases that fit equally well. Earlier entries weigh more:
// the release the files are tagged with, explicit over unknown over clean
// (the audio edition; covers are chosen separately and stay logo-free),
// official, without videos, a medium people rip (CD, digital), worldwide
// releases, then the earliest.
func Prefer(rel *musicbrainz.Release, files []File) []int {
	tagged := 0
	for _, f := range files {
		if f.AlbumMBID != "" && strings.EqualFold(f.AlbumMBID, rel.ID) {
			tagged++
		}
	}
	p := []int{0}
	if len(files) > 0 && tagged*2 > len(files) {
		p[0] = 1
	}
	p = append(p, edition.OfDisambiguation(rel.Disambiguation).Rank())
	if strings.EqualFold(rel.Status, "Official") {
		p = append(p, 1)
	} else {
		p = append(p, 0)
	}
	if rel.HasVideos() {
		p = append(p, 0)
	} else {
		p = append(p, 1)
	}
	p = append(p, mediumRank(rel))
	switch rel.Country {
	case "XW":
		p = append(p, 2)
	case "XE", "US", "GB", "DE":
		p = append(p, 1)
	default:
		p = append(p, 0)
	}
	return p
}

func mediumRank(rel *musicbrainz.Release) int {
	for _, m := range rel.Media {
		switch strings.ToLower(m.Format) {
		case "cd", "digital media", "hdcd", "sacd":
			return 2
		case "vinyl", "12\" vinyl", "7\" vinyl", "cassette":
			return 0
		}
	}
	return 1
}

// Better reports whether a is a better match than b: higher confidence, and
// among nearly equal ones the preferred release, then the earlier date.
func Better(a, b Match) bool {
	if math.Abs(a.Confidence-b.Confidence) > 0.02 {
		return a.Confidence > b.Confidence
	}
	if c := slices.Compare(b.Prefer, a.Prefer); c != 0 {
		return c < 0
	}
	if a.Confidence != b.Confidence {
		return a.Confidence > b.Confidence
	}
	if a.Release.Date != b.Release.Date && a.Release.Date != "" && b.Release.Date != "" {
		return a.Release.Date < b.Release.Date
	}
	return a.Release.ID < b.Release.ID
}

// Rank sorts matches, best first.
func Rank(ms []Match) {
	slices.SortStableFunc(ms, func(a, b Match) int {
		switch {
		case Better(a, b):
			return -1
		case Better(b, a):
			return 1
		}
		return 0
	})
}

// Rough is a first guess about how a release fits n files, from the track
// counts alone; lower is closer. It picks which releases are worth looking up.
// The files may include the audio of videos or not.
func Rough(rel musicbrainz.Release, files int) int {
	return int(min(math.Abs(float64(rel.Songs()-files)), math.Abs(float64(rel.Tracks()-files))))
}

// Signature is the layout of a release: the track counts of its media.
func Signature(rel musicbrainz.Release) string {
	var b strings.Builder
	for _, m := range rel.Media {
		b.WriteString(strconv.Itoa(m.TrackCount))
		b.WriteByte(',')
	}
	return b.String()
}
