package similarity

import (
	"context"
	"fmt"
)

// The local source: things that are listened to together are alike.
//
// A listening session is a run of plays by one user where each play starts
// less than sessionGap after the previous one; skipped plays are ignored.
// Two items (artists, or tracks) are related when they occur in the same
// session. The strength is the cosine of the two items' session sets,
//
//	cos(a, b) = sessions(a, b) / sqrt(sessions(a) * sessions(b)),
//
// which is 1 for items that always appear together and punishes items that
// appear everywhere. Every item keeps its best neighbours, and scores are
// divided by the best one's so they run 0..1 like those of the other sources.
//
// To bound the work, sessions with more than maxSessionArtists distinct
// artists (or maxSessionTracks tracks) are ignored: a shuffle over the whole
// library says little. Tracks of the same album are not related to each
// other (playing an album front to back is no signal), and "Various
// Artists" is left out. Library artists sharing a MusicBrainz ID are
// spellings of one artist: they are not related to each other, and others
// keep only the best-ranked spelling. Everything is computed in SQL.
const (
	sessionGap        = "30 minutes"
	maxSessionArtists = 100
	maxSessionTracks  = 100
	// localArtistsPerArtist and localTracksPerTrack bound the rows kept.
	localArtistsPerArtist = 30
	localTracksPerTrack   = 20
)

// sessionsCTE numbers the sessions of every user and lists the distinct
// items (and the group they belong to) per session. item and grp are SQL
// expressions over the columns of s (artist_key is the same for spellings of
// one artist); two items of the same grp are never related. maxItems limits
// the session size.
func sessionsCTE(item, grp string, maxItems int) string {
	return fmt.Sprintf(`
	p AS (
		SELECT pl.user_id, pl.id, pl.started_at, t.id AS track_id, t.artist_id, t.album_id,
		       coalesce(ar.mbid::text, ar.name_key) AS artist_key,
		       lag(pl.started_at) OVER (PARTITION BY pl.user_id ORDER BY pl.started_at, pl.id) AS prev
		  FROM plays pl JOIN tracks t ON t.id = pl.track_id JOIN artists ar ON ar.id = t.artist_id
		 WHERE NOT pl.skipped
		   AND ar.name_key <> 'various artists'
	), s AS (
		SELECT user_id, track_id, artist_id, album_id, artist_key,
		       sum((prev IS NULL OR started_at - prev >= interval '%[1]s')::int)
		         OVER (PARTITION BY user_id ORDER BY started_at, id) AS sess
		  FROM p
	), u AS (
		SELECT DISTINCT user_id, sess, %[2]s AS item, %[3]s AS grp FROM s
	), u2 AS (
		SELECT * FROM u WHERE (user_id, sess) NOT IN (
			SELECT user_id, sess FROM u GROUP BY user_id, sess HAVING count(*) > %[4]d)
	), n AS (
		SELECT item, count(*) AS n FROM u2 GROUP BY item
	), co AS (
		SELECT a.item AS a, b.item AS b, count(*) AS c
		  FROM u2 a JOIN u2 b ON a.user_id = b.user_id AND a.sess = b.sess AND a.grp <> b.grp
		 GROUP BY a.item, b.item
	), sc AS (
		SELECT co.a, co.b, co.c / sqrt(na.n::float8 * nb.n) AS cos
		  FROM co JOIN n na ON na.item = co.a JOIN n nb ON nb.item = co.b
	), ranked AS (
		SELECT a, b, least(1.0, cos / max(cos) OVER (PARTITION BY a)) AS score,
		       row_number() OVER (PARTITION BY a ORDER BY cos DESC, b) AS rn
		  FROM sc
	)`, sessionGap, item, grp, maxItems)
}

// rebuildLocal recomputes both local sources from the plays of all users.
// Each is replaced in one transaction.
func (s *Service) rebuildLocal(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `DELETE FROM artist_similarity WHERE source = 'local'`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		WITH`+sessionsCTE("artist_id", "artist_key", maxSessionArtists)+`, best AS (
		SELECT DISTINCT ON (r.a, coalesce(ar.mbid::text, ar.name_key))
		       r.a, coalesce(ar.mbid::text, ar.name_key) AS key, ar.mbid, ar.name, ar.id, r.score, r.rn
		  FROM ranked r JOIN artists ar ON ar.id = r.b
		 ORDER BY r.a, coalesce(ar.mbid::text, ar.name_key), r.rn
	), kept AS (
		SELECT *, row_number() OVER (PARTITION BY a ORDER BY rn) AS pos FROM best
	)
		INSERT INTO artist_similarity (artist_id, source, similar_key, similar_mbid, similar_name, similar_artist_id, score)
		SELECT a, 'local', key, mbid, name, id, score FROM kept WHERE pos <= $1`, localArtistsPerArtist); err != nil {
		return fmt.Errorf("artists: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM track_similarity WHERE source = 'local'`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		WITH`+sessionsCTE("track_id", "album_id", maxSessionTracks)+`
		INSERT INTO track_similarity (track_id, similar_track_id, source, score)
		SELECT a, b, 'local', score FROM ranked WHERE rn <= $1`, localTracksPerTrack); err != nil {
		return fmt.Errorf("tracks: %w", err)
	}
	return tx.Commit(ctx)
}
