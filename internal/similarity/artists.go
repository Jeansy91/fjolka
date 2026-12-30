package similarity

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/listenbrainz"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

var mbidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type artistRow struct {
	id   int64
	name string
	mbid string
}

// dueArtists lists the artists to look up: never checked first, then the
// ones not checked for RecheckAfter, oldest first.
func (s *Service) dueArtists(ctx context.Context, lastfm bool) ([]artistRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ar.id, ar.name, coalesce(ar.mbid::text, '')
		  FROM artists ar
		 WHERE (ar.similarity_checked_at IS NULL OR ar.similarity_checked_at < now() - make_interval(secs => $1))
		   AND `+eligible(lastfm)+`
		 ORDER BY ar.similarity_checked_at NULLS FIRST, ar.id`, RecheckAfter.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []artistRow
	for rows.Next() {
		var a artistRow
		if err := rows.Scan(&a.id, &a.name, &a.mbid); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// edge is one similar artist as a source reported it.
type edge struct {
	key, mbid, name, nameKey string
	score                    float64
}

// newEdge builds an edge; invalid MusicBrainz IDs are dropped, and the key
// is the ID if there is one, else the folded name.
func newEdge(mbid, name string, score float64) (edge, bool) {
	mbid = strings.ToLower(strings.TrimSpace(mbid))
	if !mbidRe.MatchString(mbid) {
		mbid = ""
	}
	name = strings.TrimSpace(name)
	e := edge{mbid: mbid, name: name, nameKey: textnorm.Fold(name), score: score}
	switch {
	case mbid != "":
		e.key = mbid
		if name == "" {
			e.name = mbid
		}
	case name != "":
		e.key = e.nameKey
	default:
		return e, false
	}
	return e, true
}

// finishEdges drops the artist itself and duplicates (the best score wins),
// sorts best first, keeps at most limit and scales scores to 0..1 relative to
// the best one. If the source gives no usable scores the rank decides.
func finishEdges(list []edge, self artistRow, limit int) []edge {
	selfKey := textnorm.Fold(self.name)
	best := map[string]int{}
	var out []edge
	for _, e := range list {
		if e.mbid != "" && e.mbid == self.mbid || e.nameKey == selfKey {
			continue
		}
		if i, ok := best[e.key]; ok {
			if e.score > out[i].score {
				out[i].score = e.score
			}
			continue
		}
		best[e.key] = len(out)
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	if len(out) > limit {
		out = out[:limit]
	}
	if len(out) == 0 {
		return nil
	}
	top := out[0].score
	for i := range out {
		if top > 0 && !math.IsInf(top, 0) {
			out[i].score = min(out[i].score/top, 1)
		} else {
			out[i].score = 1 - float64(i)/float64(len(out))
		}
	}
	return out
}

// processArtist asks the online sources about one artist and stores the
// answers. Nothing is stored when a request fails, so the artist stays due.
// "Nothing known" is an answer: the old rows of that source go away.
//
// The exception is play counts ListenBrainz refuses without a token: the rest
// is stored, and noPop is set so the run doesn't ask for them again.
func (s *Service) processArtist(ctx context.Context, a artistRow, lfKey string, noPop *bool) error {
	bySource := map[string][]edge{}
	var pop []popular
	if s.lb != nil && a.mbid != "" {
		sim, err := s.lb.SimilarArtists(ctx, a.mbid)
		if err != nil {
			return err
		}
		var list []edge
		for _, x := range sim {
			if e, ok := newEdge(x.MBID, x.Name, x.Score); ok {
				list = append(list, e)
			}
		}
		bySource[SourceListenBrainz] = finishEdges(list, a, 50)

		if !*noPop {
			pop, err = s.popularity(ctx, a.id)
			switch {
			case errors.Is(err, listenbrainz.ErrUnauthorized):
				*noPop = true
				s.log.Warn("ListenBrainz refused the play counts, skipping them for this run", "err", logsafe.Err(err))
			case err != nil:
				return err
			}
		}
	}
	if lfKey != "" && s.lf != nil {
		sim, err := s.lf.SimilarArtists(ctx, lfKey, a.mbid, a.name, lastfmArtistLimit)
		if err != nil {
			return err
		}
		var list []edge
		for _, x := range sim {
			if e, ok := newEdge(x.MBID, x.Name, x.Match); ok {
				list = append(list, e)
			}
		}
		bySource[SourceLastfm] = finishEdges(list, a, lastfmArtistLimit)
	}
	return s.saveArtist(ctx, a.id, bySource, pop)
}

type popular struct {
	mbid      string
	listeners int64
	listens   int64
}

// popularity asks ListenBrainz for the play counts of the artist's recordings
// in the library.
func (s *Service) popularity(ctx context.Context, artistID int64) ([]popular, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT mbid::text FROM tracks WHERE artist_id = $1 AND mbid IS NOT NULL ORDER BY 1`, artistID)
	if err != nil {
		return nil, err
	}
	mbids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	recs, err := s.lb.RecordingPopularity(ctx, mbids)
	if err != nil {
		return nil, err
	}
	var out []popular
	seen := map[string]bool{}
	for _, r := range recs {
		id := strings.ToLower(r.MBID)
		if mbidRe.MatchString(id) && !seen[id] {
			seen[id] = true
			out = append(out, popular{mbid: id, listeners: r.Listeners, listens: r.Listens})
		}
	}
	return out, nil
}

// resolveSQL finds the library artist for an edge: by MusicBrainz ID first,
// then by name. It uses the columns mbid and name_key of the alias e, and
// excludes the artist whose id is in the parameter selfParam.
func resolveSQL(selfParam string) string {
	// Merged rows have no songs of their own, so inLibrary leaves them out.
	return `coalesce(
		(SELECT a.id FROM artists a WHERE e.mbid <> '' AND a.mbid = e.mbid::uuid AND a.id <> ` + selfParam + ` AND ` + inLibrary("a") + `
		  ORDER BY (a.name_key = e.name_key) DESC, a.alt_keys IS NULL, a.id LIMIT 1),
		(SELECT a.id FROM artists_by_key(ARRAY[e.name_key]) k JOIN artists a ON a.id = k.id
		  WHERE e.name_key <> '' AND a.id <> ` + selfParam + ` AND ` + inLibrary("a") + ` ORDER BY a.id LIMIT 1))`
}

// saveArtist replaces the rows of the given sources for the artist, stores
// popularity and marks the artist as checked, in one transaction.
func (s *Service) saveArtist(ctx context.Context, id int64, bySource map[string][]edge, pop []popular) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	for source, list := range bySource {
		if _, err := tx.Exec(ctx, `DELETE FROM artist_similarity WHERE artist_id = $1 AND source = $2`, id, source); err != nil {
			return err
		}
		if len(list) == 0 {
			continue
		}
		var keys, mbids, names, nameKeys []string
		var scores []float32
		for _, e := range list {
			keys, mbids, names, nameKeys = append(keys, e.key), append(mbids, e.mbid), append(names, e.name), append(nameKeys, e.nameKey)
			scores = append(scores, float32(e.score))
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO artist_similarity (artist_id, source, similar_key, similar_mbid, similar_name, similar_artist_id, score)
			SELECT $1, $2, e.key, nullif(e.mbid, '')::uuid, e.name, `+resolveSQL("$1")+`, e.score
			  FROM unnest($3::text[], $4::text[], $5::text[], $6::text[], $7::float4[]) AS e(key, mbid, name, name_key, score)`,
			id, source, keys, mbids, names, nameKeys, scores); err != nil {
			return fmt.Errorf("store %s: %w", source, err)
		}
	}
	if len(pop) > 0 {
		var mbids []string
		var listeners []int32
		var listens []int64
		for _, p := range pop {
			mbids, listeners, listens = append(mbids, p.mbid), append(listeners, int32(max(0, min(p.listeners, math.MaxInt32)))), append(listens, p.listens)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO track_popularity (track_id, listeners, listens, source)
			SELECT t.id, p.listeners, p.listens, 'listenbrainz'
			  FROM unnest($1::text[], $2::int[], $3::bigint[]) AS p(mbid, listeners, listens)
			  JOIN tracks t ON t.mbid = p.mbid::uuid
			ON CONFLICT (track_id) DO UPDATE SET listeners = excluded.listeners, listens = excluded.listens,
			       source = excluded.source, updated_at = now()`, mbids, listeners, listens); err != nil {
			return fmt.Errorf("store popularity: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE artists SET similarity_checked_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// resolve links edges to library artists that were added after the edge was
// stored (by MusicBrainz ID first, then by name).
func (s *Service) resolve(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `
		UPDATE artist_similarity s SET similar_artist_id = a.id
		  FROM artists a
		 WHERE s.similar_artist_id IS NULL AND s.similar_mbid IS NOT NULL AND a.mbid = s.similar_mbid
		   AND a.id <> s.artist_id AND `+inLibrary("a")); err != nil {
		return err
	}
	// The rest match by folded name, which SQL can't compute: fold the
	// names of unresolved edges here and look them up among library artists.
	rows, err := tx.Query(ctx, `SELECT DISTINCT similar_name FROM artist_similarity WHERE similar_artist_id IS NULL`)
	if err != nil {
		return err
	}
	unresolved, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	keys := make([]string, len(unresolved))
	for i, n := range unresolved {
		keys[i] = textnorm.Fold(n)
	}
	rows, err = tx.Query(ctx, `SELECT k.key, min(a.id) FROM artists_by_key($1) k JOIN artists a ON a.id = k.id
		WHERE `+inLibrary("a")+` GROUP BY k.key`, keys)
	if err != nil {
		return err
	}
	lib := map[string]int64{}
	var key string
	var id int64
	if _, err := pgx.ForEachRow(rows, []any{&key, &id}, func() error { lib[key] = id; return nil }); err != nil {
		return err
	}
	var names []string
	var ids []int64
	for i, n := range unresolved {
		if id, ok := lib[keys[i]]; ok {
			names, ids = append(names, n), append(ids, id)
		}
	}
	if len(names) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE artist_similarity s SET similar_artist_id = m.id
			  FROM unnest($1::text[], $2::bigint[]) AS m(name, id)
			 WHERE s.similar_artist_id IS NULL AND s.similar_name = m.name AND s.artist_id <> m.id`, names, ids); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
