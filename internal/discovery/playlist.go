package discovery

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/metadata"
)

// Limits of playlist suggestions.
const (
	// MaxSuggestions is the most suggestions one request returns.
	MaxSuggestions = 100
	// playlistArtists is the number of artists of a playlist that take part.
	playlistArtists = 30
	// playlistSeedTracks are the playlist songs whose neighbours count.
	playlistSeedTracks = seedTrackNeighbors
	// ownArtistPenalty lowers the songs of artists that are already in the
	// playlist (joint credits included), so suggestions bring other artists
	// along.
	ownArtistPenalty = 0.2
)

// PlaylistSuggestions returns up to n songs that fit a playlist but are not
// in it: those of the artists it has the most songs of, of similar artists and
// of related songs, scored for the discovery range of the person. Other
// artists have to fit the genres of the playlist as a whole (see fit.go).
// Songs in the playlist (trackIDs) and in exclude (suggestions that were shown
// or dismissed) are never returned. Artists are kept apart as in a radio.
func (e *Engine) PlaylistSuggestions(ctx context.Context, userID int64, trackIDs, exclude []int64, n, rng int) ([]Pick, error) {
	rng = min(max(rng, 0), MaxRange)
	n = min(max(n, 0), MaxSuggestions)
	if n == 0 || len(trackIDs) == 0 {
		return []Pick{}, nil
	}

	// The artists of the playlist, weighted by their number of songs.
	rows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, ar.name, ar.credit_ids, count(*)::float8
		  FROM unnest($1::bigint[]) AS w(id)
		  JOIN tracks t ON t.id = w.id
		  JOIN artists ar ON ar.id = t.artist_id
		 GROUP BY t.artist_id, ar.name, ar.credit_ids
		 ORDER BY count(*) DESC, t.artist_id
		 LIMIT $2`, trackIDs, playlistArtists*2)
	if err != nil {
		return nil, err
	}
	var members []tasteArtist
	own := map[int64]bool{} // the persons of the members
	for rows.Next() {
		var a tasteArtist
		var credits []int64
		if err := rows.Scan(&a.id, &a.name, &credits, &a.weight); err != nil {
			rows.Close()
			return nil, err
		}
		if metadata.IsVarious(a.name) || metadata.IsUnknown(a.name) || len(members) >= playlistArtists {
			continue
		}
		members = append(members, a)
		own[personOf(a.id, credits)] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(members) == 0 { // only compilations and unknown artists: nothing to go by
		return []Pick{}, nil
	}

	sc := &seedCtx{kind: KindCluster, members: members, trackTitles: map[int64]string{},
		artistID: members[0].id, artistName: members[0].name,
		exclude: make(map[int64]bool, len(trackIDs)+len(exclude))}
	for _, id := range trackIDs {
		sc.exclude[id] = true
	}
	for _, id := range exclude {
		sc.exclude[id] = true
	}
	sc.excludeIDs = make([]int64, 0, len(sc.exclude))
	for id := range sc.exclude {
		sc.excludeIDs = append(sc.excludeIDs, id)
	}
	sort.Slice(sc.excludeIDs, func(i, j int) bool { return sc.excludeIDs[i] < sc.excludeIDs[j] })

	// The genre most songs carry, for a thin similarity graph.
	var label *string
	if err := e.pool.QueryRow(ctx, `
		SELECT g FROM (
		  SELECT btrim(coalesce(nullif(t.genre, ''), nullif(al.genre, ''))) AS g, count(*) AS n
		    FROM unnest($1::bigint[]) AS w(id) JOIN tracks t ON t.id = w.id JOIN albums al ON al.id = t.album_id
		   GROUP BY g) x
		 WHERE g IS NOT NULL AND g <> ''
		 ORDER BY n DESC, g LIMIT 1`, trackIDs).Scan(&label); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if label != nil {
		sc.genreLabel, sc.genre = *label, strings.ToLower(*label)
	}

	if sc.dis, err = e.loadDislikes(ctx, userID); err != nil {
		return nil, err
	}

	// The songs of the playlist the person plays most (then any): their
	// neighbours in the song graph are the best hints.
	srows, err := e.pool.Query(ctx, `
		SELECT w.id
		  FROM unnest($2::bigint[]) AS w(id)
		  LEFT JOIN (SELECT track_id, count(*) AS n FROM plays
		              WHERE user_id = $1 AND NOT skipped AND track_id = ANY($2) GROUP BY track_id) pl ON pl.track_id = w.id
		 WHERE w.id <> ALL($4)
		 GROUP BY w.id, pl.n
		 ORDER BY coalesce(pl.n, 0) DESC, random()
		 LIMIT $3`, userID, trackIDs, playlistSeedTracks, sc.dis.ids)
	if err != nil {
		return nil, err
	}
	for srows.Next() {
		var id int64
		if err := srows.Scan(&id); err != nil {
			srows.Close()
			return nil, err
		}
		sc.trackIDs = append(sc.trackIDs, id)
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return nil, err
	}

	o := Options{Range: rng, Limit: n}
	cands, err := e.clusterCandidates(ctx, userID, sc, rng)
	if err != nil {
		return nil, err
	}
	if err := e.score(ctx, userID, sc, o, cands); err != nil {
		return nil, err
	}
	for _, c := range cands {
		if own[personOf(c.artistID, c.credits)] {
			c.score -= ownArtistPenalty
		}
	}
	order := e.sequence(sc, o, nil, pool{cands: values(cands), quota: n, raw: true})
	picks, err := e.picks(ctx, userID, sc, o, order)
	if err != nil {
		return nil, err
	}
	return picks, nil
}
