package acquisition

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// SourceDiscovery marks wanted albums that were added from a person's weekly
// list, so their mixes and radios have new music.
const SourceDiscovery = "discovery"

// autoFetchPerWeek is how many albums of the weekly list are downloaded
// automatically for a person per week.
const autoFetchPerWeek = 3

// noLimits reports whether a person may get albums without asking: their
// requests need no approval and have no weekly quota (admins always do).
func (s *Service) noLimits(ctx context.Context, q queryRower, who Actor) (bool, error) {
	rules, err := s.rulesFor(ctx, q, who)
	if err != nil {
		return false, err
	}
	return rules.Approval == ApprovalNever && rules.WeeklyQuota == 0, nil
}

// autoFetch adds albums of the person's weekly list of the given week to the
// wanted albums, in the order of the list, until they have autoFetchPerWeek
// from this week. It does nothing unless the person exists, wants it
// (users.discovery_fetch), has no request limits and downloads are set up.
// No request is created: such albums count against no quota and need no
// approval. Albums that are in the library or wanted already are skipped.
func (s *Service) autoFetch(ctx context.Context, userID int64, week time.Time) error {
	var admin, on bool
	err := s.pool.QueryRow(ctx, `SELECT role = 'admin', discovery_fetch FROM users WHERE id = $1`, userID).Scan(&admin, &on)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !on {
		return nil
	}
	if err != nil {
		return err
	}
	free, err := s.noLimits(ctx, s.pool, Actor{ID: userID, Admin: admin})
	if err != nil || !free {
		return err
	}
	ok, err := s.Configured(ctx)
	if err != nil || !ok {
		return err
	}
	var have int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM wanted_albums WHERE source = $2 AND requested_by = $1 AND added_at >= $3`,
		userID, SourceDiscovery, week).Scan(&have); err != nil {
		return err
	}
	if have >= autoFetchPerWeek {
		return nil
	}
	// One at a time, so the count is right even when an album is skipped.
	rows, err := s.pool.Query(ctx, `
		SELECT release_group_mbid::text FROM weekly_picks WHERE user_id = $1 AND week = $2::date ORDER BY position`, userID, week)
	if err != nil {
		return err
	}
	var picks []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return err
		}
		picks = append(picks, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	added := 0
	for _, m := range picks {
		if have >= autoFetchPerWeek {
			break
		}
		tag, err := s.pool.Exec(ctx, `
			INSERT INTO wanted_albums (release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, requested_by, source)
			SELECT release_group_mbid, title, artist_mbid, artist_name, primary_type, first_release_date, user_id, $3
			  FROM weekly_picks
			 WHERE user_id = $1 AND week = $2::date AND release_group_mbid = $4::uuid
			   AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.release_group_mbid = weekly_picks.release_group_mbid)
			   AND NOT EXISTS (SELECT 1 FROM deleted_albums d WHERE d.release_group_mbid = weekly_picks.release_group_mbid)
			   AND NOT EXISTS (SELECT 1 FROM skipped_eps e WHERE e.release_group_mbid = weekly_picks.release_group_mbid)
			ON CONFLICT DO NOTHING`, userID, week, SourceDiscovery, m)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			have++
			added++
		}
	}
	if added > 0 {
		s.Kick()
	}
	return nil
}
