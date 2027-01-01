package artistnames

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const various = `'` + musicbrainz.VariousArtistsID + `'`

// mergeSQL sets merged_into. The members of an ID are its rows that carry one
// of its names; others with the ID ("X feat. Y") stay on their own. The main
// one is named like the current name, else it is the one that is main already,
// else the one with the most albums, else the oldest.
const mergeSQL = `
WITH member AS (
    SELECT a.id, a.mbid, n.kind = 'current' AS current,
           EXISTS (SELECT 1 FROM artists x WHERE x.merged_into = a.id AND x.mbid = a.mbid) AS was_main,
           coalesce(c.n, 0) AS albums
      FROM artists a
      JOIN artist_names n ON n.mbid = a.mbid AND n.name_key = a.name_key
      LEFT JOIN (SELECT coalesce(credited_artist_id, artist_id) AS id, count(*) AS n FROM albums GROUP BY 1) c ON c.id = a.id
     WHERE a.mbid <> ` + various + `
), ranked AS (
    SELECT id, first_value(id) OVER (PARTITION BY mbid ORDER BY current DESC, was_main DESC, albums DESC, id) AS main
      FROM member
)
UPDATE artists a SET merged_into = w.main
  FROM (SELECT x.id, r.main FROM artists x LEFT JOIN ranked r ON r.id = x.id AND r.main <> x.id) w
 WHERE a.id = w.id AND a.merged_into IS DISTINCT FROM w.main`

// moveSQL points tracks and albums at the main artist of the name in their
// tags. It also repairs what a scan wrote meanwhile and undoes merges.
func moveSQL(table, also string) string {
	return `
UPDATE ` + table + ` t SET artist_id = coalesce(a.merged_into, a.id),
       credited_artist_id = CASE WHEN a.merged_into IS NOT NULL THEN a.id END` + also + `
  FROM artists a
 WHERE a.id = coalesce(t.credited_artist_id, t.artist_id)
   AND (t.artist_id, t.credited_artist_id) IS DISTINCT FROM
       (coalesce(a.merged_into, a.id), CASE WHEN a.merged_into IS NOT NULL THEN a.id END)`
}

// personSQL moves what belongs to a merged row to the main one.
var personSQL = []string{
	`INSERT INTO artist_likes (user_id, artist_id, created_at)
	 SELECT l.user_id, a.merged_into, l.created_at FROM artist_likes l JOIN artists a ON a.id = l.artist_id
	  WHERE a.merged_into IS NOT NULL
	 ON CONFLICT DO NOTHING`,
	`DELETE FROM artist_likes l USING artists a WHERE a.id = l.artist_id AND a.merged_into IS NOT NULL`,
	`INSERT INTO artist_ratings (user_id, artist_id, rating, updated_at)
	 SELECT r.user_id, a.merged_into, r.rating, r.updated_at FROM artist_ratings r JOIN artists a ON a.id = r.artist_id
	  WHERE a.merged_into IS NOT NULL
	 ON CONFLICT DO NOTHING`,
	`DELETE FROM artist_ratings r USING artists a WHERE a.id = r.artist_id AND a.merged_into IS NOT NULL`,
	`DELETE FROM artist_similarity s USING artists a WHERE a.id = s.artist_id AND a.merged_into IS NOT NULL`,
	`UPDATE artist_similarity s SET similar_artist_id = nullif(a.merged_into, s.artist_id)
	   FROM artists a WHERE a.id = s.similar_artist_id AND a.merged_into IS NOT NULL`,
	`UPDATE mixes m SET artist_ids = (
	     SELECT array_agg(y.id ORDER BY y.pos)
	       FROM (SELECT main_artist(x.id) AS id, min(x.pos) AS pos
	               FROM unnest(m.artist_ids) WITH ORDINALITY AS x(id, pos) GROUP BY 1) y)
	  WHERE m.artist_ids && ARRAY(SELECT id FROM artists WHERE merged_into IS NOT NULL)`,
}

// altSQL sets alt_keys: the current and former names of an artist whose row
// carries one of its names, and the names merged into it, without its own.
const altSQL = `
WITH k AS (
    SELECT a.id, n.name_key AS key
      FROM artists a
      JOIN artist_names own ON own.mbid = a.mbid AND own.name_key = a.name_key
      JOIN artist_names n ON n.mbid = a.mbid AND n.kind IN ('current', 'former') AND n.name_key <> a.name_key
     WHERE a.merged_into IS NULL AND a.mbid <> ` + various + `
    UNION
    SELECT merged_into, name_key FROM artists WHERE merged_into IS NOT NULL
), want AS (
    SELECT id, string_agg(key, E'\n' ORDER BY key) AS keys FROM k GROUP BY id
)
UPDATE artists a SET alt_keys = w.keys
  FROM (SELECT x.id, want.keys FROM artists x LEFT JOIN want USING (id)) w
 WHERE a.id = w.id AND a.alt_keys IS DISTINCT FROM w.keys`

// named selects the artists whose songs and albums may carry other names in
// their search keys.
const named = `SELECT id FROM artists WHERE alt_keys IS NOT NULL OR merged_into IS NOT NULL`

// otherNames are the names of the main artist m that are not the one in the
// tags (own).
const otherNames = `(SELECT string_agg(k, ' ' ORDER BY k)
        FROM unnest(array_append(string_to_array(m.alt_keys, E'\n'), m.name_key)) AS k WHERE k <> own.name_key)`

// The search keys are what the scanner writes, followed by the other names.
var searchSQL = []string{`
UPDATE tracks t SET search_key = w.key
  FROM (SELECT t.id, concat_ws(' ', nullif(t.title_key, ''), nullif(own.name_key, ''), nullif(al.title_key, ''), ` + otherNames + `) AS key
          FROM tracks t
          JOIN artists m ON m.id = t.artist_id
          JOIN artists own ON own.id = coalesce(t.credited_artist_id, t.artist_id)
          JOIN albums al ON al.id = t.album_id
         WHERE t.artist_id = ANY($1)) w
 WHERE t.id = w.id AND t.search_key <> w.key`, `
UPDATE albums al SET search_key = w.key
  FROM (SELECT al.id, concat_ws(' ', nullif(al.title_key, ''), nullif(own.name_key, ''), ` + otherNames + `) AS key
          FROM albums al
          JOIN artists m ON m.id = al.artist_id
          JOIN artists own ON own.id = coalesce(al.credited_artist_id, al.artist_id)
         WHERE al.artist_id = ANY($1)) w
 WHERE al.id = w.id AND al.search_key <> w.key`}

// Reconcile brings the library in line with the names: which rows are one
// artist, where tracks and albums point, what people had on the merged rows,
// the other names artists, albums and songs are found by, and the single
// artists of joint credits. It runs in one
// transaction and changes nothing when nothing changed.
func Reconcile(ctx context.Context, pool *pgxpool.Pool) error {
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, 0)`, db.ArtistNamesLockClass); err != nil {
			return err
		}
		// Also those that had other names, whose search keys lose them again.
		before, err := ids(ctx, tx, named)
		if err != nil {
			return err
		}
		stmts := []string{
			mergeSQL,
			moveSQL("tracks", ""),
			// updated_at tells Subsonic apps that the library changed.
			moveSQL("albums", ", updated_at = now()"),
		}
		stmts = append(append(stmts, personSQL...), altSQL)
		for _, q := range stmts {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		if err := saveCredits(ctx, tx); err != nil {
			return err
		}
		after, err := ids(ctx, tx, named)
		if err != nil {
			return err
		}
		affected := slices.Concat(before, after)
		if len(affected) == 0 {
			return nil
		}
		for _, q := range searchSQL {
			if _, err := tx.Exec(ctx, q, affected); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("merge artist names: %w", err)
	}
	return nil
}

func ids(ctx context.Context, tx pgx.Tx, q string) ([]int64, error) {
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
