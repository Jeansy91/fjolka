package discovery

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/metadata"
)

// Rediscovery is an album the person used to like but has not heard for a
// while.
type Rediscovery struct {
	Album library.Album `json:"album"`
	// Plays counts the plays of its songs that were not skipped.
	Plays int `json:"plays"`
	// LastPlayedAt is nil when the album was never played.
	LastPlayedAt *time.Time `json:"lastPlayedAt"`
	LikedSongs   int        `json:"likedSongs"`
}

const (
	// rediscoverQuiet: an album played within these days is not forgotten.
	rediscoverQuiet = 90
	// An album counts as liked before with this many plays or liked songs.
	rediscoverMinPlays = 5
	rediscoverMinLikes = 2
	// rediscoverLikeWeight is what a liked song counts compared to a play.
	rediscoverLikeWeight = 3
	rediscoverPool       = 30
)

// Rediscover returns albums the person played often or liked several songs
// of, but did not play in the last 90 days. They are a random selection of
// the strongest ones, at most one per album artist. Only the plays and likes
// of the person are read; neither the time of a like nor the date an album
// was added says anything here (imports and the first scan set them all to
// the same moment).
func (e *Engine) Rediscover(ctx context.Context, userID int64, limit int) ([]Rediscovery, error) {
	limit = min(max(limit, 1), 20)
	rows, err := e.pool.Query(ctx, `
		SELECT x.album_id, x.plays, x.last, x.liked, al.artist_id, ar.name
		  FROM (SELECT album_id, sum(plays)::int AS plays, max(last) AS last, sum(liked)::int AS liked
		          FROM (SELECT t.album_id, count(*) FILTER (WHERE NOT p.skipped) AS plays, max(p.started_at) AS last, 0 AS liked
		                  FROM plays p JOIN tracks t ON t.id = p.track_id
		                 WHERE p.user_id = $1 GROUP BY t.album_id
		                UNION ALL
		                SELECT t.album_id, 0, NULL, count(*)
		                  FROM likes l JOIN tracks t ON t.id = l.track_id
		                 WHERE l.user_id = $1 GROUP BY t.album_id) y
		         GROUP BY album_id
		        HAVING (max(last) IS NULL OR max(last) < $2::timestamptz - make_interval(days => $3::int))
		           AND (sum(plays) >= $4 OR sum(liked) >= $5)) x
		  JOIN albums al ON al.id = x.album_id
		  JOIN artists ar ON ar.id = al.artist_id
		 ORDER BY x.plays + $6::int * x.liked DESC, x.album_id`,
		userID, e.now(), rediscoverQuiet, rediscoverMinPlays, rediscoverMinLikes, rediscoverLikeWeight)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pool []int64
	found := map[int64]Rediscovery{}
	seen := map[int64]bool{}
	for len(pool) < rediscoverPool && rows.Next() {
		var id, artistID int64
		var name string
		var r Rediscovery
		if err := rows.Scan(&id, &r.Plays, &r.LastPlayedAt, &r.LikedSongs, &artistID, &name); err != nil {
			return nil, err
		}
		if seen[artistID] || metadata.IsVarious(name) || metadata.IsUnknown(name) {
			continue
		}
		seen[artistID] = true
		if r.LastPlayedAt != nil {
			t := r.LastPlayedAt.UTC()
			r.LastPlayedAt = &t
		}
		found[id] = r
		pool = append(pool, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Another selection on every visit; not even the strongest is fixed.
	rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] }) //nolint:gosec // variety, not security
	albums, err := e.lib.AlbumsByIDs(ctx, pool[:min(len(pool), limit)])
	if err != nil {
		return nil, err
	}
	out := make([]Rediscovery, 0, len(albums))
	for _, a := range albums {
		r := found[a.ID]
		r.Album = a
		out = append(out, r)
	}
	return out, nil
}
