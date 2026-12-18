package playlistimport

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// resolveTitles looks up the titles of songs known by an id only (YouTube
// Takeout). It reads a few at a time, one request per resolveEvery, and keeps
// every answer in ytmusic_videos so the same video on several lists costs one
// request. A row that was resolved becomes pending (the normal matching goes
// on); a video YouTube doesn't know is not found. It returns how many rows it
// settled and whether the service was out of reach (rate limit, errors).
func (s *Service) resolveTitles(ctx context.Context) (done int, down bool, err error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.import_id, t.position, t.external_id, t.attempts, i.provider
		  FROM playlist_import_tracks t JOIN playlist_imports i ON i.id = t.import_id
		 WHERE t.status = 'unresolved' ORDER BY t.import_id, t.position LIMIT $1`, s.resolveBatch)
	if err != nil {
		return 0, false, err
	}
	type item struct {
		imp      int64
		pos      int
		id       string
		attempts int16
		provider string
	}
	var batch []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.imp, &it.pos, &it.id, &it.attempts, &it.provider); err != nil {
			rows.Close()
			return 0, false, err
		}
		batch = append(batch, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	first := true
	for _, it := range batch {
		if ctx.Err() != nil {
			return done, false, ctx.Err()
		}
		p, _ := s.reg.Get(it.provider)
		tr, ok := p.(TitleResolver)
		var t SourceTrack
		found := false
		if ok && it.id != "" {
			var cached bool
			t, found, cached, err = s.cachedVideo(ctx, it.id)
			if err != nil {
				return done, false, err
			}
			if !cached {
				if !first && s.resolveEvery > 0 {
					select {
					case <-ctx.Done():
						return done, false, ctx.Err()
					case <-time.After(s.resolveEvery):
					}
				}
				first = false
				t, found, err = tr.ResolveTrack(ctx, it.id)
				if err != nil {
					if ctx.Err() != nil {
						return done, false, ctx.Err()
					}
					if int(it.attempts)+1 >= maxAttempts {
						_, err = s.pool.Exec(ctx, `UPDATE playlist_import_tracks SET status = 'not_found' WHERE import_id = $1 AND position = $2 AND status = 'unresolved'`, it.imp, it.pos)
					} else {
						_, err = s.pool.Exec(ctx, `UPDATE playlist_import_tracks SET attempts = attempts + 1 WHERE import_id = $1 AND position = $2`, it.imp, it.pos)
					}
					return done, true, err
				}
				if err := s.storeVideo(ctx, it.id, t, found); err != nil {
					return done, false, err
				}
			}
		}
		if found {
			_, err = s.pool.Exec(ctx, `
				UPDATE playlist_import_tracks SET title = $3, artists = $4, album = $5, duration_ms = $6, status = 'pending', attempts = 0
				 WHERE import_id = $1 AND position = $2 AND status = 'unresolved'`, it.imp, it.pos, t.Title, nonNilStrings(t.Artists), t.Album, t.DurationMs)
		} else {
			_, err = s.pool.Exec(ctx, `UPDATE playlist_import_tracks SET status = 'not_found' WHERE import_id = $1 AND position = $2 AND status = 'unresolved'`, it.imp, it.pos)
		}
		if err != nil {
			return done, false, err
		}
		done++
	}
	return done, false, nil
}

func (s *Service) cachedVideo(ctx context.Context, id string) (t SourceTrack, found, cached bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT found, title, artists, album, duration_ms FROM ytmusic_videos WHERE video_id = $1`, id).
		Scan(&found, &t.Title, &t.Artists, &t.Album, &t.DurationMs)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, false, nil
	}
	return t, found, err == nil, err
}

func (s *Service) storeVideo(ctx context.Context, id string, t SourceTrack, found bool) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ytmusic_videos (video_id, found, title, artists, album, duration_ms, fetched_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (video_id) DO UPDATE SET found = excluded.found, title = excluded.title, artists = excluded.artists, album = excluded.album,
		       duration_ms = excluded.duration_ms, fetched_at = excluded.fetched_at`,
		id, found, t.Title, nonNilStrings(t.Artists), t.Album, t.DurationMs, s.now())
	return err
}
