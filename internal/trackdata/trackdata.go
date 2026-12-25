// Package trackdata moves what people did with a track to another track, for
// when one row of the library takes the place of another.
package trackdata

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Where track to already has something, it wins; what is left on track from
// goes when its row is deleted. Derived data (similarity, popularity, mixes,
// fetched lyrics) is built again and stays where it is. The queue of a web
// device is JSON the server does not interpret, so only its current song moves.
var statements = []string{
	`UPDATE plays SET track_id = $2 WHERE track_id = $1`,
	`UPDATE playlist_tracks SET track_id = $2 WHERE track_id = $1`,
	// Likes and dislikes: what the new track has already wins, so it never has both.
	`UPDATE likes SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM likes l WHERE l.user_id = likes.user_id AND l.track_id = $2)
	   AND NOT EXISTS (SELECT 1 FROM dislikes d WHERE d.user_id = likes.user_id AND d.track_id = $2)`,
	`UPDATE dislikes SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM dislikes d WHERE d.user_id = dislikes.user_id AND d.track_id = $2)
	   AND NOT EXISTS (SELECT 1 FROM likes l WHERE l.user_id = dislikes.user_id AND l.track_id = $2)`,
	`UPDATE track_ratings SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM track_ratings l WHERE l.user_id = track_ratings.user_id AND l.track_id = $2)`,
	`UPDATE bookmarks SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM bookmarks l WHERE l.user_id = bookmarks.user_id AND l.track_id = $2)`,
	// A theme playlist offers a song once.
	`UPDATE theme_tracks SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM theme_tracks o WHERE o.theme_id = theme_tracks.theme_id AND o.track_id = $2)`,
	`UPDATE play_queues SET track_ids = array_replace(track_ids, $1::bigint, $2::bigint) WHERE $1::bigint = ANY(track_ids)`,
	`UPDATE playback_devices SET track_id = $2 WHERE track_id = $1`,
	`UPDATE playlist_import_tracks SET song_id = $2 WHERE song_id = $1`,
}

// Carry moves the user data of track from to track to.
func Carry(ctx context.Context, tx pgx.Tx, from, to int64) error {
	if from == to {
		return nil
	}
	for _, q := range statements {
		if _, err := tx.Exec(ctx, q, from, to); err != nil {
			return fmt.Errorf("carry user data of track %d to %d: %w", from, to, err)
		}
	}
	return nil
}
