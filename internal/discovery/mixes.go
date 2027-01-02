package discovery

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/metadata"
)

// Kinds of mixes.
const (
	MixDaily     = "daily"
	MixDiscovery = "discovery"
)

// Sizes and limits of mixes.
const (
	maxDailyMixes    = 6
	maxTasteArtists  = 60
	tasteWindowDays  = 120
	tasteHalfLife    = 40.0 // days after which a play counts half
	likeWeight       = 1.5
	likeWeightCap    = 12.0 // per artist
	mixSize          = 36
	discoveryMixSize = 30
	minMixTracks     = 12 // fewer tracks and the mix is dropped
	minDiscoveryMix  = 15
	minClusterWeight = 3.0
	maxClusterSize   = 20
	collageCovers    = 4
	mixArtistsKept   = 5
	genreEdge        = 0.2 // artists of the same genre are weakly related
	mixNeighbours    = 40  // similar artists per mix
	mixNeighbourRows = 15  // tracks per similar artist
	mixOwnSample     = 12  // unplayed tracks per cluster artist
	mixFamiliarRows  = 80
	activeDays       = 14
	repeatPenalty    = 0.15 // for tracks that were in yesterday's mixes
)

// discoveryShare is the share of discovery tracks of a daily mix per range.
var discoveryShare = [MaxRange + 1]float64{0.10, 0.22, 0.35, 0.52, 0.70}

// MixAlbum is one cover of the collage.
type MixAlbum struct {
	ID       int64 `json:"id"`
	HasCover bool  `json:"hasCover"`
	CoverRev int   `json:"coverRev"`
}

// Mix describes a mix without its tracks.
type Mix struct {
	ID         int64         `json:"id"`
	Kind       string        `json:"kind"`
	Position   int           `json:"position"`
	Artists    []library.Ref `json:"artists"`
	Genre      *string       `json:"genre"`
	Albums     []MixAlbum    `json:"albums"`
	TrackCount int           `json:"trackCount"`
	DurationMS int64         `json:"durationMs"`
	// Palette picks the accent colour of the card (0..6, 6 is the discovery mix).
	Palette   int       `json:"palette"`
	RangeUsed int       `json:"rangeUsed"`
	CreatedAt time.Time `json:"createdAt"`
}

// MixDetail is a mix with its tracks and the reason for each.
type MixDetail struct {
	Mix
	Tracks []Pick `json:"tracks"`
}

// tasteArtist is an artist of the taste profile.
type tasteArtist struct {
	id         int64
	name       string
	weight     float64
	genre      string // lower case, "" if unknown
	genreLabel string
}

// built is a generated mix before it is stored.
type built struct {
	kind    string
	artists []int64
	genre   string
	albums  []int64
	picks   []Pick
}

// Mixes returns the stored mixes of the person; they are regenerated first
// when they are not from today (server time) or were made with another range.
func (e *Engine) Mixes(ctx context.Context, userID int64, rng int) ([]Mix, error) {
	rng = min(max(rng, 0), MaxRange)
	if err := e.ensureMixes(ctx, userID, rng, false); err != nil {
		return nil, err
	}
	return e.listMixes(ctx, userID)
}

// RefreshMixes regenerates the mixes now.
func (e *Engine) RefreshMixes(ctx context.Context, userID int64, rng int) ([]Mix, error) {
	rng = min(max(rng, 0), MaxRange)
	if err := e.ensureMixes(ctx, userID, rng, true); err != nil {
		return nil, err
	}
	return e.listMixes(ctx, userID)
}

// PregenerateMixes makes the mixes of everybody who listened during the last
// 14 days, so the first visit of the day is instant. It returns the number
// of people handled.
func (e *Engine) PregenerateMixes(ctx context.Context) (int, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT u.id, u.discovery_range FROM users u
		 WHERE EXISTS (SELECT 1 FROM plays p WHERE p.user_id = u.id AND p.started_at > $1)
		 ORDER BY u.id`, e.now().AddDate(0, 0, -activeDays))
	if err != nil {
		return 0, err
	}
	type who struct {
		id  int64
		rng int
	}
	var list []who
	for rows.Next() {
		var w who
		if err := rows.Scan(&w.id, &w.rng); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, w := range list {
		if err := e.ensureMixes(ctx, w.id, w.rng, false); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (e *Engine) userLock(id int64) *sync.Mutex {
	e.mixMu.Lock()
	defer e.mixMu.Unlock()
	m := e.mixLocks[id]
	if m == nil {
		m = &sync.Mutex{}
		e.mixLocks[id] = m
	}
	return m
}

// startOfToday is midnight of the server's local date.
func (e *Engine) startOfToday() time.Time {
	n := e.now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, n.Location())
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// mixesFresh reports whether the stored mixes are from today and were made
// with this range.
func (e *Engine) mixesFresh(ctx context.Context, q rowQuerier, userID int64, rng int) (bool, error) {
	var n int
	var oldest *time.Time
	var same *bool
	err := q.QueryRow(ctx, `SELECT count(*), min(created_at), bool_and(range_used = $2) FROM mixes WHERE user_id = $1`,
		userID, rng).Scan(&n, &oldest, &same)
	if err != nil {
		return false, err
	}
	return n > 0 && oldest != nil && !oldest.Before(e.startOfToday()) && same != nil && *same, nil
}

func (e *Engine) ensureMixes(ctx context.Context, userID int64, rng int, force bool) error {
	if !force {
		if ok, err := e.mixesFresh(ctx, e.pool, userID, rng); err != nil || ok {
			return err
		}
	}
	// One generation per person at a time; the others wait and then find
	// fresh mixes.
	lock := e.userLock(userID)
	lock.Lock()
	defer lock.Unlock()
	if !force {
		if ok, err := e.mixesFresh(ctx, e.pool, userID, rng); err != nil || ok {
			return err
		}
	}
	prev, err := e.previousMixes(ctx, userID)
	if err != nil {
		return err
	}
	gen, err := e.generate(ctx, userID, rng, prev)
	if err != nil {
		return err
	}

	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Guards against a second server process writing at the same time.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, db.MixLockClass, int32(userID&math.MaxInt32)); err != nil {
		return err
	}
	if !force {
		if ok, err := e.mixesFresh(ctx, tx, userID, rng); err != nil || ok {
			return err
		}
	}
	if err := e.storeMixes(ctx, tx, userID, rng, gen); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// mixSlot is what a mix keeps its ID by.
type mixSlot struct {
	kind     string
	position int
}

// storeMixes replaces the stored mixes of the person by the generated ones. A
// mix keeps its ID while there is one of the same kind and position, so that
// links, play contexts and copies on a phone stay valid. Of several rows in one
// slot (no index rules that out) the oldest stays; all others are deleted.
func (e *Engine) storeMixes(ctx context.Context, tx pgx.Tx, userID int64, rng int, gen []*built) error {
	rows, err := tx.Query(ctx, `SELECT id, kind, position FROM mixes WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return err
	}
	existing := map[mixSlot]int64{}
	var stale []int64
	for rows.Next() {
		var id int64
		var slot mixSlot
		if err := rows.Scan(&id, &slot.kind, &slot.position); err != nil {
			rows.Close()
			return err
		}
		if _, taken := existing[slot]; taken {
			stale = append(stale, id)
		} else {
			existing[slot] = id
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := e.now()
	for i, b := range gen {
		slot := mixSlot{b.kind, i + 1}
		if b.kind == MixDiscovery {
			slot.position = 0
		}
		var genre *string
		if b.genre != "" {
			genre = &b.genre
		}
		id, ok := existing[slot]
		if ok {
			delete(existing, slot)
			if _, err := tx.Exec(ctx, `
				UPDATE mixes SET artist_ids = $2, genre = $3, album_ids = $4, range_used = $5, created_at = $6 WHERE id = $1`,
				id, b.artists, genre, b.albums, rng, now); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM mix_tracks WHERE mix_id = $1`, id); err != nil {
				return err
			}
		} else if err := tx.QueryRow(ctx, `
			INSERT INTO mixes (user_id, kind, position, artist_ids, genre, album_ids, range_used, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
			userID, b.kind, slot.position, b.artists, genre, b.albums, rng, now).Scan(&id); err != nil {
			return err
		}
		tids := make([]int64, len(b.picks))
		reasons := make([]string, len(b.picks))
		for j, p := range b.picks {
			tids[j] = p.Track.ID
			raw, _ := json.Marshal(p.Reason)
			reasons[j] = string(raw)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO mix_tracks (mix_id, pos, track_id, reason)
			SELECT $1, (u.ord - 1)::smallint, u.t, u.r::jsonb
			  FROM unnest($2::bigint[], $3::text[]) WITH ORDINALITY AS u(t, r, ord)`, id, tids, reasons); err != nil {
			return err
		}
	}
	for _, id := range existing {
		stale = append(stale, id)
	}
	_, err = tx.Exec(ctx, `DELETE FROM mixes WHERE id = ANY($1)`, stale)
	return err
}

// previousMixes returns the track IDs of the stored mixes by position
// (discovery mix: position 0), to avoid repeating them.
func (e *Engine) previousMixes(ctx context.Context, userID int64) (map[int][]int64, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT m.position, array_agg(mt.track_id ORDER BY mt.pos)
		  FROM mixes m JOIN mix_tracks mt ON mt.mix_id = m.id
		 WHERE m.user_id = $1 GROUP BY m.id, m.position`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int][]int64{}
	for rows.Next() {
		var pos int
		var ids []int64
		if err := rows.Scan(&pos, &ids); err != nil {
			return nil, err
		}
		out[pos] = ids
	}
	return out, rows.Err()
}

// generate builds the daily mixes and the discovery mix.
func (e *Engine) generate(ctx context.Context, userID int64, rng int, prev map[int][]int64) ([]*built, error) {
	taste, err := e.taste(ctx, userID)
	if err != nil || len(taste) == 0 {
		return nil, err
	}
	ids := make([]int64, len(taste))
	total := 0.0
	for i, t := range taste {
		ids[i] = t.id
		total += t.weight
	}
	edges, err := e.artistEdges(ctx, ids)
	if err != nil {
		return nil, err
	}
	clusters := clusterArtists(taste, edges, total)

	recent := map[int64]bool{}
	for _, l := range prev {
		for _, id := range l {
			recent[id] = true
		}
	}
	type job struct {
		members   []tasteArtist
		discovery bool
		prevPos   int
		out       *built
		err       error
	}
	var jobs []*job
	for i, c := range clusters {
		jobs = append(jobs, &job{members: c, prevPos: i + 1})
	}
	// The discovery mix starts from the strongest taste artists overall; with
	// no taste worth a mix there is nothing to be different from.
	if len(clusters) > 0 {
		jobs = append(jobs, &job{members: taste[:min(len(taste), 10)], discovery: true})
	}

	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			j.out, j.err = e.buildMix(ctx, userID, j.members, rng, j.discovery, prev[j.prevPos], recent)
		}()
	}
	wg.Wait()
	var out []*built
	var disc *built
	for _, j := range jobs {
		if j.err != nil {
			return nil, j.err
		}
		switch {
		case j.out == nil:
		case j.discovery:
			disc = j.out
		default:
			out = append(out, j.out)
		}
	}
	if disc != nil {
		out = append(out, disc)
	}
	return out, nil
}

// taste returns the artists the person cares about: plays of the last 120
// days (not skipped, half the weight every 40 days) and likes, minus dislikes
// (a dislike takes off what a like adds, with the same cap); artists left with
// nothing are no taste. At most 60, strongest first; "Various Artists" and unknown artists don't count.
func (e *Engine) taste(ctx context.Context, userID int64) ([]tasteArtist, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT x.artist_id, ar.name, x.w FROM (
		  SELECT artist_id, sum(w)::float8 AS w FROM (
		    SELECT t.artist_id, power(0.5, extract(epoch FROM $3::timestamptz - p.started_at) / 86400.0 / $4::float8) AS w
		      FROM plays p JOIN tracks t ON t.id = p.track_id
		     WHERE p.user_id = $1 AND NOT p.skipped AND p.started_at > $3::timestamptz - make_interval(days => $5::int)
		    UNION ALL
		    SELECT t.artist_id, least(count(*) * $6::float8, $7::float8)
		      FROM likes l JOIN tracks t ON t.id = l.track_id
		     WHERE l.user_id = $1 GROUP BY t.artist_id
		    UNION ALL
		    SELECT t.artist_id, -least(count(*) * $6::float8, $7::float8)
		      FROM dislikes d JOIN tracks t ON t.id = d.track_id
		     WHERE d.user_id = $1 GROUP BY t.artist_id) y
		  GROUP BY artist_id HAVING sum(w) > 0) x
		JOIN artists ar ON ar.id = x.artist_id
		ORDER BY x.w DESC, x.artist_id
		LIMIT $2`, userID, maxTasteArtists*2, e.now(), tasteHalfLife, tasteWindowDays, likeWeight, likeWeightCap)
	if err != nil {
		return nil, err
	}
	var out []tasteArtist
	for rows.Next() {
		var t tasteArtist
		if err := rows.Scan(&t.id, &t.name, &t.weight); err != nil {
			rows.Close()
			return nil, err
		}
		if metadata.IsVarious(t.name) || metadata.IsUnknown(t.name) || len(out) >= maxTasteArtists {
			continue
		}
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(out))
	idx := map[int64]int{}
	for i, t := range out {
		ids[i] = t.id
		idx[t.id] = i
	}
	// The genre of an artist: the one most of its tracks carry.
	grows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, btrim(coalesce(nullif(t.genre, ''), nullif(al.genre, ''))) AS g, count(*)
		  FROM tracks t JOIN albums al ON al.id = t.album_id
		 WHERE t.artist_id = ANY($1) AND coalesce(nullif(t.genre, ''), nullif(al.genre, '')) IS NOT NULL
		 GROUP BY t.artist_id, g`, ids)
	if err != nil {
		return nil, err
	}
	best := map[int64]int{}
	for grows.Next() {
		var aid int64
		var g string
		var n int
		if err := grows.Scan(&aid, &g, &n); err != nil {
			grows.Close()
			return nil, err
		}
		key := strings.ToLower(g)
		t := &out[idx[aid]]
		if g != "" && (n > best[aid] || n == best[aid] && key < t.genre) {
			best[aid], t.genre, t.genreLabel = n, key, g
		}
	}
	grows.Close()
	return out, grows.Err()
}

// clusterArtists groups the taste artists into at most six groups of
// related artists. The graph has the similarity of artists (merged sources,
// both directions) and a weak edge between artists of the same genre.
// Groups are found by greedy modularity maximisation (Clauset-Newman-Moore):
// start with every artist alone and merge the pair of groups that raises
// modularity most, until no merge does. Nothing is random, so the same
// history gives the same groups. A group needs two artists (and some
// listening) or one artist that makes up a large part of the listening;
// groups are ordered by their total weight.
func clusterArtists(taste []tasteArtist, edges map[int64]map[int64]*artistEdge, total float64) [][]tasteArtist {
	n := len(taste)
	idx := make(map[int64]int, n)
	for i, t := range taste {
		idx[t.id] = i
	}
	w := make([][]float64, n)
	for i := range w {
		w[i] = make([]float64, n)
	}
	for a, m := range edges {
		i, ok := idx[a]
		if !ok {
			continue
		}
		for b, ed := range m {
			j, ok := idx[b]
			if !ok || i == j {
				continue
			}
			if v := edgeNorm(ed.sum); v > w[i][j] {
				w[i][j], w[j][i] = v, v
			}
		}
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if taste[i].genre != "" && taste[i].genre == taste[j].genre && w[i][j] < genreEdge {
				w[i][j], w[j][i] = genreEdge, genreEdge
			}
		}
	}

	groups := make([][]int, n) // nil once merged into another group
	k := make([]float64, n)    // strength of a group
	between := make([][]float64, n)
	sum := 0.0
	for i := 0; i < n; i++ {
		groups[i] = []int{i}
		between[i] = make([]float64, n)
		for j := 0; j < n; j++ {
			between[i][j] = w[i][j]
			k[i] += w[i][j]
			if j > i {
				sum += w[i][j]
			}
		}
	}
	for sum > 0 {
		ba, bb, bq := -1, -1, 0.0
		for a := 0; a < n; a++ {
			if groups[a] == nil {
				continue
			}
			for b := a + 1; b < n; b++ {
				if groups[b] == nil || between[a][b] == 0 || len(groups[a])+len(groups[b]) > maxClusterSize {
					continue
				}
				dq := between[a][b]/sum - k[a]*k[b]/(2*sum*sum)
				if dq > bq+1e-12 {
					ba, bb, bq = a, b, dq
				}
			}
		}
		if ba < 0 {
			break
		}
		groups[ba] = append(groups[ba], groups[bb]...)
		groups[bb] = nil
		k[ba] += k[bb]
		for x := 0; x < n; x++ {
			between[ba][x] += between[bb][x]
			between[x][ba] = between[ba][x]
		}
		between[ba][ba] = 0
	}

	type cluster struct {
		members []tasteArtist
		weight  float64
	}
	var list []cluster
	for _, g := range groups {
		if g == nil {
			continue
		}
		sort.Ints(g) // taste is ordered by weight
		c := cluster{}
		for _, i := range g {
			c.members = append(c.members, taste[i])
			c.weight += taste[i].weight
		}
		if len(g) >= 2 && c.weight >= minClusterWeight || len(g) == 1 && c.weight >= max(5, 0.15*total) {
			list = append(list, c)
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].weight != list[j].weight {
			return list[i].weight > list[j].weight
		}
		return list[i].members[0].id < list[j].members[0].id
	})
	if len(list) > maxDailyMixes {
		list = list[:maxDailyMixes]
	}
	out := make([][]tasteArtist, len(list))
	for i, c := range list {
		out[i] = c.members
	}
	return out
}

// buildMix makes one mix from the artists of a cluster (or, for the discovery
// mix, from the strongest artists overall). It returns nil if there is too
// little to put in it.
func (e *Engine) buildMix(ctx context.Context, userID int64, members []tasteArtist, rng int, discovery bool, prevIDs []int64, recent map[int64]bool) (*built, error) {
	sc := &seedCtx{kind: KindCluster, members: members, discovery: discovery, trackTitles: map[int64]string{},
		artistID: members[0].id, artistName: members[0].name}
	genres := map[string]float64{}
	labels := map[string]string{}
	for _, m := range members {
		if m.genre != "" {
			genres[m.genre] += m.weight
			labels[m.genre] = m.genreLabel
		}
	}
	bestG := 0.0
	for g, v := range genres {
		if v > bestG || v == bestG && g < sc.genre {
			bestG, sc.genre, sc.genreLabel = v, g, labels[g]
		}
	}
	scoreRange := rng
	if discovery {
		scoreRange = max(rng, 3) // never played artists: deep cuts count
	}
	o := Options{Range: scoreRange}

	cands, err := e.clusterCandidates(ctx, userID, sc, rng)
	if err != nil {
		return nil, err
	}
	if sc.fresh, err = e.freshFetched(ctx, userID); err != nil {
		return nil, err
	}
	injected := map[int64]bool{}
	if discovery {
		// Fresh fetched music is a candidate even where the similarity graph
		// doesn't reach it; the unplayed part of it is guaranteed a place below.
		for id := range sc.fresh {
			if cands[id] == nil {
				cands[id] = &cand{id: id}
				injected[id] = true
			}
		}
	}
	if err := e.score(ctx, userID, sc, o, cands); err != nil {
		return nil, err
	}

	size, share := mixSize, discoveryShare[rng]
	var guaranteed []*cand
	if discovery {
		// An artist the person dislikes is not one to discover.
		for id, c := range cands {
			if sc.dis.artists[c.artistID] > 0 {
				delete(cands, id)
			}
		}
		size, share = discoveryMixSize, 1
		guaranteed = freshSample(cands)
		size -= len(guaranteed)
	}
	isGuaranteed := map[int64]bool{}
	for _, c := range guaranteed {
		isGuaranteed[c.id] = true
	}
	// Injected fresh tracks beyond the guaranteed share don't compete further.
	for id := range injected {
		if !isGuaranteed[id] {
			delete(cands, id)
		}
	}
	var fam, disc []*cand
	for _, c := range cands {
		switch {
		case isGuaranteed[c.id]:
			continue
		case discovery:
			// Fresh fetched music counts even when the artist is known.
			if c.plays > 0 || c.liked || c.fresh == nil && (c.artistPlays > 0 || c.artistLikes > 0 || c.sameArtist) {
				continue
			}
			disc = append(disc, c)
		case c.sameArtist && (c.plays > 0 || c.liked):
			fam = append(fam, c)
		default:
			disc = append(disc, c)
		}
	}
	rank := func(l []*cand, key func(*cand) float64) {
		for _, c := range l {
			c.score = key(c)
			if recent[c.id] {
				c.score -= repeatPenalty
			}
		}
		sort.Slice(l, func(i, j int) bool {
			if l[i].score != l[j].score {
				return l[i].score > l[j].score
			}
			return l[i].id < l[j].id
		})
	}
	rank(fam, func(c *cand) float64 { return familiarKey(c, e.jitter()) })
	rank(disc, func(c *cand) float64 { return c.score })

	nDisc := int(math.Round(float64(size) * share))
	nFam := size - nDisc
	if len(fam) < nFam {
		nDisc += nFam - len(fam)
		nFam = len(fam)
	}
	if len(disc) < nDisc {
		nFam = min(len(fam), nFam+nDisc-len(disc))
		nDisc = len(disc)
	}
	if nFam+nDisc+len(guaranteed) < minMixTracks || discovery && nDisc+len(guaranteed) < minDiscoveryMix {
		return nil, nil
	}

	// Up to twice as many as needed take part, so the sequencer can keep
	// artists apart; the same factor for both pools keeps their share.
	factor := 2.0
	if nFam > 0 {
		factor = min(factor, float64(len(fam))/float64(nFam))
	}
	if nDisc > 0 {
		factor = min(factor, float64(len(disc))/float64(nDisc))
	}
	pick := func(r *rand.Rand) []*cand {
		// The quotas keep the share of the pools and spread them over the mix.
		var pools []pool
		for _, p := range []struct {
			l []*cand
			n int
		}{{fam, nFam}, {disc, nDisc}, {guaranteed, len(guaranteed)}} {
			take := min(len(p.l), int(math.Round(factor*float64(p.n))))
			if p.n == 0 || take == 0 {
				continue
			}
			sel := p.l[:take]
			for i, c := range sel {
				// The rank within the pool, with a little noise.
				c.score = 1 - (float64(i)+0.5)/float64(take)
				if r != nil {
					c.score += 0.5 * r.Float64()
				} else {
					c.score += 0.04 * e.jitter()
				}
			}
			pools = append(pools, pool{cands: sel, quota: p.n})
		}
		return e.sequence(sc, Options{Limit: nFam + nDisc + len(guaranteed)}, nil, pools...)
	}
	order := pick(nil)
	if sameIDs(order, prevIDs) {
		//nolint:gosec // shuffling mixes, not security-sensitive
		order = pick(rand.New(rand.NewPCG(uint64(userID), uint64(e.now().UnixNano()))))
	}

	picks, err := e.picks(ctx, userID, sc, o, order)
	if err != nil {
		return nil, err
	}
	if len(picks) < minMixTracks {
		return nil, nil
	}
	b := &built{kind: MixDaily, picks: picks, genre: sc.genreLabel}
	if discovery {
		b.kind, b.genre = MixDiscovery, ""
	}
	// The artists a mix is based on, strongest first.
	for _, m := range members[:min(len(members), mixArtistsKept)] {
		b.artists = append(b.artists, m.id)
	}
	b.albums = collage(picks)
	return b, nil
}

// familiarKey ranks the tracks the person knows: liked and often played
// first; recently played or skipped ones sink.
func familiarKey(c *cand, jitter float64) float64 {
	k := 0.15*jitter - c.penalty
	if c.liked {
		k += 0.5
	}
	k += 0.5 * (1 - math.Exp(-float64(c.plays)/trackPlayHalf))
	if c.last != nil && time.Since(*c.last) < recentPlayWindow {
		k -= penaltyRecentPlay
	}
	if c.recentSkip {
		k -= penaltyRecentSkip
	}
	return k
}

func sameIDs(order []*cand, ids []int64) bool {
	if len(order) != len(ids) || len(ids) == 0 {
		return false
	}
	for i, c := range order {
		if c.id != ids[i] {
			return false
		}
	}
	return true
}

// collage chooses up to four albums for the cover: those with a cover first,
// most tracks first.
func collage(picks []Pick) []int64 {
	type album struct {
		id    int64
		cover bool
		n     int
		first int
	}
	m := map[int64]*album{}
	var list []*album
	for i, p := range picks {
		a := m[p.Track.Album.ID]
		if a == nil {
			a = &album{id: p.Track.Album.ID, cover: p.Track.HasCover, first: i}
			m[a.id] = a
			list = append(list, a)
		}
		a.n++
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].cover != list[j].cover {
			return list[i].cover
		}
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].first < list[j].first
	})
	var out []int64
	for _, a := range list[:min(len(list), collageCovers)] {
		out = append(out, a.id)
	}
	return out
}

// clusterReason is the reason of a track of a mix.
func clusterReason(c *cand, sc *seedCtx, rng int, n lookups) Reason {
	if c.fresh != nil && c.plays == 0 {
		return Reason{Code: ReasonFetched, ArtistName: c.fresh.via}
	}
	lowListens := c.listens != nil && *c.listens < deepCutListens
	if sc.discovery {
		switch {
		case rng >= 3 && lowListens:
			return Reason{Code: ReasonDeepCut}
		case c.trackLocal >= 0.3 && c.trackExt < 0.3:
			return Reason{Code: ReasonCoListened, TrackID: c.trackVia, TrackTitle: n.tracks[c.trackVia]}
		case c.artLocal > c.artExt && c.via != 0:
			return Reason{Code: ReasonCoListened, ArtistID: c.via, ArtistName: n.artists[c.via]}
		}
		return Reason{Code: ReasonSimilarArtist, ArtistID: c.via, ArtistName: n.artists[c.via]}
	}
	if c.sameArtist {
		switch {
		case c.liked:
			return Reason{Code: ReasonLiked}
		case c.plays >= 5:
			return Reason{Code: ReasonOftenPlayed}
		case c.plays > 0:
			return Reason{Code: ReasonSameArtist, ArtistID: c.artistID, ArtistName: c.artistName}
		case rng >= 3 && lowListens:
			return Reason{Code: ReasonDeepCut}
		}
		return Reason{Code: ReasonNewToYou}
	}
	switch {
	case rng <= 1 && c.liked:
		return Reason{Code: ReasonLiked}
	case rng >= 3 && c.plays == 0 && lowListens:
		return Reason{Code: ReasonDeepCut}
	case c.trackExt >= 0.3:
		return Reason{Code: ReasonSimilarTrack, TrackID: c.trackVia, TrackTitle: n.tracks[c.trackVia]}
	case c.trackLocal >= 0.3:
		return Reason{Code: ReasonCoListened, TrackID: c.trackVia, TrackTitle: n.tracks[c.trackVia]}
	case c.via != 0 && c.artExt >= c.artLocal:
		return Reason{Code: ReasonSimilarArtist, ArtistID: c.via, ArtistName: n.artists[c.via]}
	case c.via != 0:
		return Reason{Code: ReasonCoListened, ArtistID: c.via, ArtistName: n.artists[c.via]}
	case c.liked:
		return Reason{Code: ReasonLiked}
	case c.genreMatch:
		return Reason{Code: ReasonGenre, Genre: sc.genreLabel}
	case c.plays == 0:
		return Reason{Code: ReasonNewToYou}
	case c.plays >= 3:
		return Reason{Code: ReasonOftenPlayed}
	}
	return Reason{Code: ReasonLibrary}
}

// clusterCandidates collects the tracks for a mix with the pieces of the
// radio: tracks of the cluster artists (the ones the person knows, and a
// sample of the others), tracks of similar library artists, neighbours of the
// most played songs in track_similarity and, with a thin graph, genre.
//
// Daily mixes and playlist suggestions only take what fits the composition of
// the cluster for the discovery range rng (see fit.go). The discovery mix
// takes the artists most related to the cluster, whatever their genre.
func (e *Engine) clusterCandidates(ctx context.Context, userID int64, sc *seedCtx, rng int) (map[int64]*cand, error) {
	if sc.dis == nil {
		var err error
		if sc.dis, err = e.loadDislikes(ctx, userID); err != nil {
			return nil, err
		}
	}
	g := &gatherer{cands: map[int64]*cand{}, excl: map[int64]bool{}}
	maps.Copy(g.excl, sc.exclude)
	maps.Copy(g.excl, sc.dis.tracks)
	excludeIDs := append(append([]int64{}, sc.excludeIDs...), sc.dis.ids...)
	memberIDs := make([]int64, len(sc.members))
	for i, m := range sc.members {
		memberIDs[i] = m.id
	}

	// 1. The tracks of the cluster artists the person knows (not for the
	// discovery mix, which only wants what they never heard).
	if !sc.discovery {
		rows, err := e.pool.Query(ctx, `
			SELECT t.id
			  FROM tracks t
			  LEFT JOIN (SELECT p.track_id, count(*) AS n FROM plays p JOIN tracks t2 ON t2.id = p.track_id
			              WHERE p.user_id = $1 AND NOT p.skipped AND t2.artist_id = ANY($2) GROUP BY p.track_id) pl ON pl.track_id = t.id
			  LEFT JOIN likes lk ON lk.user_id = $1 AND lk.track_id = t.id
			 WHERE t.artist_id = ANY($2) AND (pl.n IS NOT NULL OR lk.track_id IS NOT NULL) AND t.id <> ALL($4)
			 ORDER BY coalesce(pl.n, 0) + CASE WHEN lk.track_id IS NOT NULL THEN 3 ELSE 0 END DESC, t.id
			 LIMIT $3`, userID, memberIDs, mixFamiliarRows, excludeIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			if c := g.get(id); c != nil {
				c.sameArtist = true
			}
			if len(sc.trackIDs) < seedTrackNeighbors {
				sc.trackIDs = append(sc.trackIDs, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	// 2. Similar artists.
	var fit *fitter
	var similar []*neighbour
	var err error
	// ownIDs are the rows sampled as the cluster artists' other tracks,
	// ownGroups says which of them share a cap.
	var ownIDs, ownGroups []int64
	if sc.discovery {
		if similar, err = e.unheardNeighbours(ctx, userID, sc); err != nil {
			return nil, err
		}
	} else {
		if fit, err = e.newFitter(ctx, sc.members); err != nil {
			return nil, err
		}
		edges, err := e.artistEdges(ctx, fit.memberRows())
		if err != nil {
			return nil, err
		}
		var ownRows []int64
		if similar, ownRows, err = fit.similar(ctx, edges, rng); err != nil {
			return nil, err
		}
		sampled := map[int64]bool{} // persons of the strongest cluster artists
		for _, m := range sc.members[:min(len(sc.members), 8)] {
			sampled[fit.persons[m.id]] = true
		}
		for _, id := range ownRows {
			if p := fit.persons[id]; sampled[p] {
				ownIDs, ownGroups = append(ownIDs, id), append(ownGroups, p)
			}
		}
	}
	byArtist := map[int64]*neighbour{}
	var artistIDs, groups []int64
	var caps []int32
	for _, x := range similar {
		for _, id := range x.rows {
			byArtist[id] = x
			artistIDs, groups, caps = append(artistIDs, id), append(groups, x.group), append(caps, mixNeighbourRows)
		}
	}
	for i, id := range ownIDs {
		artistIDs, groups, caps = append(artistIDs, id), append(groups, ownGroups[i]), append(caps, mixOwnSample)
	}
	err = e.sampleGrouped(ctx, userID, artistIDs, groups, caps, excludeIDs, func(id, aid int64) {
		c := g.get(id)
		if c == nil {
			return
		}
		x := byArtist[aid]
		if x == nil {
			c.sameArtist = true
			return
		}
		c.artSum, c.artExt, c.artLocal, c.via = x.sim, x.ext, x.local, x.via
	})
	if err != nil {
		return nil, err
	}

	// 3. Neighbours of the most played songs.
	if !sc.discovery {
		if err := e.neighbours(ctx, g, sc.trackIDs); err != nil {
			return nil, err
		}
		// Before the graph is judged thin, so that the genre can still help.
		if err := fit.gate(ctx, g.cands, rng); err != nil {
			return nil, err
		}
		// A neighbour of a song by a cluster artist is related to that artist.
		for _, c := range g.cands {
			if !c.sameArtist && c.via == 0 && (c.trackExt > 0 || c.trackLocal > 0) {
				c.via = sc.members[0].id
			}
		}
	}

	related := 0
	for _, c := range g.cands {
		if !c.sameArtist {
			related++
		}
	}
	sc.thin = related < thinGraph/2

	// 4. Few relations: the genre of the cluster fills up.
	if sc.thin && sc.genre != "" && !sc.discovery {
		if err := e.addIDs(ctx, g, `
			SELECT t.id FROM tracks t JOIN albums al ON al.id = t.album_id
			 WHERE (lower(t.genre) = $1 OR lower(al.genre) = $1) AND t.artist_id <> ALL($2)
			 ORDER BY random() LIMIT $3`, sc.genre, memberIDs, genreRows); err != nil {
			return nil, err
		}
		if err := fit.gate(ctx, g.cands, rng); err != nil {
			return nil, err
		}
	}
	return g.cands, nil
}

// neighbour is a similar artist of a mix: one artist row, or all rows of a
// person (see fit.go).
type neighbour struct {
	group           int64 // rows of one group share the cap of their tracks
	rows            []int64
	sim, ext, local float64
	via             int64 // the cluster artist the relation comes from
}

// unheardNeighbours are the similar artists of the discovery mix: the
// relations of all cluster artists, weighted by how much the person listens to
// them, and only artists the person never played, liked or disliked.
func (e *Engine) unheardNeighbours(ctx context.Context, userID int64, sc *seedCtx) ([]*neighbour, error) {
	memberIDs := make([]int64, len(sc.members))
	isMember := map[int64]bool{}
	maxW := sc.members[0].weight
	for i, m := range sc.members {
		memberIDs[i] = m.id
		isMember[m.id] = true
		maxW = max(maxW, m.weight)
	}
	edges, err := e.artistEdges(ctx, memberIDs)
	if err != nil {
		return nil, err
	}
	// sim is the plain sum here; it is normed at the end.
	agg := map[int64]*neighbour{}
	viaW := map[int64]float64{}
	for _, m := range sc.members {
		rel := 0.5 + 0.5*m.weight/maxW
		for b, ed := range edges[m.id] {
			if isMember[b] {
				continue
			}
			x := agg[b]
			if x == nil {
				x = &neighbour{group: b, rows: []int64{b}}
				agg[b] = x
			}
			x.sim += ed.sum * rel
			x.ext += ed.ext * rel
			x.local += ed.local * rel
			if v := ed.sum * rel; v > viaW[b] || v == viaW[b] && m.id < x.via {
				x.via, viaW[b] = m.id, v
			}
		}
	}
	list := make([]*neighbour, 0, len(agg))
	for _, x := range agg {
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].sim != list[j].sim {
			return list[i].sim > list[j].sim
		}
		return list[i].group < list[j].group
	})
	ids := make([]int64, len(list))
	for i, x := range list {
		ids[i] = x.group
	}
	rows, err := e.pool.Query(ctx, `
		SELECT a FROM unnest($2::bigint[]) AS a
		 WHERE NOT EXISTS (SELECT 1 FROM tracks t JOIN plays p ON p.track_id = t.id WHERE t.artist_id = a AND p.user_id = $1)
		   AND NOT EXISTS (SELECT 1 FROM tracks t JOIN likes l ON l.track_id = t.id WHERE t.artist_id = a AND l.user_id = $1)`, userID, ids)
	if err != nil {
		return nil, err
	}
	never := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		never[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	kept := list[:0]
	for _, x := range list {
		if never[x.group] && sc.dis.artists[x.group] == 0 {
			kept = append(kept, x)
		}
	}
	list = kept[:min(len(kept), mixNeighbours)]
	for _, x := range list {
		x.sim = edgeNorm(x.sim)
	}
	return list, nil
}

// listMixes reads the stored mixes of a person.
func (e *Engine) listMixes(ctx context.Context, userID int64) ([]Mix, error) {
	return readMixes(ctx, e.pool, userID)
}

func readMixes(ctx context.Context, q queryer, userID int64) ([]Mix, error) {
	rows, err := q.Query(ctx, `
		SELECT m.id, m.kind, m.position, m.artist_ids, m.genre, m.album_ids, m.range_used, m.created_at,
		       (SELECT count(*) FROM mix_tracks mt WHERE mt.mix_id = m.id AND `+library.NotDisliked("$1", "mt.track_id")+`)::int,
		       coalesce((SELECT sum(t.duration_ms) FROM mix_tracks mt JOIN tracks t ON t.id = mt.track_id
		                  WHERE mt.mix_id = m.id AND `+library.NotDisliked("$1", "mt.track_id")+`), 0)::bigint
		  FROM mixes m WHERE m.user_id = $1
		 ORDER BY (m.kind = 'discovery'), m.position, m.id`, userID)
	if err != nil {
		return nil, err
	}
	out := []Mix{}
	var artistIDs, albumIDs []int64
	type raw struct{ artists, albums []int64 }
	var raws []raw
	for rows.Next() {
		var m Mix
		var r raw
		if err := rows.Scan(&m.ID, &m.Kind, &m.Position, &r.artists, &m.Genre, &r.albums, &m.RangeUsed, &m.CreatedAt, &m.TrackCount, &m.DurationMS); err != nil {
			rows.Close()
			return nil, err
		}
		if m.Kind == MixDiscovery {
			m.Palette = maxDailyMixes
		} else {
			m.Palette = (m.Position - 1) % maxDailyMixes
		}
		out = append(out, m)
		raws = append(raws, r)
		artistIDs = append(artistIDs, r.artists...)
		albumIDs = append(albumIDs, r.albums...)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	names := map[int64]string{}
	ar, err := q.Query(ctx, `SELECT id, name FROM artists WHERE id = ANY($1)`, artistIDs)
	if err != nil {
		return nil, err
	}
	for ar.Next() {
		var id int64
		var n string
		if err := ar.Scan(&id, &n); err != nil {
			ar.Close()
			return nil, err
		}
		names[id] = n
	}
	ar.Close()
	if err := ar.Err(); err != nil {
		return nil, err
	}
	covers := map[int64]MixAlbum{}
	al, err := q.Query(ctx, `SELECT id, (cover_path IS NOT NULL OR art_path IS NOT NULL), art_rev FROM albums WHERE id = ANY($1)`, albumIDs)
	if err != nil {
		return nil, err
	}
	for al.Next() {
		var a MixAlbum
		if err := al.Scan(&a.ID, &a.HasCover, &a.CoverRev); err != nil {
			al.Close()
			return nil, err
		}
		covers[a.ID] = a
	}
	al.Close()
	if err := al.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Artists = []library.Ref{}
		for _, id := range raws[i].artists {
			if n, ok := names[id]; ok {
				out[i].Artists = append(out[i].Artists, library.Ref{ID: id, Name: n})
			}
		}
		out[i].Albums = []MixAlbum{}
		for _, id := range raws[i].albums {
			if a, ok := covers[id]; ok {
				out[i].Albums = append(out[i].Albums, a)
			}
		}
	}
	return out, nil
}

// Mix returns one mix with its tracks. A mix of another person is not found.
func (e *Engine) Mix(ctx context.Context, userID, id int64) (MixDetail, error) {
	// One snapshot: a regeneration keeps the ID, so without it the description
	// and the tracks could be of two different generations.
	tx, err := e.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return MixDetail{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // read only
	all, err := readMixes(ctx, tx, userID)
	if err != nil {
		return MixDetail{}, err
	}
	var d MixDetail
	found := false
	for _, m := range all {
		if m.ID == id {
			d.Mix, found = m, true
		}
	}
	if !found {
		return MixDetail{}, library.ErrNotFound
	}
	rows, err := tx.Query(ctx, `SELECT mt.track_id, mt.reason FROM mix_tracks mt
		 WHERE mt.mix_id = $1 AND `+library.NotDisliked("$2", "mt.track_id")+` ORDER BY mt.pos`, id, userID)
	if err != nil {
		return MixDetail{}, err
	}
	var ids []int64
	reasons := map[int64]Reason{}
	for rows.Next() {
		var tid int64
		var raw []byte
		if err := rows.Scan(&tid, &raw); err != nil {
			rows.Close()
			return MixDetail{}, err
		}
		var r Reason
		if err := json.Unmarshal(raw, &r); err != nil {
			rows.Close()
			return MixDetail{}, err
		}
		ids = append(ids, tid)
		reasons[tid] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return MixDetail{}, err
	}
	// Gives the connection back before the tracks take another one.
	if err := tx.Rollback(ctx); err != nil {
		return MixDetail{}, err
	}
	tracks, err := e.lib.TracksByIDs(ctx, userID, ids)
	if err != nil {
		return MixDetail{}, err
	}
	d.Tracks = make([]Pick, 0, len(tracks))
	for _, t := range tracks {
		d.Tracks = append(d.Tracks, Pick{Track: t, Reason: reasons[t.ID]})
	}
	return d, nil
}
