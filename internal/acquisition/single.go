package acquisition

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Some releases are not set aside for a decision but deleted right away, and
// the next one is tried: a single that was downloaded when an album or EP was
// wanted, and (unless switched off) a clearly incomplete album.

const (
	// errSingle marks a release that turned out to be a single; it stays
	// blocklisted.
	errSingle = "single"
	// errIncomplete marks a release that lacked songs; it stays blocklisted.
	errIncomplete = "incomplete"
	// maxDropped is how many releases of an album (singles and incomplete ones
	// together) are deleted in one go before the search backs off.
	maxDropped = 5
	// incompleteRetry is the wait when only incomplete releases turned up: a
	// complete one is not likely to appear within hours.
	incompleteRetry = 24 * time.Hour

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

// looksIncomplete tells whether a download is clearly an album with songs
// missing, so that no one needs to look at it. Unreadable or missing audio is
// no such sign: a server or permission problem looks the same.
func looksIncomplete(rep *ImportReport) bool {
	missing := false
	for _, r := range rep.Reasons {
		switch r.Code {
		case ReasonMissingTracks:
			missing = true
		case ReasonLowConfidence, ReasonExtraFiles, ReasonFewerTracks:
		default:
			return false
		}
	}
	if !missing || len(rep.Candidates) == 0 {
		return false
	}
	total, known, long := 0, 0, false
	for _, ms := range rep.lengths {
		if ms > 0 {
			total += ms
			known++
			long = long || ms >= singleMaxMS
		}
	}
	allKnown := known > 0 && known == rep.Files && len(rep.lengths) == rep.Files
	for _, c := range rep.Candidates {
		// With as many files left over it is probably another edition.
		if c.Missing <= c.Extra {
			return false
		}
		// An album ripped as one file, or with joined tracks, lacks files but
		// no music.
		if ms, ok := candidateLength(c); ok && allKnown {
			gone := 0
			for _, r := range c.Rows[:c.Tracks] {
				if r.File == "" {
					gone += r.LengthMS
				}
			}
			if total >= ms-gone/2 {
				return false
			}
		} else if known == 0 || long {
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

// dropUnusable deletes a downloaded single or incomplete release (code says
// which) with its files and sends the album back to the search. After
// maxDropped of them the search backs off, or ends with the releases set aside
// when there are any. It reports false, with nothing changed, when the album is
// not being downloaded (any more).
func (s *Service) dropUnusable(ctx context.Context, j importJob, rep *ImportReport, code string) (bool, error) {
	b, _ := json.Marshal(rep)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	tag, err := tx.Exec(ctx, `
		UPDATE downloads SET status = 'failed', import_report = $2, error = $3, import_retry_at = NULL, speed = 0, eta = -1, updated_at = $4
		 WHERE id = $1 AND status = 'importing'`, j.ID, b, code, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	tag, err = tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'wanted', status_detail = 'trying_next', next_search_at = NULL, status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, j.MBID, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	var dropped, incomplete, aside int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'failed' AND error IN ($2, $3)), count(*) FILTER (WHERE status = 'failed' AND error = $3),
		       count(*) FILTER (WHERE status = 'set_aside')
		  FROM downloads WHERE release_group_mbid = $1`, j.MBID, errSingle, errIncomplete).Scan(&dropped, &incomplete, &aside); err != nil {
		return false, err
	}
	items := []clientItem{{id: j.ID, protocol: j.Protocol, client: j.ClientID, ref: j.ClientRef, path: j.ClientPath, title: j.Title}}
	if dropped%maxDropped == 0 {
		rounds := dropped / maxDropped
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
			detail, wait := "only_rejected", backoff(rounds)
			if j.Upgrade {
				wait = upgradeBackoff(rounds)
			} else if incomplete > 0 {
				detail, wait = "only_incomplete", incompleteRetry
			}
			_, err = tx.Exec(ctx, `
				UPDATE wanted_albums SET status_detail = $5, search_attempts = $2, next_search_at = $3, last_searched_at = $4
				 WHERE release_group_mbid = $1`, j.MBID, rounds, now.Add(wait), now, detail)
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

// hasIncomplete reports whether an incomplete release of the album was deleted.
func (s *Service) hasIncomplete(ctx context.Context, mbid string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM downloads WHERE release_group_mbid = $1 AND status = 'failed' AND error = $2)`,
		mbid, errIncomplete).Scan(&ok)
	return ok, err
}

// requeueIncomplete lets the importer look again at the imports that wait with
// songs missing: with the files at hand it decides which are to be deleted. The
// same as migration 0045; releases chosen by hand stay.
func (s *Service) requeueIncomplete(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE downloads SET status = 'completed', import_report = NULL, error = '', import_retry_at = NULL, updated_at = $1
		 WHERE status = 'import_blocked' AND NOT manual AND import_release_mbid IS NULL
		   AND import_report->'reasons' @> jsonb_build_array(jsonb_build_object('code', $2::text))`, s.now(), ReasonMissingTracks)
	return err
}
