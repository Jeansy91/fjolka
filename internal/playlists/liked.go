package playlists

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// LikedWithoutPlaylist returns the ids of the songs the person likes that none
// of their own playlists has, also not from another album (the rules of the
// check in AddSongs). A playlist imported from the favorites of a service only
// mirrors the likes, so it doesn't count. The result is never nil.
func (s *Store) LikedWithoutPlaylist(ctx context.Context, userID int64) ([]int64, error) {
	var liked, listed []dupSong
	// One snapshot for both reads.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		liked, err = dupSongs(ctx, tx, `
			SELECT `+dupColumns+`
			  FROM likes lk
			  JOIN tracks t ON t.id = lk.track_id
			  JOIN artists ar ON ar.id = t.artist_id
			 WHERE lk.user_id = $1`, userID)
		if err != nil {
			return fmt.Errorf("read liked songs: %w", err)
		}
		// Each song once, however many playlists have it.
		listed, err = dupSongs(ctx, tx, `
			SELECT `+dupColumns+`
			  FROM tracks t
			  JOIN artists ar ON ar.id = t.artist_id
			 WHERE t.id IN (SELECT pt.track_id
			                  FROM playlist_tracks pt
			                  JOIN playlists p ON p.id = pt.playlist_id
			                 WHERE p.user_id = $1
			                   AND NOT EXISTS (SELECT 1 FROM playlist_imports i
			                                    WHERE i.playlist_id = p.id AND i.favorites))`, userID)
		if err != nil {
			return fmt.Errorf("read songs of playlists: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sorted := map[int64]bool{}
	for _, d := range findDuplicates(listed, liked) {
		sorted[d.TrackID] = true
	}
	out := []int64{}
	for _, l := range liked {
		if !sorted[l.ID] {
			out = append(out, l.ID)
		}
	}
	return out, nil
}
