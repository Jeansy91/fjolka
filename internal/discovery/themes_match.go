package discovery

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Matching of themes against the genres of the library.
//
// The genres of a library are few (a few hundred distinct tags, even for
// 70,000 tracks), so a theme is matched in two steps. First the distinct
// genre strings (the tags of tracks and albums, split into their genres, and
// the genres of artists) are matched against the terms of the theme in
// memory; that gives the list of strings that belong to the theme. Then one
// SQL query selects the tracks that carry one of them (or whose artist does,
// or whose title or year fits an occasion or decade theme). The expression
// indexes of migration 0024 serve the second step.

const (
	// minGenreWeight: an artist genre counts for a track from this weight on
	// (relative to the artist's top tag).
	minGenreWeight = 0.5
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

type artistTracks struct {
	id int64
	n  int
}

// vocabArtist is a genre name of artists with the artists and their number
// of tracks.
type vocabArtist struct {
	name    string
	words   []string
	artists []artistTracks
}

// vocab is what the genres of the library look like.
type vocab struct {
	at     time.Time
	local  []vocabLocal
	artist []vocabArtist
}

// loadVocab reads the genre vocabulary: two grouped scans of tracks and
// albums and the artist genres that count.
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

	rows, err = e.pool.Query(ctx, `
		SELECT g.name, g.artist_id, tc.n
		  FROM (SELECT artist_id, name, max(weight) AS weight FROM artist_genres GROUP BY artist_id, name) g
		  JOIN (SELECT artist_id, count(*)::int AS n FROM tracks GROUP BY artist_id) tc ON tc.artist_id = g.artist_id
		  JOIN artists ar ON ar.id = g.artist_id
		 WHERE g.weight >= $1 AND ar.name_key <> 'various artists'
		 ORDER BY g.name, g.artist_id`, minGenreWeight)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var at artistTracks
		if err := rows.Scan(&name, &at.id, &at.n); err != nil {
			return nil, err
		}
		if k := len(v.artist); k == 0 || v.artist[k-1].name != name {
			ws := words(name)
			if len(ws) == 0 {
				continue
			}
			v.artist = append(v.artist, vocabArtist{name: name, words: ws})
		}
		last := &v.artist[len(v.artist)-1]
		if last.name == name {
			last.artists = append(last.artists, at)
		}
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

// genreMatch is what a theme matches in the vocabulary.
type genreMatch struct {
	// raw are the genre tags of tracks and albums (lower case, as stored)
	// that carry a matching genre; exclude those that carry an excluded one.
	raw, exclude []string
	// artist are the names of matching artist genres.
	artist []string
	// labels are the matched genres with an estimate of their tracks.
	labels map[string]int
	// rawLabel is the first matched genre of a raw tag.
	rawLabel map[string]string
	// est estimates the number of matching tracks (not counting titles and years).
	est int
}

func (g *genreMatch) empty() bool { return len(g.raw) == 0 && len(g.artist) == 0 }

// match finds what the theme matches. A free-text theme whose phrase matches
// nothing tries its words one by one.
func (v *vocab) match(th theme) *genreMatch {
	gm := v.matchTerms(th.Terms, th.Exclude)
	if gm.empty() && len(th.Words) > 0 {
		gm = v.matchTerms(th.Words, th.Exclude)
	}
	return gm
}

func (v *vocab) matchTerms(terms, exclude []term) *genreMatch {
	gm := &genreMatch{labels: map[string]int{}, rawLabel: map[string]string{}}
	if len(terms) == 0 {
		return gm
	}
	local := map[string]int{}
	estLocal := 0
	for _, vl := range v.local {
		excluded := false
		var hit []vocabTag
		for _, tag := range vl.tags {
			if anyMatches(exclude, tag.words) {
				excluded = true
			}
			if anyMatches(terms, tag.words) {
				hit = append(hit, tag)
			}
		}
		if excluded {
			gm.exclude = append(gm.exclude, vl.raw)
			continue
		}
		if len(hit) == 0 {
			continue
		}
		gm.raw = append(gm.raw, vl.raw)
		gm.rawLabel[vl.raw] = hit[0].label
		estLocal += vl.n
		for _, tag := range hit {
			local[strings.ToLower(tag.label)] += vl.n
			if _, ok := gm.labels[strings.ToLower(tag.label)]; !ok {
				gm.labels[strings.ToLower(tag.label)] = 0
			}
		}
	}
	seen := map[int64]bool{}
	estArtist := 0
	artist := map[string]int{}
	for _, va := range v.artist {
		if anyMatches(exclude, va.words) || !anyMatches(terms, va.words) {
			continue
		}
		gm.artist = append(gm.artist, va.name)
		n := 0
		for _, at := range va.artists {
			n += at.n
			if !seen[at.id] {
				seen[at.id] = true
				estArtist += at.n
			}
		}
		artist[va.name] = n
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

// themeJoin and themeWhere select the tracks of a theme. Parameters: $1 matching genre
// tags of tracks and albums, $2 matching artist genre names, $3 regular
// expression for titles (” = none), $4 and $5 first and last year (0 = none),
// $6 excluded genre tags. It provides t (track), al (album) and ag (the
// artist's best matching genre: w, gname).
const themeJoin = `
	  FROM tracks t
	  JOIN albums al ON al.id = t.album_id
	  LEFT JOIN (SELECT g.artist_id, max(g.weight) AS w, (array_agg(g.name ORDER BY g.weight DESC, g.name))[1] AS gname
	               FROM artist_genres g JOIN artists a ON a.id = g.artist_id
	              WHERE g.name = ANY($2) AND g.weight >= 0.5 AND a.name_key <> 'various artists'
	              GROUP BY g.artist_id) ag ON ag.artist_id = t.artist_id`

// themeWhere is the condition of themeFrom; the weight 0.5 above is minGenreWeight.
const themeWhere = `
	 WHERE (lower(t.genre) = ANY($1) OR lower(al.genre) = ANY($1) OR ag.artist_id IS NOT NULL
	        OR ($3 <> '' AND t.title ~* $3)
	        OR ($4 > 0 AND coalesce(t.year, al.year) BETWEEN $4 AND $5))
	   AND NOT (coalesce(lower(t.genre) = ANY($6), false) OR coalesce(lower(al.genre) = ANY($6), false))`

// themeFrom is themeJoin and themeWhere.
const themeFrom = themeJoin + themeWhere

// themeScore is the score of a track of the theme from the columns of themeFrom.
const themeScore = `greatest(
		CASE WHEN lower(t.genre) = ANY($1) OR lower(al.genre) = ANY($1) THEN 1.0 ELSE 0.0 END,
		coalesce(ag.w, 0.0)::float8,
		CASE WHEN $3 <> '' AND t.title ~* $3 THEN 0.8 ELSE 0.0 END,
		CASE WHEN $4 > 0 AND coalesce(t.year, al.year) BETWEEN $4 AND $5 THEN 0.9 ELSE 0.0 END)::float8`

// args are the parameters $1..$6 of themeFrom.
func (g *genreMatch) args(th theme) []any {
	return []any{nonNil(g.raw), nonNil(g.artist), th.TitleSQL, th.YearFrom, th.YearTo, nonNil(g.exclude)}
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
