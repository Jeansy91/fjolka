package discovery

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/library"
)

// Bounds that keep a radio fast on 70,000 tracks and a Raspberry Pi.
const (
	maxCandidates      = 2000
	seedArtistTracks   = 60
	firstDegreeArtists = 40
	firstDegreeTracks  = 25
	secondDegreeArtist = 30
	secondDegreeTracks = 12
	seedTrackNeighbors = 8
	neighborRows       = 400
	genreRows          = 150
	genreRowsThin      = 600
	decadeRows         = 200
	favouriteRows      = 100
	fillerRows         = 300
	// thinGraph: fewer related candidates than this count as "no data".
	thinGraph = 150
)

// edge weights of the similarity sources, as in library.SimilarArtists.
var artistWeight = map[string]float64{"listenbrainz": 1.0, "lastfm": 0.9, "local": 0.7}
var trackWeight = map[string]float64{"lastfm": 0.9, "local": 0.7}

// seedCtx is a resolved seed.
type seedCtx struct {
	info       SeedInfo
	kind       string
	trackID    int64 // song radio: the seed track
	artistID   int64
	artistName string
	credits    []int64 // single artists of a joint credit
	genre      string  // lower case, "" if unknown
	genreLabel string  // as tagged
	decade     int     // 1990, 0 if unknown
	// trackIDs are the tracks whose neighbours count: the seed track, or the
	// most played tracks of the seed artist.
	trackIDs    []int64
	trackTitles map[int64]string
	// members are the artists of a mix (KindCluster), with their weight.
	members []tasteArtist
	// discovery marks the discovery mix: reasons are relations only.
	discovery bool
	// thin is set when the similarity graph has little to offer for this seed.
	thin bool
	// exclude are tracks that must not become candidates (the songs of a
	// playlist that gets suggestions); excludeIDs is the same as a list.
	exclude    map[int64]bool
	excludeIDs []int64
	// fresh are the tracks of fresh fetched albums of the person (see freshFetched);
	// nil until score or buildMix has loaded them.
	fresh map[int64]freshTrack
	// dis are the dislikes of the person; nil until loaded.
	dis *dislikes
}

// cand is a track that might go into the radio, with everything scoring
// and the reasons need.
type cand struct {
	id, artistID int64
	title        string
	artistName   string
	isSeed       bool
	// credits are the single artists of a joint credit, who the artist all
	// are for keeping tracks apart; who is set by artists.
	credits, who []int64

	// Relation to the seed.
	sameArtist               bool
	artSum, artExt, artLocal float64 // first-degree artist similarity (0..1 / weighted scores by source group)
	second                   float64 // second-degree similarity, damped
	secVia                   int64
	via                      int64   // mixes: the cluster artist the relation comes from
	trackExt, trackLocal     float64 // track_similarity by source group
	trackVia                 int64
	genreMatch               bool
	decadeMatch              bool
	fav                      bool

	// The user.
	liked       bool
	plays       int
	artistPlays int
	artistLikes int
	last        *time.Time
	recentSkip  bool
	listens     *int64
	// fresh is set for a track of a fresh fetched album (see freshFetched).
	fresh *freshTrack
	// penalty is what dislikes take off the score.
	penalty float64

	sim   float64
	score float64
}

// resolve looks up the seed and what it says about genre and decade.
func (e *Engine) resolve(ctx context.Context, userID int64, seed Seed) (*seedCtx, error) {
	sc := &seedCtx{kind: seed.Kind, trackTitles: map[int64]string{}}
	var year *int
	var genre *string
	switch seed.Kind {
	case KindTrack:
		var title string
		err := e.pool.QueryRow(ctx, `
			SELECT t.id, t.title, ar.id, ar.name, ar.credit_ids, coalesce(nullif(t.genre, ''), nullif(al.genre, '')), coalesce(t.year, al.year)
			  FROM tracks t JOIN artists ar ON ar.id = t.artist_id JOIN albums al ON al.id = t.album_id
			 WHERE t.id = $1`, seed.ID).Scan(&sc.trackID, &title, &sc.artistID, &sc.artistName, &sc.credits, &genre, &year)
		if err != nil {
			return nil, notFound(err)
		}
		sc.info = SeedInfo{Kind: KindTrack, ID: seed.ID, Title: title, ArtistID: sc.artistID, ArtistName: sc.artistName}
		sc.trackIDs = []int64{sc.trackID}
		sc.trackTitles[sc.trackID] = title
	case KindArtist:
		err := e.pool.QueryRow(ctx, `SELECT id, name, credit_ids FROM artists WHERE id = main_artist($1)`, seed.ID).Scan(&sc.artistID, &sc.artistName, &sc.credits)
		if err != nil {
			return nil, notFound(err)
		}
		sc.info = SeedInfo{Kind: KindArtist, ID: sc.artistID, Name: sc.artistName, ArtistID: sc.artistID, ArtistName: sc.artistName}
	default:
		return nil, library.ErrBadRequest
	}

	// The artist's own genre and decade stand in for missing tags, and are
	// the answer for an artist seed.
	rows, err := e.pool.Query(ctx, `
		SELECT coalesce(nullif(t.genre, ''), nullif(al.genre, '')), coalesce(t.year, al.year)
		  FROM tracks t JOIN albums al ON al.id = t.album_id WHERE t.artist_id = $1`, sc.artistID)
	if err != nil {
		return nil, err
	}
	genres := map[string]int{}
	labels := map[string]string{}
	decades := map[int]int{}
	for rows.Next() {
		var g *string
		var y *int
		if err := rows.Scan(&g, &y); err != nil {
			rows.Close()
			return nil, err
		}
		if g != nil {
			k := strings.ToLower(strings.TrimSpace(*g))
			if k != "" {
				genres[k]++
				labels[k] = strings.TrimSpace(*g)
			}
		}
		if y != nil && *y >= 1000 {
			decades[*y/10*10]++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if genre != nil && strings.TrimSpace(*genre) != "" {
		sc.genreLabel = strings.TrimSpace(*genre)
		sc.genre = strings.ToLower(sc.genreLabel)
	} else {
		best := 0
		for k, n := range genres {
			if n > best || n == best && k < sc.genre {
				best, sc.genre, sc.genreLabel = n, k, labels[k]
			}
		}
	}
	if year != nil && *year >= 1000 {
		sc.decade = *year / 10 * 10
	} else {
		best := 0
		for d, n := range decades {
			if n > best || n == best && d < sc.decade {
				best, sc.decade = n, d
			}
		}
	}

	if sc.dis, err = e.loadDislikes(ctx, userID); err != nil {
		return nil, err
	}

	if seed.Kind == KindArtist {
		// The artist's best known tracks: most played by this person, liked,
		// then most listened to on ListenBrainz.
		rows, err := e.pool.Query(ctx, `
			SELECT t.id, t.title
			  FROM tracks t
			  LEFT JOIN (SELECT track_id, count(*) AS n FROM plays
			              WHERE user_id = $1 AND NOT skipped AND track_id IS NOT NULL GROUP BY track_id) p ON p.track_id = t.id
			  LEFT JOIN track_popularity pop ON pop.track_id = t.id
			 WHERE t.artist_id = $2 AND t.id <> ALL($4)
			 ORDER BY coalesce(p.n, 0) DESC,
			          EXISTS (SELECT 1 FROM likes lk WHERE lk.user_id = $1 AND lk.track_id = t.id) DESC,
			          coalesce(pop.listens, 0) DESC, t.id
			 LIMIT $3`, userID, sc.artistID, seedTrackNeighbors, sc.dis.ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var title string
			if err := rows.Scan(&id, &title); err != nil {
				rows.Close()
				return nil, err
			}
			sc.trackIDs = append(sc.trackIDs, id)
			sc.trackTitles[id] = title
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return sc, nil
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return library.ErrNotFound
	}
	return err
}

// gatherer collects candidate IDs in priority order.
type gatherer struct {
	cands map[int64]*cand
	order []int64
	excl  map[int64]bool
}

func (g *gatherer) get(id int64) *cand {
	if g.excl[id] {
		return nil
	}
	c := g.cands[id]
	if c == nil {
		c = &cand{id: id}
		g.cands[id] = c
		g.order = append(g.order, id)
	}
	return c
}

type artistEdge struct {
	sum, ext, local float64
}

// artistEdges reads the similar artists of the given artists in both
// directions, merged over sources: per (artist, source) the better of the two
// directions counts once.
func (e *Engine) artistEdges(ctx context.Context, from []int64) (map[int64]map[int64]*artistEdge, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT a, b, source, max(score)::float8
		  FROM (SELECT artist_id AS a, similar_artist_id AS b, source, score
		          FROM artist_similarity WHERE artist_id = ANY($1) AND similar_artist_id IS NOT NULL
		        UNION ALL
		        SELECT similar_artist_id, artist_id, source, score
		          FROM artist_similarity WHERE similar_artist_id = ANY($1)) e
		 WHERE a <> b
		 GROUP BY a, b, source`, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[int64]*artistEdge{}
	for rows.Next() {
		var a, b int64
		var src string
		var score float64
		if err := rows.Scan(&a, &b, &src, &score); err != nil {
			return nil, err
		}
		m := out[a]
		if m == nil {
			m = map[int64]*artistEdge{}
			out[a] = m
		}
		ed := m[b]
		if ed == nil {
			ed = &artistEdge{}
			m[b] = ed
		}
		w := artistWeight[src] * score
		ed.sum += w
		if src == "local" {
			ed.local += w
		} else {
			ed.ext += w
		}
	}
	return out, rows.Err()
}

// edgeNorm turns the summed weighted scores into 0..1: one source's best
// neighbour (1.0) gives two thirds, agreement of sources more.
func edgeNorm(sum float64) float64 { return min(1, sum/1.5) }

// candidates collects the tracks that might go into the radio.
func (e *Engine) candidates(ctx context.Context, userID int64, sc *seedCtx, o Options) (map[int64]*cand, error) {
	g := &gatherer{cands: map[int64]*cand{}, excl: map[int64]bool{}}
	for _, id := range o.Exclude {
		g.excl[id] = true
	}
	for id := range sc.dis.tracks {
		g.excl[id] = true
	}
	if sc.kind == KindTrack {
		g.excl[sc.trackID] = true // the seed is put in front by the sequencer
	}
	exclList := make([]int64, 0, len(g.excl))
	for id := range g.excl {
		exclList = append(exclList, id)
	}

	// The best known tracks of an artist seed are always candidates; the
	// sample below only takes some of the artist's songs.
	if sc.kind == KindArtist {
		for _, id := range sc.trackIDs {
			if c := g.get(id); c != nil {
				c.sameArtist = true
			}
		}
	}

	// 1. Similar artists, first degree and (far ranges) second degree.
	first, err := e.artistEdges(ctx, []int64{sc.artistID})
	if err != nil {
		return nil, err
	}
	type scored struct {
		id    int64
		value float64
		via   int64
	}
	var firstList []scored
	for id, ed := range first[sc.artistID] {
		firstList = append(firstList, scored{id: id, value: ed.sum})
	}
	sortScored := func(l []scored) {
		for i := 1; i < len(l); i++ { // insertion sort is plenty for <= a few hundred
			for j := i; j > 0 && (l[j].value > l[j-1].value || l[j].value == l[j-1].value && l[j].id < l[j-1].id); j-- {
				l[j], l[j-1] = l[j-1], l[j]
			}
		}
	}
	sortScored(firstList)
	if len(firstList) > firstDegreeArtists {
		firstList = firstList[:firstDegreeArtists]
	}
	artistIDs := []int64{sc.artistID}
	caps := []int32{seedArtistTracks}
	firstSet := map[int64]bool{sc.artistID: true}
	for _, f := range firstList {
		firstSet[f.id] = true
		artistIDs = append(artistIDs, f.id)
		caps = append(caps, firstDegreeTracks)
	}
	type secInfo struct {
		value float64
		via   int64
	}
	second := map[int64]secInfo{}
	if o.Range >= 3 && len(firstList) > 0 {
		ids := make([]int64, 0, 15)
		for i, f := range firstList {
			if i >= 15 {
				break
			}
			ids = append(ids, f.id)
		}
		edges, err := e.artistEdges(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, via := range ids {
			sim1 := edgeNorm(first[sc.artistID][via].sum)
			for b, ed := range edges[via] {
				if firstSet[b] {
					continue
				}
				v := sim1 * edgeNorm(ed.sum) * 0.5
				if v > second[b].value {
					second[b] = secInfo{v, via}
				}
			}
		}
		var sl []scored
		for id, s := range second {
			sl = append(sl, scored{id: id, value: s.value, via: s.via})
		}
		sortScored(sl)
		if len(sl) > secondDegreeArtist {
			sl = sl[:secondDegreeArtist]
		}
		keep := map[int64]secInfo{}
		for _, s := range sl {
			keep[s.id] = second[s.id]
			artistIDs = append(artistIDs, s.id)
			caps = append(caps, secondDegreeTracks)
		}
		second = keep
	}
	err = e.sampleTracks(ctx, userID, artistIDs, caps, exclList, func(id, aid int64) {
		c := g.get(id)
		if c == nil {
			return
		}
		switch {
		case aid == sc.artistID:
			c.sameArtist = true
		case second[aid].value > 0 && !firstSet[aid]:
			c.second, c.secVia = second[aid].value, second[aid].via
		default:
			ed := first[sc.artistID][aid]
			c.artSum, c.artExt, c.artLocal = edgeNorm(ed.sum), ed.ext, ed.local
		}
	})
	if err != nil {
		return nil, err
	}

	// 2. Neighbours of the seed track(s) in track_similarity.
	if err := e.neighbours(ctx, g, sc.trackIDs); err != nil {
		return nil, err
	}

	related := 0
	for _, c := range g.cands {
		if !c.sameArtist {
			related++
		}
	}
	thin := related < thinGraph
	sc.thin = thin

	// 3. Fallbacks: same genre and decade. A thin graph gets more of them.
	if sc.genre != "" {
		n := genreRows
		if thin {
			n = genreRowsThin
		}
		if err := e.addIDs(ctx, g, `
			SELECT t.id FROM tracks t JOIN albums al ON al.id = t.album_id
			 WHERE t.id <> ALL($1) AND (lower(t.genre) = $2 OR lower(al.genre) = $2)
			 ORDER BY random() LIMIT $3`, exclList, sc.genre, n); err != nil {
			return nil, err
		}
	}
	if sc.decade > 0 && (thin || sc.genre == "") {
		if err := e.addIDs(ctx, g, `
			SELECT t.id FROM tracks t JOIN albums al ON al.id = t.album_id
			 WHERE t.id <> ALL($1) AND coalesce(t.year, al.year) BETWEEN $2 AND $2 + 9
			 ORDER BY random() LIMIT $3`, exclList, sc.decade, decadeRows); err != nil {
			return nil, err
		}
	}
	// 4. The person's favourites, close to the seed (genre, decade) or, with
	// a thin graph, whatever they like most.
	if o.Range <= 1 || thin {
		before := len(g.order)
		if err := e.addIDs(ctx, g, `
			(SELECT track_id FROM likes WHERE user_id = $2 AND track_id <> ALL($1) ORDER BY created_at DESC LIMIT $3)
			UNION
			(SELECT track_id FROM plays
			  WHERE user_id = $2 AND track_id IS NOT NULL AND NOT skipped AND track_id <> ALL($1)
			    AND started_at > now() - interval '180 days'
			  GROUP BY track_id ORDER BY count(*) DESC LIMIT $3)`, exclList, userID, favouriteRows); err != nil {
			return nil, err
		}
		for _, id := range g.order[before:] {
			g.cands[id].fav = true
		}
	}
	// 5. Last resort on a tiny library: anything.
	if len(g.order) < max(200, o.Limit*4) && thin {
		if err := e.addIDs(ctx, g, `
			SELECT id FROM tracks WHERE id <> ALL($1) ORDER BY random() LIMIT $2`, exclList, fillerRows); err != nil {
			return nil, err
		}
	}

	if len(g.order) > maxCandidates {
		for _, id := range g.order[maxCandidates:] {
			delete(g.cands, id)
		}
	}
	return g.cands, nil
}

// addIDs runs a query that returns track IDs and adds them as candidates.
func (e *Engine) addIDs(ctx context.Context, g *gatherer, sql string, args ...any) error {
	rows, err := e.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		g.get(id)
	}
	return rows.Err()
}

// sampleTracks calls fn for up to caps[i] tracks of artistIDs[i]: liked ones
// first, then a random sample. Tracks in excl are left out.
func (e *Engine) sampleTracks(ctx context.Context, userID int64, artistIDs []int64, caps []int32, excl []int64, fn func(id, artistID int64)) error {
	return e.sampleGrouped(ctx, userID, artistIDs, artistIDs, caps, excl, fn)
}

// sampleGrouped is sampleTracks where the artists of one group (groups[i] is
// that of artistIDs[i]) share a cap.
func (e *Engine) sampleGrouped(ctx context.Context, userID int64, artistIDs, groups []int64, caps []int32, excl []int64, fn func(id, artistID int64)) error {
	rows, err := e.pool.Query(ctx, `
		SELECT id, artist_id FROM (
		  SELECT t.id, t.artist_id, w.cap,
		         row_number() OVER (PARTITION BY w.grp
		           ORDER BY (lk.track_id IS NOT NULL) DESC, random()) AS rn
		    FROM tracks t
		    JOIN unnest($2::bigint[], $3::int[], $5::bigint[]) AS w(artist_id, cap, grp) ON w.artist_id = t.artist_id
		    LEFT JOIN likes lk ON lk.user_id = $1 AND lk.track_id = t.id
		   WHERE t.artist_id = ANY($2) AND t.id <> ALL($4)) x
		 WHERE rn <= cap`, userID, artistIDs, caps, excl, groups)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, aid int64
		if err := rows.Scan(&id, &aid); err != nil {
			return err
		}
		fn(id, aid)
	}
	return rows.Err()
}

// neighbours adds the neighbours of the given tracks in track_similarity
// (both directions) as candidates, with the strength of the relation.
func (e *Engine) neighbours(ctx context.Context, g *gatherer, trackIDs []int64) error {
	if len(trackIDs) == 0 {
		return nil
	}
	rows, err := e.pool.Query(ctx, `
		SELECT id, via, source, max(score)::float8
		  FROM (SELECT similar_track_id AS id, track_id AS via, source, score
		          FROM track_similarity WHERE track_id = ANY($1)
		        UNION ALL
		        SELECT track_id, similar_track_id, source, score
		          FROM track_similarity WHERE similar_track_id = ANY($1)) n
		 WHERE id <> ALL($1)
		 GROUP BY id, via, source
		 ORDER BY max(score) DESC
		 LIMIT $2`, trackIDs, neighborRows)
	if err != nil {
		return err
	}
	defer rows.Close()
	best := map[int64]float64{}
	for rows.Next() {
		var id, via int64
		var src string
		var score float64
		if err := rows.Scan(&id, &via, &src, &score); err != nil {
			return err
		}
		c := g.get(id)
		if c == nil {
			continue
		}
		w := trackWeight[src] * score
		if src == "local" {
			c.trackLocal += w
		} else {
			c.trackExt += w
		}
		if w > best[id] {
			best[id], c.trackVia = w, via
		}
	}
	return rows.Err()
}
