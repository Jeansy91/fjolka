package discovery

import (
	"context"
	"math"
	"time"
)

// weights are the terms of the score for one stop of the discovery range.
//
//	score = sim*wSim + affinity*wAff*(0.35+0.65*sim)   (wAff > 0; unrelated favourites count a third)
//	      + wNewTrack*[track never played] + wNewArtist*[artist never played]
//	      + wDeep*deepness + wSecond*[reached over a second-degree artist]
//	      + boostFresh*[unplayed track of an album fetched for the person lately]
//	      - penalties + jitter
//
// wNewArtist is not given to an artist with net dislikes (dislikes minus
// likes, floor 0). Penalties include the dislikes of the person:
// dislikeArtistPenalty*(1-exp(-net/3)) for the artist (not for the seed artist
// of an artist radio) and dislikeSimilarPenalty*(best track_similarity score to
// a disliked song). Disliked songs themselves are dropped.
//
// In daily mixes and playlist suggestions the relation of a similar artist
// includes how well it fits, relative to the best one (see fit.go).
type weights struct{ sim, aff, newTrack, newArtist, deep, second float64 }

// rangeWeights by range: 0 favourites, 1 familiar, 2 close, 3 new, 4 uncharted.
var rangeWeights = [MaxRange + 1]weights{
	{sim: 0.8, aff: 1.5, newTrack: -0.5, newArtist: -0.4},
	{sim: 1.0, aff: 1.0, newTrack: -0.2, newArtist: -0.1},
	{sim: 1.0, aff: 0.5},
	{sim: 1.0, aff: 0.0, newTrack: 0.3, newArtist: 0.25, deep: 0.15, second: 0.15},
	{sim: 0.9, aff: -0.35, newTrack: 0.6, newArtist: 0.5, deep: 0.35, second: 0.3},
}

// Penalties and the strength of the random jitter.
const (
	penaltyRecentPlay   = 2.0 // played within the last two hours
	penaltyRecentSkip   = 0.7 // skipped within the last 30 days
	penaltyRadioRepeat  = 1.2 // already played in this radio in the last 6 hours
	penaltyRadioSkip    = 0.9 // per skip of the artist in this radio (at most 3)
	boostRadioComplete  = 0.25
	jitterStrength      = 0.12
	recentPlayWindow    = 2 * time.Hour
	recentSkipWindow    = 30 * 24 * time.Hour
	radioAdaptWindowStr = "6 hours"
)

// simParts: strength of the relations that don't come with a score.
const (
	simSameArtist  = 0.65
	simGenre       = 0.4
	simDecade      = 0.15
	simFavourite   = 0.1
	artistPlayHalf = 15.0
	trackPlayHalf  = 4.0
)

// score fills in the user's signals for every candidate, drops those that
// don't belong (disliked songs, and intros and the like that aren't liked),
// and scores the rest. Mixes, radios and playlist suggestions all pass through
// here. The seed of a song radio is no candidate, so it stays even if it is an
// intro.
func (e *Engine) score(ctx context.Context, userID int64, sc *seedCtx, o Options, cands map[int64]*cand) error {
	if sc.dis == nil {
		var err error
		if sc.dis, err = e.loadDislikes(ctx, userID); err != nil {
			return err
		}
	}
	for id := range sc.dis.tracks {
		delete(cands, id)
	}
	if len(cands) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(cands))
	for id := range cands {
		ids = append(ids, id)
	}
	rows, err := e.pool.Query(ctx, `
		SELECT t.id, t.artist_id, ar.name, ar.credit_ids, t.title,
		       coalesce($2::text <> '' AND (lower(t.genre) = $2 OR lower(al.genre) = $2), false),
		       coalesce($3::int > 0 AND coalesce(t.year, al.year) BETWEEN $3 AND $3 + 9, false),
		       EXISTS (SELECT 1 FROM likes lk WHERE lk.user_id = $1 AND lk.track_id = t.id),
		       coalesce(pl.plays, 0), pl.last, coalesce(pl.recent_skip, false), pop.listens
		  FROM tracks t
		  JOIN artists ar ON ar.id = t.artist_id
		  JOIN albums al ON al.id = t.album_id
		  LEFT JOIN (SELECT track_id, count(*) FILTER (WHERE NOT skipped)::int AS plays, max(started_at) AS last,
		                    bool_or(skipped AND started_at > now() - interval '30 days') AS recent_skip
		               FROM plays WHERE user_id = $1 AND track_id = ANY($4) GROUP BY track_id) pl ON pl.track_id = t.id
		  LEFT JOIN track_popularity pop ON pop.track_id = t.id
		 WHERE t.id = ANY($4)`, userID, sc.genre, sc.decade, ids)
	if err != nil {
		return err
	}
	artistSet := map[int64]bool{}
	for rows.Next() {
		var id int64
		var genre, decade, liked, skip bool
		var aid int64
		var artist, title string
		var credits []int64
		var plays int
		var last *time.Time
		var listens *int64
		if err := rows.Scan(&id, &aid, &artist, &credits, &title, &genre, &decade, &liked, &plays, &last, &skip, &listens); err != nil {
			rows.Close()
			return err
		}
		c := cands[id]
		c.artistID, c.artistName, c.credits, c.title = aid, artist, credits, title
		c.genreMatch, c.decadeMatch, c.liked, c.plays, c.last, c.recentSkip, c.listens = genre, decade, liked, plays, last, skip, listens
		artistSet[aid] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, c := range cands {
		if c.artistID == 0 { // deleted meanwhile
			delete(cands, id)
		}
	}
	// Only now is it known what is liked.
	if err := e.dropInterludes(ctx, cands); err != nil {
		return err
	}

	// What the person did with the artists.
	aids := make([]int64, 0, len(artistSet))
	for id := range artistSet {
		aids = append(aids, id)
	}
	apl := map[int64]int{}
	alk := map[int64]int{}
	rows, err = e.pool.Query(ctx, `
		SELECT t.artist_id, count(*) FILTER (WHERE NOT p.skipped)::int
		  FROM plays p JOIN tracks t ON t.id = p.track_id
		 WHERE p.user_id = $1 AND t.artist_id = ANY($2)
		 GROUP BY t.artist_id`, userID, aids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		apl[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = e.pool.Query(ctx, `
		SELECT t.artist_id, count(*)::int FROM likes l JOIN tracks t ON t.id = l.track_id
		 WHERE l.user_id = $1 AND t.artist_id = ANY($2) GROUP BY t.artist_id`, userID, aids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		alk[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// Adaptation: what happened in this radio during the last hours.
	type radioStat struct{ skips, done int }
	radioArtist := map[int64]*radioStat{}
	radioTrack := map[int64]bool{}
	if sc.kind != KindCluster { // mixes have no skips to adapt to
		rows, err = e.pool.Query(ctx, `
			SELECT t.artist_id, p.track_id, p.skipped
			  FROM plays p JOIN tracks t ON t.id = p.track_id
			 WHERE p.user_id = $1 AND p.context = $2 AND p.started_at > now() - interval '`+radioAdaptWindowStr+`'`,
			userID, Seed{Kind: sc.kind, ID: seedID(sc)}.Context())
		if err != nil {
			return err
		}
		for rows.Next() {
			var aid, tid int64
			var skipped bool
			if err := rows.Scan(&aid, &tid, &skipped); err != nil {
				rows.Close()
				return err
			}
			st := radioArtist[aid]
			if st == nil {
				st = &radioStat{}
				radioArtist[aid] = st
			}
			if skipped {
				st.skips++
			} else {
				st.done++
			}
			radioTrack[tid] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	if sc.fresh == nil {
		if sc.fresh, err = e.freshFetched(ctx, userID); err != nil {
			return err
		}
	}

	disliked, err := e.dislikedNeighbours(ctx, sc.dis)
	if err != nil {
		return err
	}

	w := rangeWeights[o.Range]
	now := time.Now()
	for id, c := range cands {
		c.artistPlays, c.artistLikes = apl[c.artistID], alk[c.artistID]
		// Favourites that have nothing to do with the seed only join when the
		// graph has too little to offer.
		if c.fav && !c.sameArtist && c.artSum == 0 && c.second == 0 && c.trackExt == 0 && c.trackLocal == 0 &&
			!c.genreMatch && !c.decadeMatch && !sc.thin {
			delete(cands, id)
			continue
		}

		parts := []float64{
			min(1, c.trackExt+c.trackLocal),
			c.artSum,
			c.second,
		}
		if c.sameArtist {
			parts = append(parts, simSameArtist)
		}
		if c.genreMatch {
			parts = append(parts, simGenre)
		}
		if c.decadeMatch {
			parts = append(parts, simDecade)
		}
		if c.fav {
			parts = append(parts, simFavourite)
		}
		c.sim = 1
		for _, p := range parts {
			c.sim *= 1 - min(max(p, 0), 0.99)
		}
		c.sim = 1 - c.sim

		aff := 0.0
		if c.liked {
			aff += 0.5
		}
		aff += 0.3 * (1 - math.Exp(-float64(c.plays)/trackPlayHalf))
		aff += 0.2 * (1 - math.Exp(-(float64(c.artistPlays)/artistPlayHalf + float64(c.artistLikes)/2)))
		affTerm := w.aff * aff
		if w.aff > 0 {
			affTerm *= 0.35 + 0.65*c.sim
		}

		s := w.sim*c.sim + affTerm
		if c.plays == 0 {
			s += w.newTrack
		}
		if c.artistPlays == 0 && c.artistLikes == 0 && sc.dis.artists[c.artistID] == 0 {
			s += w.newArtist
		}
		if c.second > 0 && c.artSum == 0 && !c.sameArtist {
			s += w.second
		}
		s += w.deep * deepness(c)
		// New music loaded for the person: unplayed tracks of it get a lift, but
		// only here, among the candidates that belong to the seed anyway.
		if f, ok := sc.fresh[id]; ok && c.plays == 0 {
			c.fresh = &f
			s += boostFresh
		}

		if c.last != nil && now.Sub(*c.last) < recentPlayWindow {
			s -= penaltyRecentPlay
		}
		if c.recentSkip {
			s -= penaltyRecentSkip
		}
		if radioTrack[c.id] {
			s -= penaltyRadioRepeat
		}
		c.penalty = dislikeSimilarPenalty * disliked[id]
		if sc.kind != KindArtist || c.artistID != sc.artistID {
			c.penalty += sc.dis.artistPenalty(c.artistID)
		}
		s -= c.penalty
		if st := radioArtist[c.artistID]; st != nil {
			s -= penaltyRadioSkip * float64(min(st.skips, 3))
			s += boostRadioComplete * float64(min(st.done, 3))
		}
		c.score = s + jitterStrength*e.jitter()
	}
	return nil
}

// deepness is 1 for a recording hardly anybody listens to and 0 for a hit;
// unknown popularity counts as in between.
func deepness(c *cand) float64 {
	if c.listens == nil {
		return 0.5
	}
	return 1 - min(1, math.Log10(float64(*c.listens)+1)/7)
}

func seedID(sc *seedCtx) int64 {
	if sc.kind == KindTrack {
		return sc.trackID
	}
	return sc.artistID
}
