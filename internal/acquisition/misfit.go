package acquisition

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/prowlarr"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// A downloaded release that doesn't fit (a "misfit": a track is missing, a
// file is left over ...) is set aside with its files while the next release is
// tried. When nothing better turns up, the best of the set aside ones goes to an
// admin to decide (an upgrade is given up instead).

const (
	// errMisfit marks a release that didn't fit; it stays blocklisted.
	errMisfit = "misfit"
	// errDiscarded marks a release an admin threw away.
	errDiscarded = "import_discarded"
	// maxMisfits is how many releases of an album are set aside before the
	// search stops.
	maxMisfits = 5
)

// keptErrors mark the failed downloads that are about the release itself, not
// about getting it: they stay blocklisted when the blocklist is cleared, don't
// count as failures and block the same posting elsewhere.
var keptErrors = []string{errMisfit, errDiscarded, errSingle, errIncomplete}

// misfitReasons are the reasons of a blocked import that another release may
// not have.
var misfitReasons = []string{ReasonMissingTracks, ReasonExtraFiles, ReasonLowConfidence, ReasonDiscMismatch,
	ReasonNoAudio, ReasonUnreadable, ReasonNotBetter, ReasonFewerTracks}

func isMisfit(rep *ImportReport) bool {
	return slices.ContainsFunc(rep.Reasons, func(r Reason) bool { return slices.Contains(misfitReasons, r.Code) })
}

// setAside keeps the files of a misfit and sends the album back to the search.
// It reports false when the album is not being downloaded (any more): the
// import is then blocked as usual.
func (s *Service) setAside(ctx context.Context, j importJob, rep *ImportReport) (bool, error) {
	b, _ := json.Marshal(rep)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	now := s.now()
	tag, err := tx.Exec(ctx, `
		UPDATE downloads SET status = 'set_aside', import_report = $2, error = $3, import_retry_at = NULL, speed = 0, eta = -1, updated_at = $4
		 WHERE id = $1 AND status = 'importing'`, j.ID, b, errMisfit, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	tag, err = tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'wanted', status_detail = 'trying_next', next_search_at = NULL, status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, j.MBID, now)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	s.Kick()
	return true, nil
}

// clientItem is a download as its client knows it, with what is needed to
// delete the folder of a Usenet job; the row itself may be gone by then.
type clientItem struct {
	id        int64
	protocol  string
	client    *int64
	ref       string
	path      string // client_path
	title     string
	createdAt time.Time // only read by folderNeeded
}

// clientItemCols are the columns of downloads that clientItems reads.
const clientItemCols = `id, protocol, client_id, client_ref, client_path, title`

func clientItems(rows pgx.Rows, err error) ([]clientItem, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (clientItem, error) {
		var it clientItem
		err := row.Scan(&it.id, &it.protocol, &it.client, &it.ref, &it.path, &it.title)
		return it, err
	})
}

// dropSetAside gives up the set aside releases of an album; they stay
// blocklisted. The caller removes them from their clients (removeDropped)
// after the transaction is committed.
func (s *Service) dropSetAside(ctx context.Context, tx pgx.Tx, mbid string) ([]clientItem, error) {
	return clientItems(tx.Query(ctx, `
		UPDATE downloads SET status = 'failed', error = $3, updated_at = $2
		 WHERE release_group_mbid = $1 AND status = 'set_aside' RETURNING `+clientItemCols, mbid, s.now(), errMisfit))
}

// removeDropped deletes dropped downloads with their files at their clients, as
// far as that works, and the folders of finished Usenet jobs. A torrent another
// download of Fjolka uses as well (the same content posted twice) stays.
func (s *Service) removeDropped(ctx context.Context, items []clientItem) {
	ctx = context.WithoutCancel(ctx)
	for _, it := range items {
		if it.client == nil {
			continue
		}
		if it.ref != "" {
			var used bool
			err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM downloads WHERE client_id = $1 AND lower(client_ref) = lower($2) AND status NOT IN ('failed', 'set_aside'))`,
				*it.client, it.ref).Scan(&used)
			if err != nil || used {
				continue
			}
		}
		s.removeItem(ctx, it, downloadclient.RemoveOptions{DeleteFiles: true, PurgeHistory: true})
	}
}

// promoteSetAside hands the best set aside release to an admin: it becomes a
// blocked import again, the others are dropped. It reports false when there is
// none. The returned downloads are to be removed after the commit.
func (s *Service) promoteSetAside(ctx context.Context, tx pgx.Tx, mbid string) (bool, []clientItem, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, score, import_report FROM downloads
		 WHERE release_group_mbid = $1 AND status = 'set_aside' ORDER BY created_at, id FOR UPDATE`, mbid)
	if err != nil {
		return false, nil, err
	}
	type aside struct {
		id             int64
		score, missing int
		confidence     float64
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (aside, error) {
		a := aside{missing: math.MaxInt}
		var raw []byte
		if err := row.Scan(&a.id, &a.score, &raw); err != nil {
			return a, err
		}
		var rep ImportReport
		if len(raw) > 0 && json.Unmarshal(raw, &rep) == nil && len(rep.Candidates) > 0 {
			best := rep.Candidates[0]
			for _, c := range rep.Candidates {
				if c.Best {
					best = c
					break
				}
			}
			a.confidence, a.missing = best.Confidence, best.Missing
		}
		return a, nil
	})
	if err != nil || len(list) == 0 {
		return false, nil, err
	}
	best := list[0] // the oldest wins ties
	for _, a := range list[1:] {
		switch {
		case a.confidence != best.confidence:
			if a.confidence > best.confidence {
				best = a
			}
		case a.missing != best.missing:
			if a.missing < best.missing {
				best = a
			}
		case a.score > best.score:
			best = a
		}
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `UPDATE downloads SET status = 'import_blocked', error = '', updated_at = $2 WHERE id = $1 AND status = 'set_aside'`, best.id, now); err != nil {
		return false, nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wanted_albums SET status = 'downloading', status_detail = '', next_search_at = NULL, status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status IN `+ActiveWantedSQL, mbid, now); err != nil {
		return false, nil, err
	}
	dropped, err := s.dropSetAside(ctx, tx, mbid)
	if err != nil {
		return false, nil, err
	}
	return true, dropped, nil
}

// settleSetAside ends the search of an album that has set aside releases: the
// best one goes to an admin, an upgrade is given up (the library keeps what it
// has). It returns how the search ends; ok is false when nothing was set aside.
func (s *Service) settleSetAside(ctx context.Context, mbid string, upgrade bool) (o searchOutcome, ok bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return o, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var items []clientItem
	if upgrade {
		if items, err = s.dropSetAside(ctx, tx, mbid); err != nil || len(items) == 0 {
			return o, false, err
		}
		o = searchOutcome{revert: true}
	} else {
		var promoted bool
		if promoted, items, err = s.promoteSetAside(ctx, tx, mbid); err != nil || !promoted {
			return o, false, err
		}
		o = searchOutcome{skip: true} // promoting updated the album
	}
	if err := tx.Commit(ctx); err != nil {
		return o, false, err
	}
	s.removeDropped(ctx, items)
	s.log.Info("no release fits better than those set aside", "album", mbid, "upgrade", upgrade)
	return o, true, nil
}

func (s *Service) setAsideCount(ctx context.Context, mbid string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM downloads WHERE release_group_mbid = $1 AND status = 'set_aside'`, mbid).Scan(&n)
	return n, err
}

// blocklist is what must not be downloaded again for an album.
type blocklist struct {
	// keys are releases by indexer and guid.
	keys map[string]bool
	// postings are releases that didn't fit (deleted ones included) or are
	// broken; the same posting on another indexer is no better.
	postings []posting
}

type posting struct {
	title string // postingKey
	size  int64
}

// postingKey compares posting titles regardless of punctuation: the letters and
// digits of the folded title, everything between them as one space.
func postingKey(title string) string {
	return strings.Join(strings.FieldsFunc(textnorm.Fold(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// has reports whether rel is blocked: the very release, or the posting of a
// misfit or broken one (same title, size within 10 %).
func (b blocklist) has(rel prowlarr.Release) bool {
	if b.keys[releaseKey(rel.IndexerID, rel.GUID)] {
		return true
	}
	title := postingKey(rel.Title)
	for _, p := range b.postings {
		if p.size > 0 && title != "" && p.title == title && max(rel.Size-p.size, p.size-rel.Size) <= p.size/10 {
			return true
		}
	}
	return false
}

// blocklist returns the releases that failed or didn't fit for the album.
func (s *Service) blocklist(ctx context.Context, mbid string) (blocklist, error) {
	out := blocklist{keys: map[string]bool{}}
	rows, err := s.pool.Query(ctx, `
		SELECT indexer_id, guid, title, size, status = 'set_aside' OR broken OR error = ANY($2)
		  FROM downloads WHERE release_group_mbid = $1 AND status IN ('failed', 'set_aside')`, mbid, keptErrors)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var guid, title string
		var size int64
		var anywhere bool
		if err := rows.Scan(&id, &guid, &title, &size, &anywhere); err != nil {
			return out, err
		}
		out.keys[releaseKey(id, guid)] = true
		if anywhere {
			out.postings = append(out.postings, posting{postingKey(title), size})
		}
	}
	return out, rows.Err()
}
