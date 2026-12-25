package playlistimport

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/library"
)

// searchAgainAfter is how old a cached answer has to be for SearchAgain to
// throw it away, so that repeated clicks don't hammer the services.
const searchAgainAfter = time.Hour

// SearchAgain searches once more for every song of one of the person's imports
// that isn't there yet: songs that were not found are looked up again, and if
// the person may load albums, the missing ones are loaded (once, also with
// fetchMissing off) and those that were given up are tried again. The work is
// left to the background jobs.
func (s *Service) SearchAgain(ctx context.Context, userID, id int64) error {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM playlist_imports WHERE id = $1 AND user_id = $2`, id, userID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return library.ErrNotFound
	}
	can := false
	if s.acq != nil {
		var err error
		if can, err = s.acq.CanFetch(ctx, userID); err != nil {
			return err
		}
	}
	if can {
		// Missing and queued songs keep their album (it may have been chosen by
		// hand); only its download is tried again.
		rows, err := s.pool.Query(ctx, `
			SELECT DISTINCT release_group_mbid::text FROM playlist_import_tracks
			 WHERE import_id = $1 AND status IN ('missing', 'queued') AND release_group_mbid IS NOT NULL`, id)
		if err != nil {
			return err
		}
		albums, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(albums) > 0 {
			if err := s.acq.RetryAlbums(ctx, albums); err != nil {
				return err
			}
		}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// A song whose title was never found out starts with its title again.
		rows, err := tx.Query(ctx, `
			UPDATE playlist_import_tracks
			   SET status = CASE WHEN btrim(title) = '' AND external_id <> '' THEN 'unresolved' ELSE 'pending' END, attempts = 0
			 WHERE import_id = $1 AND status = 'not_found'
			RETURNING title, artists, isrc, external_id, status`, id)
		if err != nil {
			return err
		}
		var keys, videos []string
		var t SourceTrack
		var status string
		if _, err := pgx.ForEachRow(rows, []any{&t.Title, &t.Artists, &t.ISRC, &t.ExternalID, &status}, func() error {
			if status == StatusUnresolved {
				videos = append(videos, t.ExternalID)
			} else {
				keys = append(keys, lookupKeys(t)...)
			}
			return nil
		}); err != nil {
			return err
		}
		// Without this the lookup would only repeat the answer it has kept.
		old := s.now().Add(-searchAgainAfter)
		if _, err := tx.Exec(ctx, `DELETE FROM playlist_import_lookups WHERE key = ANY($1) AND fetched_at < $2`, keys, old); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ytmusic_videos WHERE video_id = ANY($1) AND NOT found AND fetched_at < $2`, videos, old); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE playlist_imports SET search_requested = $2 WHERE id = $1`, id, can)
		return err
	})
	if err != nil {
		return err
	}
	s.LibraryChanged()
	return nil
}
