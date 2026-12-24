package library

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/db"
)

// Play is one listen reported by a client.
type Play struct {
	TrackID    int64     `json:"trackId"`
	StartedAt  time.Time `json:"startedAt"`
	PlayedMS   int       `json:"playedMs"`
	DurationMS int       `json:"durationMs"`
	Skipped    bool      `json:"skipped"`
	Context    string    `json:"context"`
}

// HistoryItem is a play with its track, for the history list.
type HistoryItem struct {
	Track     Track     `json:"track"`
	StartedAt time.Time `json:"startedAt"`
	Skipped   bool      `json:"skipped"`
	// Context is what the play was started from, as the client reported it
	// (e.g. "playlist:3"); empty when it didn't say.
	Context string `json:"context"`
}

// RecordPlay stores a play. Plays of tracks that no longer exist are ignored.
//
// A client may report one play twice (the web player does when the page is
// reloaded: once on leaving, again when the song is over). Reports with the
// same track and start time are one play: the later one updates it, unless it
// has less listening time. A start time the server had to replace never matches.
func (l *Library) RecordPlay(ctx context.Context, userID int64, p Play) error {
	if p.PlayedMS < 0 || p.DurationMS < 0 || len(p.Context) > 200 {
		return ErrBadRequest
	}
	now := time.Now()
	// Clamp client clocks: a play can't start in the future or before last year.
	clamped := p.StartedAt.IsZero() || p.StartedAt.After(now.Add(time.Minute)) || p.StartedAt.Before(now.AddDate(-1, 0, 0))
	if clamped {
		p.StartedAt = now.Add(-time.Duration(p.PlayedMS) * time.Millisecond)
	}
	played := min(p.PlayedMS, 24*3600*1000)
	return pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		// Two reports of one play arriving together must not both insert.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`,
			db.PlayLockClass, int32(userID&math.MaxInt32)); err != nil {
			return err
		}
		if !clamped {
			// Postgres keeps microseconds; the same value is cut the same way
			// both times, so equality is exact.
			var known bool
			err := tx.QueryRow(ctx, `
				WITH known AS (
					SELECT id FROM plays
					 WHERE user_id = $1 AND started_at = $3 AND track_id = $2
				), updated AS (
					UPDATE plays SET played_ms = $4, duration_ms = $5, skipped = $6
					 WHERE id IN (SELECT id FROM known) AND played_ms <= $4
				)
				SELECT EXISTS (SELECT 1 FROM known)`,
				userID, p.TrackID, p.StartedAt, played, p.DurationMS, p.Skipped).Scan(&known)
			if err != nil || known {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped, context)
			SELECT $1, t.id, t.title, ar.name, al.title, $3, $4, $5, $6, nullif($7, '')
			  FROM tracks t`+trackJoins+`
			 WHERE t.id = $2`,
			userID, p.TrackID, p.StartedAt, played, p.DurationMS, p.Skipped, p.Context)
		return err
	})
}

// History lists a user's plays, newest first.
func (l *Library) History(ctx context.Context, userID int64, after string, limit int) (Page[HistoryItem], error) {
	c, err := decodeCursor(after)
	if err != nil {
		return Page[HistoryItem]{}, err
	}
	limit = clampLimit(limit)
	id := int64(1<<63 - 1)
	if c != nil {
		id = c.ID
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$1")+`, p.started_at, p.skipped, coalesce(p.context, ''), p.id
		  FROM plays p
		  JOIN tracks t ON t.id = p.track_id`+trackJoins+`
		 WHERE p.user_id = $1 AND p.id < $2
		 ORDER BY p.id DESC
		 LIMIT $3`, userID, id, limit+1)
	if err != nil {
		return Page[HistoryItem]{}, err
	}
	defer rows.Close()
	page := Page[HistoryItem]{Items: []HistoryItem{}}
	var lastID int64
	for rows.Next() {
		var h HistoryItem
		var playID int64
		if err := scanTrack(rows, &h.Track, &h.StartedAt, &h.Skipped, &h.Context, &playID); err != nil {
			return page, err
		}
		if len(page.Items) == limit {
			page.Next = encodeCursor("", lastID)
			break
		}
		page.Items = append(page.Items, h)
		lastID = playID
	}
	return page, rows.Err()
}

// RecentAlbums returns the albums a user played most recently, without repeats.
func (l *Library) RecentAlbums(ctx context.Context, userID int64, n int) ([]Album, error) {
	if n <= 0 {
		n = 12
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+albumCols+`
		  FROM (SELECT t.album_id, max(p.started_at) AS last
		          FROM (SELECT track_id, started_at FROM plays
		                 WHERE user_id = $1 AND track_id IS NOT NULL
		                 ORDER BY started_at DESC LIMIT 500) p
		          JOIN tracks t ON t.id = p.track_id
		         GROUP BY t.album_id) r
		  JOIN albums al ON al.id = r.album_id
		  JOIN artists ar ON ar.id = al.artist_id
		 ORDER BY r.last DESC
		 LIMIT $2`, userID, min(max(n, 1), 50))
	if err != nil {
		return nil, err
	}
	return collectAlbums(rows)
}

// SetLike likes or unlikes a track for a user. Liking removes a dislike.
func (l *Library) SetLike(ctx context.Context, userID, trackID int64, liked bool) error {
	return l.setRating(ctx, "likes", "dislikes", userID, trackID, liked)
}

// SetDislike dislikes a track for a user or takes the dislike back. Disliking
// removes a like.
func (l *Library) SetDislike(ctx context.Context, userID, trackID int64, disliked bool) error {
	return l.setRating(ctx, "dislikes", "likes", userID, trackID, disliked)
}

// setRating sets or removes the row of a track in table (likes or dislikes);
// setting it removes the one in the opposite table.
func (l *Library) setRating(ctx context.Context, table, opposite string, userID, trackID int64, on bool) error {
	if !on {
		_, err := l.pool.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1 AND track_id = $2`, userID, trackID)
		return err
	}
	return pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		n, err := LockRatedTracks(ctx, tx, []int64{trackID})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+opposite+` WHERE user_id = $1 AND track_id = $2`, userID, trackID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO `+table+` (user_id, track_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, trackID)
		return err
	})
}

// LockRatedTracks locks the tracks until the transaction ends, so a like and a
// dislike of one song made at the same moment can't both stay. It returns how
// many of the tracks exist. Call it before changing likes or dislikes.
func LockRatedTracks(ctx context.Context, tx pgx.Tx, ids []int64) (int, error) {
	tag, err := tx.Exec(ctx, `SELECT id FROM tracks WHERE id = ANY($1::bigint[]) ORDER BY id FOR NO KEY UPDATE`, ids)
	return int(tag.RowsAffected()), err
}

// NotDisliked is the condition that a track (trackID, an SQL expression) is
// not disliked by the user (userParam), neither itself nor as the same song
// on another release (same artist and title).
func NotDisliked(userParam, trackID string) string {
	return `NOT EXISTS (SELECT 1 FROM dislikes nd JOIN tracks ndt ON ndt.id = nd.track_id JOIN tracks nt ON nt.id = ` + trackID + `
		WHERE nd.user_id = ` + userParam + ` AND (ndt.id = nt.id OR ndt.artist_id = nt.artist_id AND ndt.title_key <> '' AND ndt.title_key = nt.title_key))`
}

// LikedTracks lists a user's liked tracks, most recently liked first. A non-nil
// only restricts them to these track ids (an empty one leaves none).
func (l *Library) LikedTracks(ctx context.Context, userID int64, after string, limit int, only []int64) (Page[Track], error) {
	return l.ratedTracks(ctx, "likes", userID, after, limit, only)
}

// DislikedTracks lists a user's disliked tracks, most recently disliked first.
func (l *Library) DislikedTracks(ctx context.Context, userID int64, after string, limit int) (Page[Track], error) {
	return l.ratedTracks(ctx, "dislikes", userID, after, limit, nil)
}

// ratedTracks lists the tracks in table (likes or dislikes), newest first;
// a non-nil only restricts them to these ids.
func (l *Library) ratedTracks(ctx context.Context, table string, userID int64, after string, limit int, only []int64) (Page[Track], error) {
	c, err := decodeCursor(after)
	if err != nil {
		return Page[Track]{}, err
	}
	limit = clampLimit(limit)
	var at any // nil: from the newest
	var id int64
	if c != nil {
		us, err := strconv.ParseInt(c.Key, 10, 64)
		if err != nil {
			return Page[Track]{}, ErrBadCursor
		}
		at, id = time.UnixMicro(us), c.ID
	}
	rows, err := l.pool.Query(ctx, `
		SELECT `+trackCols("$1")+`, lk.created_at
		  FROM `+table+` lk
		  JOIN tracks t ON t.id = lk.track_id`+trackJoins+`
		 WHERE lk.user_id = $1
		   AND ($2::timestamptz IS NULL OR (lk.created_at, lk.track_id) < ($2::timestamptz, $3))
		   AND ($5::bigint[] IS NULL OR lk.track_id = ANY($5::bigint[]))
		 ORDER BY lk.created_at DESC, lk.track_id DESC
		 LIMIT $4`, userID, at, id, limit+1, only)
	if err != nil {
		return Page[Track]{}, err
	}
	defer rows.Close()
	page := Page[Track]{Items: []Track{}}
	var lastAt time.Time
	for rows.Next() {
		var t Track
		var ratedAt time.Time
		if err := scanTrack(rows, &t, &ratedAt); err != nil {
			return page, err
		}
		if len(page.Items) == limit {
			page.Next = encodeCursor(strconv.FormatInt(lastAt.UnixMicro(), 10), page.Items[limit-1].ID)
			break
		}
		page.Items = append(page.Items, t)
		lastAt = ratedAt
	}
	return page, rows.Err()
}

// LikeCount returns how many tracks a user likes.
func (l *Library) LikeCount(ctx context.Context, userID int64) (int, error) {
	var n int
	err := l.pool.QueryRow(ctx, `SELECT count(*) FROM likes WHERE user_id = $1`, userID).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}
