package acquisition

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A single that was downloaded when an album or EP was wanted is not set aside
// for a decision: it is deleted right away and the next release is tried.

const (
	// errSingle marks a release that turned out to be a single; it stays
	// blocklisted.
	errSingle = "single"
	// maxSingles is how many singles of an album are dropped in one go before
	// the search backs off.
	maxSingles = 5

	singleMaxFiles = 3
	singleMinAlbum = 4 // tracks
	singleMaxMS    = 15 * 60 * 1000
)

// looksLikeSingle tells whether a download for an album or EP (primaryType) is
// nothing but a single: a few short files that make up at most half of even the
// smallest release compared. Whatever is unknown counts against it.
func looksLikeSingle(primaryType string, rep *ImportReport) bool {
	if !strings.EqualFold(primaryType, "Album") && !strings.EqualFold(primaryType, "EP") {
		return false
	}
	if rep.Files < 1 || rep.Files > singleMaxFiles || len(rep.Candidates) == 0 || len(rep.lengths) != rep.Files {
		return false
	}
	has := func(code string) bool {
		return slices.ContainsFunc(rep.Reasons, func(r Reason) bool { return r.Code == code })
	}
	if has(ReasonUnreadable) || !has(ReasonMissingTracks) && !has(ReasonLowConfidence) {
		return false
	}
	total := 0
	for _, ms := range rep.lengths {
		if ms <= 0 || ms >= singleMaxMS {
			return false
		}
		total += ms
	}
	tracks := rep.Candidates[0].Tracks
	for _, c := range rep.Candidates[1:] {
		tracks = min(tracks, c.Tracks)
	}
	if tracks < singleMinAlbum || rep.Files*2 > tracks {
		return false
	}
	for _, c := range rep.Candidates {
		if c.Tracks != tracks {
			continue
		}
		if ms, known := candidateLength(c); known && total*2 > ms {
			return false
		}
	}
	return true
}

// candidateLength is the playing time of a release, known only when every track
// has a length.
func candidateLength(c ImportCandidate) (ms int, known bool) {
	if len(c.Rows) < c.Tracks { // the rows of the tracks come first
		return 0, false
	}
	for _, r := range c.Rows[:c.Tracks] {
		if r.LengthMS <= 0 {
			return 0, false
		}
		ms += r.LengthMS
	}
	return ms, true
}

// dropSingle deletes a downloaded single with its files and sends the album
// back to the search. After maxSingles of them the search backs off, or ends
// with the releases set aside when there are any. It reports false, with nothing
// changed, when the album is not being downloaded (any more).
func (s *Service) dropSingle(ctx context.Context, j importJob, rep *ImportReport) (bool, error) {
	b, _ := json.Marshal(rep)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	tag, err := tx.Exec(ctx, `
		UPDATE downloads SET status = 'failed', import_report = $2, error = $3, import_retry_at = NULL, speed = 0, eta = -1, updated_at = $4
		 WHERE id = $1 AND status = 'importing'`, j.ID, b, errSingle, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	tag, err = tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'wanted', status_detail = 'trying_next', next_search_at = NULL, status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, j.MBID, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	var singles, aside int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'failed' AND error = $2), count(*) FILTER (WHERE status = 'set_aside')
		  FROM downloads WHERE release_group_mbid = $1`, j.MBID, errSingle).Scan(&singles, &aside); err != nil {
		return false, err
	}
	items := []clientItem{{j.ClientID, j.ClientRef}}
	if singles%maxSingles == 0 {
		rounds := singles / maxSingles
		var more []clientItem
		switch {
		case aside > 0 && !j.Upgrade:
			_, more, err = s.promoteSetAside(ctx, tx, j.MBID)
		case j.Upgrade && (aside > 0 || rounds >= maxUpgradeAttempts):
			// The library keeps what it has.
			if more, err = s.dropSetAside(ctx, tx, j.MBID); err == nil {
				err = revertUpgrade(ctx, tx, j.MBID, now)
			}
		default:
			wait := backoff(rounds)
			if j.Upgrade {
				wait = upgradeBackoff(rounds)
			}
			_, err = tx.Exec(ctx, `
				UPDATE wanted_albums SET status_detail = 'only_rejected', search_attempts = $2, next_search_at = $3, last_searched_at = $4
				 WHERE release_group_mbid = $1`, j.MBID, rounds, now.Add(wait), now)
		}
		if err != nil {
			return false, err
		}
		items = append(items, more...)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	s.removeDropped(ctx, items)
	s.Kick()
	return true, nil
}

// revertUpgrade gives up an upgrade: the album goes back to "imported" and rests.
func revertUpgrade(ctx context.Context, tx pgx.Tx, mbid string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'imported', upgrade = false, status_detail = 'upgrade_none', search_attempts = 0, next_search_at = NULL,
		       upgrade_retry_at = $2, status_changed_at = $3
		 WHERE release_group_mbid = $1`, mbid, now.Add(upgradeRest), now)
	return err
}
