package similarity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

type trackRow struct {
	id            int64
	title, artist string
}

// dueTracks lists the tracks Last.fm is asked about: tracks that someone
// played at least minPlays times (skipped plays don't count), liked or disliked
// (discovery pushes down what is similar), and
// that weren't looked up for RecheckAfter. Never looked up come first; at
// most maxTracksPerRun.
func (s *Service) dueTracks(ctx context.Context, lastfm bool) ([]trackRow, error) {
	if !lastfm {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.title, ar.name
		  FROM tracks t
		  JOIN artists ar ON ar.id = t.artist_id
		  LEFT JOIN track_similarity_checked c ON c.track_id = t.id
		 WHERE (c.track_id IS NULL OR c.checked_at < now() - make_interval(secs => $1))
		   AND (EXISTS (SELECT 1 FROM likes l WHERE l.track_id = t.id)
		        OR EXISTS (SELECT 1 FROM dislikes d WHERE d.track_id = t.id)
		        OR EXISTS (SELECT 1 FROM plays p WHERE p.track_id = t.id AND NOT p.skipped
		                    GROUP BY p.user_id HAVING count(*) >= $2))
		 ORDER BY c.checked_at NULLS FIRST, t.id
		 LIMIT $3`, RecheckAfter.Seconds(), minPlays, maxTracksPerRun)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []trackRow
	for rows.Next() {
		var t trackRow
		if err := rows.Scan(&t.id, &t.title, &t.artist); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// trackMatcher finds library tracks for tracks named by Last.fm: by
// recording MBID, else by folded artist name and title.
type trackMatcher struct {
	pool     *pgxpool.Pool
	byArtist map[string]map[string]int64 // folded artist name -> folded title -> track id
}

func newTrackMatcher(pool *pgxpool.Pool) *trackMatcher {
	return &trackMatcher{pool: pool, byArtist: map[string]map[string]int64{}}
}

func (m *trackMatcher) find(ctx context.Context, mbid, artist, title string) (int64, bool, error) {
	if mbid = strings.ToLower(mbid); mbidRe.MatchString(mbid) {
		var id int64
		err := m.pool.QueryRow(ctx, `SELECT id FROM tracks WHERE mbid = $1::uuid ORDER BY id LIMIT 1`, mbid).Scan(&id)
		if err == nil {
			return id, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, false, err
		}
	}
	key := textnorm.Fold(artist)
	if key == "" || textnorm.Fold(title) == "" {
		return 0, false, nil
	}
	titles, ok := m.byArtist[key]
	if !ok {
		titles = map[string]int64{}
		rows, err := m.pool.Query(ctx, `
			SELECT t.title, t.id FROM tracks t
			 WHERE t.artist_id IN (SELECT id FROM artists_by_key(ARRAY[$1::text])) ORDER BY t.id DESC`, key)
		if err != nil {
			return 0, false, err
		}
		for rows.Next() {
			var tt string
			var id int64
			if err := rows.Scan(&tt, &id); err != nil {
				rows.Close()
				return 0, false, err
			}
			titles[textnorm.Fold(tt)] = id // the lowest id wins: rows come in descending order
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, false, err
		}
		m.byArtist[key] = titles
	}
	id, ok := titles[textnorm.Fold(title)]
	return id, ok, nil
}

// processTrack asks Last.fm for tracks similar to t and stores those that
// are in the library. Nothing is stored when the request fails.
func (s *Service) processTrack(ctx context.Context, t trackRow, key string, m *trackMatcher) error {
	sim, err := s.lf.SimilarTracks(ctx, key, t.artist, t.title, lastfmTrackLimit)
	if err != nil {
		return err
	}
	best := map[int64]float64{}
	for _, x := range sim {
		id, ok, err := m.find(ctx, x.MBID, x.Artist, x.Name)
		if err != nil {
			return err
		}
		if !ok || id == t.id {
			continue
		}
		if old, seen := best[id]; !seen || x.Match > old {
			best[id] = x.Match
		}
	}
	var ids []int64
	var scores []float32
	for id, sc := range best {
		ids, scores = append(ids, id), append(scores, float32(sc))
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `DELETE FROM track_similarity WHERE track_id = $1 AND source = $2`, t.id, SourceLastfm); err != nil {
		return err
	}
	if len(ids) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO track_similarity (track_id, similar_track_id, source, score)
			SELECT $1, x.id, $2, x.score FROM unnest($3::bigint[], $4::float4[]) AS x(id, score)`,
			t.id, SourceLastfm, ids, scores); err != nil {
			return fmt.Errorf("store similar tracks: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO track_similarity_checked (track_id) VALUES ($1)
		ON CONFLICT (track_id) DO UPDATE SET checked_at = now()`, t.id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
