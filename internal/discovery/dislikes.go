package discovery

import (
	"context"
	"math"
	"slices"
)

// What a dislike does beyond removing the song itself (see score).
const (
	// The artist penalty grows with the net dislikes of an artist (dislikes
	// minus likes): dislikeArtistPenalty*(1-exp(-net/dislikeArtistScale)).
	dislikeArtistPenalty = 0.8
	dislikeArtistScale   = 3.0
	// dislikeSimilarPenalty times the best track_similarity score to a
	// disliked song.
	dislikeSimilarPenalty = 0.4
)

// dislikes is what the dislikes of one person mean for discovery.
type dislikes struct {
	// tracks are never offered: the disliked songs and the same songs on other
	// releases (same artist and title). ids is the same as a list, never nil.
	tracks map[int64]bool
	ids    []int64
	// artists holds the net dislikes of the artists that have more dislikes
	// than likes.
	artists map[int64]int
}

// loadDislikes reads the dislikes of a person; without any it is one query.
func (e *Engine) loadDislikes(ctx context.Context, userID int64) (*dislikes, error) {
	d := &dislikes{tracks: map[int64]bool{}, ids: []int64{}, artists: map[int64]int{}}
	rows, err := e.pool.Query(ctx, `
		SELECT t.id, t.artist_id
		  FROM dislikes d
		  JOIN tracks dt ON dt.id = d.track_id
		  JOIN tracks t ON t.artist_id = dt.artist_id AND (t.id = dt.id OR dt.title_key <> '' AND t.title_key = dt.title_key)
		 WHERE d.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	artists := map[int64]bool{}
	for rows.Next() {
		var id, artist int64
		if err := rows.Scan(&id, &artist); err != nil {
			rows.Close()
			return nil, err
		}
		d.tracks[id], artists[artist] = true, true
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(artists) == 0 {
		return d, err
	}
	for id := range d.tracks {
		d.ids = append(d.ids, id)
	}
	slices.Sort(d.ids)
	aids := make([]int64, 0, len(artists))
	for id := range artists {
		aids = append(aids, id)
	}
	rows, err = e.pool.Query(ctx, `
		SELECT artist_id, sum(n)::int FROM (
		  SELECT t.artist_id, 1 AS n FROM dislikes d JOIN tracks t ON t.id = d.track_id WHERE d.user_id = $1
		  UNION ALL
		  SELECT t.artist_id, -1 FROM likes l JOIN tracks t ON t.id = l.track_id WHERE l.user_id = $1 AND t.artist_id = ANY($2)) x
		 GROUP BY artist_id HAVING sum(n) > 0`, userID, aids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		d.artists[id] = n
	}
	return d, rows.Err()
}

// artistPenalty is what the net dislikes of an artist take off a score.
func (d *dislikes) artistPenalty(artistID int64) float64 {
	return dislikeArtistPenalty * (1 - math.Exp(-float64(d.artists[artistID])/dislikeArtistScale))
}

// dislikedArtists are the artists with net dislikes, never nil.
func (d *dislikes) dislikedArtists() []int64 {
	out := make([]int64, 0, len(d.artists))
	for id := range d.artists {
		out = append(out, id)
	}
	return out
}

// dislikedNeighbours returns the tracks related to a disliked song in
// track_similarity (either direction) with the best score of the relation.
func (e *Engine) dislikedNeighbours(ctx context.Context, d *dislikes) (map[int64]float64, error) {
	out := map[int64]float64{}
	if len(d.ids) == 0 {
		return out, nil
	}
	rows, err := e.pool.Query(ctx, `
		SELECT id, max(score)::float8
		  FROM (SELECT similar_track_id AS id, score FROM track_similarity WHERE track_id = ANY($1)
		        UNION ALL
		        SELECT track_id, score FROM track_similarity WHERE similar_track_id = ANY($1)) n
		 GROUP BY id`, d.ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var score float64
		if err := rows.Scan(&id, &score); err != nil {
			return nil, err
		}
		out[id] = score
	}
	return out, rows.Err()
}
