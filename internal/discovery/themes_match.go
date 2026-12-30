package discovery

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Matching of themes against the genres of the library.
//
// The genres of a library are few (a few hundred distinct tags, even for
// 70,000 tracks), so a theme is matched in two steps. First every distinct
// genre tag (of tracks and albums) and every artist is scored for the theme in
// memory: how much of what is known about it speaks for the theme (see
// profile). Then one SQL query joins these scores to the tracks and selects
// those that fit (see themeScore), or whose title or year fits an occasion or
// decade theme.

const (
	// minGenreWeight: an artist genre counts fully from this weight on
	// (relative to the artist's top tag); below, it counts for less, and it
	// makes no ready-made playlist and no label.
	minGenreWeight = 0.5
	// fullThemeShare: a tag or artist fits a theme fully when this much of its
	// genres belongs to it.
	fullThemeShare = 0.5
	// weakQuality is how much a genre counts for a theme that it only has as a
	// modifier ("folk metal" for folk).
	weakQuality = 0.5
	// nearGenreDoubt is how much a genre of the same family as the theme, or
	// one that no theme knows, speaks against it; a genre of another family
	// counts 1.
	nearGenreDoubt = 0.25
	// The weights of the track's tag and of its artist in the fit of a track
	// when both are known (tags of files are often crude, so the artist is
	// worth slightly more), and of the tag when the artist is unknown.
	tagFitShare    = 0.45
	artistFitShare = 0.55
	tagOnlyFit     = 0.9
	// The fit of a matching title or year of an occasion or decade theme.
	titleFit = 0.8
	yearFit  = 0.9
	// minThemeFit is the fit a track needs to be in a theme; tracks from
	// goodThemeFit on are preferred, the others only fill a short playlist up to
	// themeFillSize.
	minThemeFit  = 0.4
	goodThemeFit = 0.55
	// minTagEstimate: tracks of tags with this score count in estimates.
	minTagEstimate = 0.5
	// vocabTTL is how long the genre vocabulary of the library is reused by
	// the read-only calls (preview, suggestions).
	vocabTTL = 30 * time.Second
	// minSuggestionTracks: a catalogue theme is suggested from this many
	// matching tracks on.
	minSuggestionTracks = 15
	maxSuggestions      = 12
	maxPreviewTerms     = 8
	maxThemeTerms       = 6
)

// vocabTag is one genre of a tag string, with its words.
type vocabTag struct {
	label string
	words []string
}

// vocabLocal is a distinct genre tag of tracks or albums (lower case, as
// stored) with the number of tracks that carry it.
type vocabLocal struct {
	raw  string
	n    int
	tags []vocabTag
}

// vocabArtist is an artist with genres, its number of tracks and the genres.
type vocabArtist struct {
	id     int64
	n      int
	genres []artistGenre
}

// artistGenre is a genre of an artist: an index into vocab.names and the
// weight relative to the artist's top tag (the best of all sources).
type artistGenre struct {
	name   int
	weight float64
}

// vocabName is a distinct genre name of artists with its words.
type vocabName struct {
	name  string
	words []string
}

// vocab is what the genres of the library look like.
type vocab struct {
	at     time.Time
	local  []vocabLocal
	names  []vocabName
	artist []vocabArtist
	nameID map[string]int
	// strong caches strongBy by the words of a genre.
	strong sync.Map
}

// addArtist adds an artist with its number of tracks and its genres.
func (v *vocab) addArtist(id int64, n int, genres []string, weights []float64) {
	if v.nameID == nil {
		v.nameID = map[string]int{}
	}
	a := vocabArtist{id: id, n: n}
	for i, g := range genres {
		k, ok := v.nameID[g]
		if !ok {
			ws := words(g)
			if len(ws) == 0 {
				continue
			}
			k = len(v.names)
			v.names = append(v.names, vocabName{name: g, words: ws})
			v.nameID[g] = k
		}
		a.genres = append(a.genres, artistGenre{name: k, weight: weights[i]})
	}
	if len(a.genres) > 0 {
		v.artist = append(v.artist, a)
	}
}

// loadVocab reads the genre vocabulary: two grouped scans of tracks and
// albums and the genres of the artists, one row per artist.
func (e *Engine) loadVocab(ctx context.Context) (*vocab, error) {
	v := &vocab{at: e.now()}
	counts := map[string]int{}
	rows, err := e.pool.Query(ctx, `SELECT lower(genre), count(*)::int FROM tracks WHERE genre IS NOT NULL AND genre <> '' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g string
		var n int
		if err := rows.Scan(&g, &n); err != nil {
			rows.Close()
			return nil, err
		}
		counts[g] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The albums stand in for tracks without a tag of their own, so the
	// larger of the two numbers is the estimate.
	rows, err = e.pool.Query(ctx, `SELECT lower(genre), coalesce(sum(track_count), 0)::int FROM albums WHERE genre IS NOT NULL AND genre <> '' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g string
		var n int
		if err := rows.Scan(&g, &n); err != nil {
			rows.Close()
			return nil, err
		}
		counts[g] = max(counts[g], n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for raw, n := range counts {
		vl := vocabLocal{raw: raw, n: n}
		for _, g := range splitGenres(raw) {
			if ws := words(g); len(ws) > 0 {
				vl.tags = append(vl.tags, vocabTag{label: titleCase(g), words: ws})
			}
		}
		if len(vl.tags) > 0 {
			v.local = append(v.local, vl)
		}
	}
	sort.Slice(v.local, func(i, j int) bool { return v.local[i].raw < v.local[j].raw })

	// "Various Artists" is no artist with a genre.
	rows, err = e.pool.Query(ctx, `
		SELECT g.artist_id, tc.n, array_agg(g.name ORDER BY g.name), array_agg(g.weight ORDER BY g.name)
		  FROM (SELECT artist_id, name, max(weight)::float8 AS weight FROM artist_genres GROUP BY artist_id, name) g
		  JOIN (SELECT artist_id, count(*)::int AS n FROM tracks GROUP BY artist_id) tc ON tc.artist_id = g.artist_id
		  JOIN artists ar ON ar.id = g.artist_id
		 WHERE ar.name_key <> 'various artists'
		 GROUP BY g.artist_id, tc.n
		 ORDER BY g.artist_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		var names []string
		var weights []float64
		if err := rows.Scan(&id, &n, &names, &weights); err != nil {
			return nil, err
		}
		v.addArtist(id, n, names, weights)
	}
	return v, rows.Err()
}

// cachedVocab is loadVocab for the read-only calls: the answer of the last 30
// seconds is reused, so a person typing a theme doesn't scan the library on
// every key.
func (e *Engine) cachedVocab(ctx context.Context) (*vocab, error) {
	e.vocabMu.Lock()
	defer e.vocabMu.Unlock()
	// A clock that stands still (tests) never reuses the answer.
	if v := e.vocabCache; v != nil && e.now().After(v.at) && e.now().Sub(v.at) < vocabTTL {
		return v, nil
	}
	v, err := e.loadVocab(ctx)
	if err != nil {
		return nil, err
	}
	e.vocabCache = v
	return v, nil
}

// ---- scoring ----

// quality is how much a genre (its words) speaks for the theme with these
// terms: 1 fully, weakQuality when a term is only a modifier of the genre (or
// the genre is in Weak), 0 not at all.
func (th theme) quality(terms []term, ws []string) float64 {
	head := len(genreHead(ws))
	matched, strong := false, false
	for _, t := range terms {
		if end, ok := t.find(ws); ok {
			matched = true
			if th.modifier || end >= head {
				strong = true
				break
			}
		}
	}
	switch {
	case !matched:
		return 0
	case strong && !anyMatches(th.weak, ws):
		return 1
	}
	return weakQuality
}

// autoThemes are the genre themes of the catalogue (not the occasions and
// moods); they tell the families of genres apart.
var autoThemes = sync.OnceValue(func() []theme {
	var out []theme
	for _, d := range themeCatalog {
		if !d.NoAuto {
			out = append(out, themeFromDef(d, d.EN))
		}
	}
	return out // fewer than 64: they are bits of a set
})

// strongBy is the set of genre themes that match a genre fully.
func (v *vocab) strongBy(ws []string) uint64 {
	key := strings.Join(ws, " ")
	if s, ok := v.strong.Load(key); ok {
		return s.(uint64)
	}
	var set uint64
	for i, th := range autoThemes() {
		if !anyMatches(th.Exclude, ws) && th.quality(th.Terms, ws) == 1 {
			set |= 1 << i
		}
	}
	v.strong.Store(key, set)
	return set
}

// genreClass is what a genre means for a theme: how much it speaks for it (q)
// and how much it weighs in the share of a list of genres (d).
type genreClass struct{ q, d float64 }

// classify judges a genre for a theme. family is the set of genre themes that
// match the theme's own terms: their genres are relatives, the genres of the
// other themes are foreign.
func (v *vocab) classify(th theme, terms []term, family uint64, ws []string) genreClass {
	if anyMatches(th.Exclude, ws) {
		return genreClass{0, 1}
	}
	if q := th.quality(terms, ws); q > 0 {
		return genreClass{q, 1}
	}
	if s := v.strongBy(ws); s != 0 && s&family == 0 {
		return genreClass{0, 1}
	}
	return genreClass{0, nearGenreDoubt}
}

// profile adds up the genres of a tag or an artist for a theme.
type profile struct {
	num, den     float64
	best, weight float64 // the best quality and weight of a matching genre
	evidence     bool    // a genre speaks for or against the theme
}

func (p *profile) add(c genreClass, weight float64) {
	p.num += weight * c.q
	p.den += weight * c.d
	if c.q > 0 {
		p.best = max(p.best, c.q)
		p.weight = max(p.weight, weight)
	}
	p.evidence = p.evidence || c.d == 1
}

// result is the score (0..1) and, for comparing themes, the share of matching
// genres without the limit at fullThemeShare; both are lowered when only weak
// or lightly weighted genres match. known is false when the genres say
// nothing about the theme.
func (p profile) result() (score, share float64, known bool) {
	if !p.evidence {
		return 0, 0, false
	}
	if p.num == 0 {
		return 0, 0, true
	}
	share = p.num / p.den
	f := p.best * min(1, p.weight/minGenreWeight)
	return min(1, share/fullThemeShare) * f, share * f, true
}

// artistFit is the score and share of an artist for a theme.
type artistFit struct{ score, share float64 }

// genreMatch is what a theme matches in the vocabulary.
type genreMatch struct {
	// raw are the genre tags of tracks and albums (lower case, as stored)
	// that carry a matching genre; exclude those that carry an excluded one.
	raw, exclude []string
	// tags and artists are the scores of the tags and artists whose genres say
	// something about the theme, 0 included: unknown ones are absent.
	tags    map[string]float64
	artists map[int64]artistFit
	// artistMatched says that an artist has a matching genre.
	artistMatched bool
	// labels are the matched genres with an estimate of their tracks.
	labels map[string]int
	// rawLabel is the first matched genre of a raw tag, artistLabel the
	// heaviest one of an artist.
	rawLabel    map[string]string
	artistLabel map[int64]string
	// est estimates the number of matching tracks (not counting titles and years).
	est int
}

func (g *genreMatch) empty() bool { return len(g.raw) == 0 && !g.artistMatched }

// match finds what the theme matches. A free-text theme whose phrase matches
// nothing tries its words one by one.
func (v *vocab) match(th theme) *genreMatch {
	gm := v.matchTerms(th, th.Terms)
	if gm.empty() && len(th.Words) > 0 {
		gm = v.matchTerms(th, th.Words)
	}
	return gm
}

func (v *vocab) matchTerms(th theme, terms []term) *genreMatch {
	gm := &genreMatch{tags: map[string]float64{}, artists: map[int64]artistFit{}, labels: map[string]int{},
		rawLabel: map[string]string{}, artistLabel: map[int64]string{}}
	if len(terms) == 0 {
		return gm
	}
	var family uint64
	for _, t := range terms {
		family |= v.strongBy(t.words)
	}
	local := map[string]int{}
	estLocal := 0
	for _, vl := range v.local {
		excluded := false
		var p profile
		var hit []vocabTag
		for _, tag := range vl.tags {
			excluded = excluded || anyMatches(th.Exclude, tag.words)
			c := v.classify(th, terms, family, tag.words)
			p.add(c, 1)
			if c.q > 0 {
				hit = append(hit, tag)
			}
		}
		if excluded {
			gm.exclude = append(gm.exclude, vl.raw)
			continue
		}
		score, _, known := p.result()
		if known {
			gm.tags[vl.raw] = score
		}
		if len(hit) == 0 {
			continue
		}
		gm.raw = append(gm.raw, vl.raw)
		gm.rawLabel[vl.raw] = hit[0].label
		if score >= minTagEstimate {
			estLocal += vl.n
		}
		for _, tag := range hit {
			local[strings.ToLower(tag.label)] += vl.n
		}
	}

	// Every distinct name is judged once.
	classes := make([]genreClass, len(v.names))
	for i, n := range v.names {
		classes[i] = v.classify(th, terms, family, n.words)
	}
	estArtist := 0
	artist := map[string]int{}
	for _, va := range v.artist {
		var p profile
		for _, g := range va.genres {
			p.add(classes[g.name], g.weight)
		}
		score, share, known := p.result()
		if !known {
			continue
		}
		gm.artists[va.id] = artistFit{score, share}
		if p.num == 0 {
			continue
		}
		gm.artistMatched = true
		if score >= goodThemeFit {
			estArtist += va.n
		}
		heaviest := 0.0
		for _, g := range va.genres {
			if classes[g.name].q == 0 {
				continue
			}
			name := v.names[g.name].name
			if g.weight > heaviest {
				heaviest, gm.artistLabel[va.id] = g.weight, titleCase(name)
			}
			if score >= minThemeFit && g.weight >= minGenreWeight {
				artist[name] += va.n
			}
		}
	}
	for k, n := range local {
		gm.labels[k] = n
	}
	for name, n := range artist {
		gm.labels[name] = max(gm.labels[name], n)
	}
	gm.est = max(estLocal, estArtist)
	return gm
}

// topLabels returns the matched genres as display labels, most tracks first.
func (g *genreMatch) topLabels(limit int) []themeTerm {
	out := make([]themeTerm, 0, len(g.labels))
	for k, n := range g.labels {
		out = append(out, themeTerm{Label: titleCase(k), Tracks: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tracks != out[j].Tracks {
			return out[i].Tracks > out[j].Tracks
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// themeJoin and themeWhere select the tracks of a theme. Parameters: $1 and $2
// the genre tags of tracks and albums with their scores, $3 and $4 the artists
// with theirs, $5 regular expression for titles (empty = none), $6 and $7 first
// and last year (0 = none), $8 excluded genre tags. It provides t (track), al
// (album) and the scores of the track's tag (own), the album's tag (alb) and
// the artist (art), NULL when unknown.
const themeJoin = `
	  FROM tracks t
	  JOIN albums al ON al.id = t.album_id
	  LEFT JOIN unnest($1::text[], $2::float8[]) AS own(raw, s) ON own.raw = lower(t.genre)
	  LEFT JOIN unnest($1::text[], $2::float8[]) AS alb(raw, s) ON alb.raw = lower(al.genre)
	  LEFT JOIN unnest($3::bigint[], $4::float8[]) AS art(id, s) ON art.id = t.artist_id`

// themeScore is the fit of a track, 0..1, from the columns of themeJoin: the
// score of its tag (the album's when it has none) and of its artist, or what a
// title or year match is worth, whichever is greater.
var themeScore = fmt.Sprintf(`greatest(
		CASE WHEN coalesce(own.s, alb.s) IS NULL THEN coalesce(art.s, 0)
		     WHEN art.s IS NULL THEN %g * coalesce(own.s, alb.s)
		     ELSE %g * coalesce(own.s, alb.s) + %g * art.s END,
		CASE WHEN $5 <> '' AND t.title ~* $5 THEN %g ELSE 0 END,
		CASE WHEN $6 > 0 AND coalesce(t.year, al.year) BETWEEN $6 AND $7 THEN %g ELSE 0 END)::float8`,
	tagOnlyFit, tagFitShare, artistFitShare, titleFit, yearFit)

// themeWhere is the condition of themeFrom.
var themeWhere = fmt.Sprintf(`
	 WHERE %s >= %g
	   AND NOT (coalesce(lower(t.genre) = ANY($8), false) OR coalesce(lower(al.genre) = ANY($8), false))`, themeScore, minThemeFit)

// themeFrom is themeJoin and themeWhere.
var themeFrom = themeJoin + themeWhere

// args are the parameters $1..$8 of themeFrom.
func (g *genreMatch) args(th theme) []any {
	tags, tagScores := make([]string, 0, len(g.tags)), make([]float64, 0, len(g.tags))
	for raw, s := range g.tags {
		tags, tagScores = append(tags, raw), append(tagScores, s)
	}
	ids, idScores := make([]int64, 0, len(g.artists)), make([]float64, 0, len(g.artists))
	for id, a := range g.artists {
		ids, idScores = append(ids, id), append(idScores, a.score)
	}
	return []any{tags, tagScores, ids, idScores, th.TitleSQL, th.YearFrom, th.YearTo, nonNil(g.exclude)}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// selective reports whether the theme can match anything at all.
func (g *genreMatch) selective(th theme) bool {
	return !g.empty() || th.TitleSQL != "" || th.YearFrom > 0
}

// themeTerm is a matched genre with its number of tracks.
type themeTerm struct {
	Label  string `json:"label"`
	Tracks int    `json:"tracks"`
}

// ThemePreview tells what a typed theme would match, without making a playlist.
type ThemePreview struct {
	Query       string      `json:"query"`
	Name        string      `json:"name"`
	ThemeKey    *string     `json:"themeKey"`
	Icon        string      `json:"icon"`
	Terms       []themeTerm `json:"terms"`
	TrackCount  int         `json:"trackCount"`
	ArtistCount int         `json:"artistCount"`
}

// PreviewTheme resolves a typed theme and counts what it matches. It uses the
// cached genre vocabulary and one counting query, so it is fast enough to be
// called while a person types.
func (e *Engine) PreviewTheme(ctx context.Context, query, lang string) (ThemePreview, error) {
	query, err := cleanQuery(query)
	if err != nil {
		return ThemePreview{}, err
	}
	th := resolveTheme(query)
	v, err := e.cachedVocab(ctx)
	if err != nil {
		return ThemePreview{}, err
	}
	gm := v.match(th)
	p := ThemePreview{Query: query, Name: th.displayName(lang), Icon: themeIcon(th.Key, th.Query), Terms: []themeTerm{}}
	if th.Key != "" {
		key := th.Key
		p.ThemeKey = &key
	}
	if !gm.selective(th) {
		return p, nil
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*)::int, count(DISTINCT t.artist_id)::int`+themeFrom, gm.args(th)...).
		Scan(&p.TrackCount, &p.ArtistCount); err != nil {
		return p, err
	}
	p.Terms = gm.topLabels(maxPreviewTerms)
	if th.YearFrom > 0 && len(p.Terms) == 0 {
		p.Terms = []themeTerm{{Label: decadeLabel(th), Tracks: p.TrackCount}}
	}
	return p, nil
}

func decadeLabel(th theme) string {
	return strconv.Itoa(th.YearFrom) + "s"
}

// displayName is the name of the theme in the language: the catalogue name,
// or the typed text with capital letters.
func (th theme) displayName(lang string) string {
	if th.Key != "" {
		return th.def.Name(lang)
	}
	return titleCase(th.Query)
}

// ThemeSuggestion is a catalogue theme offered as a chip.
type ThemeSuggestion struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	NameDE string `json:"nameDe"`
	NameEN string `json:"nameEn"`
	Icon   string `json:"icon"`
}

// suggestThemes lists up to 12 catalogue themes that have at least 15 tracks
// in the library: Metal and Kinderlieder first when present, then the ones
// with the most tracks.
func (e *Engine) suggestThemes(ctx context.Context, lang string) ([]ThemeSuggestion, error) {
	v, err := e.cachedVocab(ctx)
	if err != nil {
		return nil, err
	}
	type found struct {
		def themeDef
		n   int
	}
	var list []found
	for _, d := range themeCatalog {
		th := themeFromDef(d, d.EN)
		gm := v.match(th)
		n := gm.est
		if th.TitleSQL != "" || th.YearFrom > 0 {
			// Titles and years are not in the vocabulary: count them.
			if err := e.pool.QueryRow(ctx, `SELECT count(*)::int`+themeFrom, gm.args(th)...).Scan(&n); err != nil {
				return nil, err
			}
		}
		if n >= minSuggestionTracks {
			list = append(list, found{d, n})
		}
	}
	prio := func(key string) int {
		for i, k := range priorityThemes {
			if k == key {
				return i
			}
		}
		return len(priorityThemes)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if pi, pj := prio(list[i].def.Key), prio(list[j].def.Key); pi != pj {
			return pi < pj
		}
		return list[i].n > list[j].n
	})
	out := make([]ThemeSuggestion, 0, maxSuggestions)
	for _, f := range list[:min(len(list), maxSuggestions)] {
		out = append(out, ThemeSuggestion{Key: f.def.Key, Name: f.def.Name(lang), NameDE: f.def.DE, NameEN: f.def.EN, Icon: f.def.Icon})
	}
	return out, nil
}
