package discovery

import (
	"context"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Suggestions of playlists and the daily mixes have to fit the overall
// composition of their artists, not only be linked to one of them. Listener
// overlap alone summed over all members lets famous artists win: they are
// loosely linked to nearly everybody. So a profile of genres decides along.
//
//   - Artists are counted per person: a joint credit ("A feat. B") is a row of
//     its own but belongs to its first artist (personOf).
//   - The genres of a person are a vector, weighted by how rare a genre is in
//     the library (idf), so "pop" says less than "deutschrap". The profile is
//     the sum of the vectors of the members, and the fit of a candidate is the
//     cosine between the two.
//   - Similar artists are ranked by how close they are to the members on
//     average, times that fit. Those that fit too little are not used at all,
//     however the song got there (see fitter.gate); further discovery ranges
//     are looser. The limits are relative to how well the members fit their
//     own profile (fitter.ownFit).
//
// An artist without any genre can't be judged; it stays, but ranks behind
// those that fit. Radios, themes and the discovery mix don't use any of this.

// minFit is the fit a similar artist needs, by discovery range.
var minFit = [MaxRange + 1]float64{0.25, 0.25, 0.25, 0.18, 0.10}

const (
	// fullFit: from this fit on an artist counts as fitting completely.
	fullFit = 0.5
	// unknownFit is the factor of an artist without genres.
	unknownFit = 0.3
	// genreStatsTTL is how long the genre frequencies of the library are reused.
	genreStatsTTL = 5 * time.Minute
)

// personOf is who an artist row stands for: the first single artist of a joint
// credit (negative for one without a row), else the artist itself.
func personOf(id int64, credits []int64) int64 {
	if len(credits) > 0 {
		return credits[0]
	}
	return id
}

// genreKey makes the spellings of a genre one ("hip-hop", "hiphop"). A genre
// that is just "rap" is hip hop here; "rap rock" or "pop rap" stay what they
// are, and themes are not affected.
func genreKey(name string) string {
	k := strings.Join(words(name), " ")
	if k == "rap" {
		return "hip hop"
	}
	return k
}

// genreSet are genres (by genreKey) with their weight, 0..1.
type genreSet map[string]float64

// add takes a genre; of several weights the largest wins.
func (s genreSet) add(key string, weight float64) {
	if key != "" {
		s[key] = max(s[key], weight)
	}
}

// genreRank orders the sources of artist_genres: only the best one an artist
// has counts. NFO genres are noisy, so they only stand in for the others.
var genreRank = map[string]int{"musicbrainz": 3, "lastfm": 2, "nfo": 1}

const artistGenresSQL = `SELECT artist_id, name, source, weight::float8 FROM artist_genres`

// artistGenres runs artistGenresSQL, maybe with a condition, and returns the
// genres by artist.
func (e *Engine) artistGenres(ctx context.Context, sql string, args ...any) (map[int64]genreSet, error) {
	rows, err := e.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]genreSet{}
	rank := map[int64]int{}
	keys := map[string]string{}
	for rows.Next() {
		var id int64
		var name, source string
		var weight float64
		if err := rows.Scan(&id, &name, &source, &weight); err != nil {
			return nil, err
		}
		key, ok := keys[name]
		if !ok {
			key = genreKey(name)
			keys[name] = key
		}
		r := genreRank[source]
		if key == "" || r < rank[id] {
			continue
		}
		if r > rank[id] {
			rank[id], out[id] = r, genreSet{}
		}
		out[id].add(key, weight)
	}
	return out, rows.Err()
}

// genreStats say how common the genres are among the artists of the library.
type genreStats struct {
	at      time.Time
	artists int
	df      map[string]int
}

func (s *genreStats) idf(genre string) float64 {
	// A genre that only file tags know counts as one artist has it.
	return math.Log(1 + float64(max(s.artists, 1))/float64(max(s.df[genre], 1)))
}

// cachedGenreStats reads the genre frequencies, or reuses those of the last
// minutes: the mixes of a person are built at the same time and all need them.
func (e *Engine) cachedGenreStats(ctx context.Context) (*genreStats, error) {
	e.statsMu.Lock()
	defer e.statsMu.Unlock()
	// A clock that stands still (tests) never reuses the answer.
	if s := e.statsCache; s != nil && e.now().After(s.at) && e.now().Sub(s.at) < genreStatsTTL {
		return s, nil
	}
	s := &genreStats{at: e.now(), df: map[string]int{}}
	byArtist, err := e.artistGenres(ctx, artistGenresSQL)
	if err != nil {
		return nil, err
	}
	s.artists = len(byArtist)
	for _, set := range byArtist {
		for g := range set {
			s.df[g]++
		}
	}
	e.statsCache = s
	return s, nil
}

// genreVector is a genreSet weighted by idf and of length 1; nil if unknown.
type genreVector map[string]float64

// normalize scales v to length 1. Sums go in the order of the genres, so the
// same input gives the very same numbers.
func (v genreVector) normalize() genreVector {
	sum := 0.0
	for _, g := range slices.Sorted(maps.Keys(v)) {
		sum += v[g] * v[g]
	}
	if sum == 0 {
		return nil
	}
	for g := range v {
		v[g] /= math.Sqrt(sum)
	}
	return v
}

// cosine of two vectors of length 1.
func cosine(a, b genreVector) float64 {
	sum := 0.0
	for _, g := range slices.Sorted(maps.Keys(a)) {
		sum += a[g] * b[g]
	}
	return sum
}

// fitMember is a person of the playlist or cluster.
type fitMember struct {
	person int64
	// rows are its artist rows whose relations count.
	rows []int64
	// rel is how much it counts, 0.5..1 by its share of the songs or plays.
	rel float64
}

// fitter judges how well artists fit the members of one playlist or cluster.
// It remembers what it has looked up.
type fitter struct {
	e       *Engine
	stats   *genreStats
	persons map[int64]int64       // artist row -> person
	vectors map[int64]genreVector // person -> genres
	members []*fitMember
	own     map[int64]bool // persons that are members
	profile genreVector
	// ownFit is how well the members fit their own profile, weighted by rel.
	// The limits of fit scale down with it: in a very diverse playlist the
	// profile is spread out, and even an artist with exactly the genre of one
	// member has a low cosine (about 0.22 with 20 members of 20 genres).
	ownFit float64
}

func (e *Engine) newFitter(ctx context.Context, members []tasteArtist) (*fitter, error) {
	stats, err := e.cachedGenreStats(ctx)
	if err != nil {
		return nil, err
	}
	f := &fitter{e: e, stats: stats, persons: map[int64]int64{}, vectors: map[int64]genreVector{}, own: map[int64]bool{}}
	ids := make([]int64, len(members))
	for i, m := range members {
		ids[i] = m.id
	}
	if err := f.load(ctx, ids); err != nil {
		return nil, err
	}

	byPerson := map[int64]*fitMember{}
	weight := map[int64]float64{}
	maxW := 0.0
	for _, m := range members {
		p := f.persons[m.id]
		x := byPerson[p]
		if x == nil {
			x = &fitMember{person: p}
			byPerson[p], f.own[p] = x, true
			f.members = append(f.members, x)
		}
		x.rows = append(x.rows, m.id)
		weight[p] += m.weight
		maxW = max(maxW, weight[p])
	}
	profile := genreVector{}
	for _, m := range f.members {
		m.rel = 0.5 + 0.5*weight[m.person]/maxW
		// The artist itself knows more about who is similar than its joint credits.
		if m.person > 0 && !slices.Contains(m.rows, m.person) {
			m.rows = append(m.rows, m.person)
			f.persons[m.person] = m.person
		}
		for g, w := range f.vectors[m.person] {
			profile[g] += m.rel * w
		}
	}
	f.profile = profile.normalize()
	sum, rel := 0.0, 0.0
	for _, m := range f.members {
		if v := f.vectors[m.person]; v != nil {
			sum += m.rel * cosine(v, f.profile)
			rel += m.rel
		}
	}
	if rel > 0 {
		f.ownFit = sum / rel
	}
	return f, nil
}

// memberRows are the artist rows whose relations count for the mix.
func (f *fitter) memberRows() []int64 {
	var out []int64
	for _, m := range f.members {
		out = append(out, m.rows...)
	}
	return out
}

// load finds the person of the artist rows it doesn't know yet, and the genres
// of the new persons: those of the artist itself, else those of the joint
// credits among ids, else the tags of their songs.
func (f *fitter) load(ctx context.Context, ids []int64) error {
	var unknown []int64
	for _, id := range ids {
		if _, ok := f.persons[id]; !ok {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	rows, err := f.e.pool.Query(ctx, `SELECT id, credit_ids FROM artists WHERE id = ANY($1)`, unknown)
	if err != nil {
		return err
	}
	involved := map[int64][]int64{} // new person -> its rows among ids
	var lookup []int64
	for rows.Next() {
		var id int64
		var credits []int64
		if err := rows.Scan(&id, &credits); err != nil {
			rows.Close()
			return err
		}
		p := personOf(id, credits)
		f.persons[id] = p
		if _, done := f.vectors[p]; !done {
			involved[p] = append(involved[p], id)
			lookup = append(lookup, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for p, own := range involved {
		if p > 0 && !slices.Contains(own, p) {
			involved[p] = append(own, p)
			lookup = append(lookup, p)
		}
	}
	if len(lookup) == 0 {
		return nil
	}

	genres, err := f.e.artistGenres(ctx, artistGenresSQL+` WHERE artist_id = ANY($1)`, lookup)
	if err != nil {
		return err
	}
	sets := map[int64]genreSet{}
	var untagged []int64
	for p, own := range involved {
		from := own
		if len(genres[p]) > 0 {
			from = []int64{p}
		}
		set := genreSet{}
		for _, id := range from {
			for g, w := range genres[id] {
				set.add(g, w)
			}
		}
		if len(set) == 0 {
			untagged = append(untagged, own...)
		}
		sets[p] = set
	}
	if len(untagged) > 0 {
		if err := f.addTags(ctx, untagged, involved, sets); err != nil {
			return err
		}
	}
	for p, set := range sets {
		v := genreVector{}
		for g, w := range set {
			v[g] = w * f.stats.idf(g)
		}
		f.vectors[p] = v.normalize()
	}
	return nil
}

// addTags fills the sets of the persons of these artist rows with the genre
// tags of their songs, weighted by their share of the most frequent one.
func (f *fitter) addTags(ctx context.Context, artistIDs []int64, involved map[int64][]int64, sets map[int64]genreSet) error {
	personByRow := map[int64]int64{}
	for p, own := range involved {
		for _, id := range own {
			personByRow[id] = p
		}
	}
	rows, err := f.e.pool.Query(ctx, `
		SELECT t.artist_id, coalesce(nullif(t.genre, ''), nullif(al.genre, '')) AS g, count(*)::int
		  FROM tracks t JOIN albums al ON al.id = t.album_id
		 WHERE t.artist_id = ANY($1) AND coalesce(nullif(t.genre, ''), nullif(al.genre, '')) IS NOT NULL
		 GROUP BY t.artist_id, g`, artistIDs)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := map[int64]map[string]int{}
	top := map[int64]int{}
	for rows.Next() {
		var id int64
		var tag string
		var n int
		if err := rows.Scan(&id, &tag, &n); err != nil {
			return err
		}
		p := personByRow[id]
		if counts[p] == nil {
			counts[p] = map[string]int{}
		}
		for _, g := range splitGenres(tag) {
			k := genreKey(g)
			counts[p][k] += n
			top[p] = max(top[p], counts[p][k])
		}
	}
	for p, m := range counts {
		for g, n := range m {
			sets[p].add(g, float64(n)/float64(top[p]))
		}
	}
	return rows.Err()
}

// fit is the fit of a person to the members; known is false for one without
// genres. Without a profile everything fits.
func (f *fitter) fit(person int64) (value float64, known bool) {
	if f.profile == nil {
		return 1, true
	}
	v := f.vectors[person]
	if v == nil {
		return 0, false
	}
	return cosine(v, f.profile), true
}

func (f *fitter) allows(person int64, rng int) bool {
	v, known := f.fit(person)
	return !known || v >= min(minFit[rng], minFit[rng]/fullFit*f.ownFit)
}

// gate removes the candidates of artists that don't fit, wherever they came
// from (related songs, the genre of the mix). Songs of the members stay, and
// are marked as theirs, joint credits included.
func (f *fitter) gate(ctx context.Context, cands map[int64]*cand, rng int) error {
	var ids []int64
	for id, c := range cands {
		if !c.sameArtist {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := f.e.pool.Query(ctx, `SELECT id, artist_id FROM tracks WHERE id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	artist := map[int64]int64{}
	var artistIDs []int64
	for rows.Next() {
		var id, aid int64
		if err := rows.Scan(&id, &aid); err != nil {
			rows.Close()
			return err
		}
		artist[id] = aid
		artistIDs = append(artistIDs, aid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := f.load(ctx, artistIDs); err != nil {
		return err
	}
	for id, aid := range artist {
		switch p := f.persons[aid]; {
		case f.own[p]:
			cands[id].sameArtist = true
		case !f.allows(p, rng):
			delete(cands, id)
		}
	}
	return nil
}

// similar returns the artists similar to the members that fit them, the best
// first, at most mixNeighbours persons. A person is as close as its relations
// to the members are on average; its sim is relative to the best one, so that
// the weights of the score keep their meaning. ownRows are the rows of the
// members themselves, with their linked joint credits.
func (f *fitter) similar(ctx context.Context, edges map[int64]map[int64]*artistEdge, rng int) (list []*neighbour, ownRows []int64, err error) {
	var linked []int64
	ownRows = f.memberRows()
	for _, a := range ownRows {
		for b := range edges[a] {
			linked = append(linked, b)
		}
	}
	slices.Sort(linked)
	linked = slices.Compact(linked)
	if err := f.load(ctx, linked); err != nil {
		return nil, nil, err
	}

	rows := map[int64][]int64{} // person -> linked rows
	for _, b := range linked {
		if p := f.persons[b]; f.own[p] {
			ownRows = append(ownRows, b)
		} else {
			rows[p] = append(rows[p], b)
		}
	}
	slices.Sort(ownRows)
	ownRows = slices.Compact(ownRows)

	type pair struct {
		ed *artistEdge
		// via is the member row of the relation, to the other row of it.
		via, to int64
	}
	byPerson := map[int64]*neighbour{}
	viaW := map[int64]float64{}
	total := 0.0 // of the members that have relations at all
	for _, m := range f.members {
		best := map[int64]pair{}
		has := false
		for _, a := range m.rows {
			for b, ed := range edges[a] {
				has = true
				p := f.persons[b]
				if f.own[p] {
					continue
				}
				x, ok := best[p]
				if !ok || ed.sum > x.ed.sum || ed.sum == x.ed.sum && (a < x.via || a == x.via && b < x.to) {
					best[p] = pair{ed, a, b}
				}
			}
		}
		if has {
			total += m.rel
		}
		for p, x := range best {
			n := byPerson[p]
			if n == nil {
				n = &neighbour{group: p, rows: rows[p]}
				byPerson[p] = n
			}
			v := edgeNorm(x.ed.sum) * m.rel
			n.sim += v
			n.ext += x.ed.ext * m.rel
			n.local += x.ed.local * m.rel
			if v > viaW[p] || v == viaW[p] && (n.via == 0 || x.via < n.via) {
				n.via, viaW[p] = x.via, v
			}
		}
	}

	for p, n := range byPerson {
		if !f.allows(p, rng) {
			continue
		}
		factor := unknownFit
		if v, known := f.fit(p); known {
			factor = min(1, v/min(fullFit, f.ownFit))
		}
		n.sim = n.sim / total * factor
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].sim != list[j].sim {
			return list[i].sim > list[j].sim
		}
		return list[i].group < list[j].group
	})
	list = list[:min(len(list), mixNeighbours)]
	if len(list) > 0 && list[0].sim > 0 {
		for top, i := list[0].sim, 0; i < len(list); i++ {
			list[i].sim /= top
		}
	}
	return list, ownRows, nil
}
