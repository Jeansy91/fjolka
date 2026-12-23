package acquisition

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/release"
)

// Intervals of the background job.
const (
	// activeInterval is how often downloads are checked while some run.
	activeInterval = 30 * time.Second
	// idleInterval is how often the job wakes up with nothing to do; adding a
	// wish, a client or a retry wakes it earlier.
	idleInterval = 5 * time.Minute
	// searchPause separates two album searches, on top of the rate limit of the Prowlarr client.
	searchPause = 2 * time.Second
	// searchTimeout bounds the search for one album.
	searchTimeout = 4 * time.Minute
	// stuckSearch is how long an album may stay "searching" before it is reset.
	stuckSearch = 15 * time.Minute
)

// Kick wakes the job, for example after an album became wanted.
func (s *Service) Kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
	s.KickReleases() // a new monitored artist is checked right away
}

// Run is the background job: it searches wanted albums, hands the best
// release to a download client and follows the downloads until they finish.
// It returns when ctx ends.
//
// It is light on purpose: with nothing to do it wakes up every few minutes
// and runs two small queries; downloads are checked every 30 seconds while
// there are any; searches run one album at a time.
func (s *Service) Run(ctx context.Context) {
	// A search that was running when the server stopped is not running now.
	if _, err := s.pool.Exec(ctx, `UPDATE wanted_albums SET status = 'wanted' WHERE status = 'searching'`); err != nil && ctx.Err() == nil {
		s.log.Warn("reset searches", "err", err)
	}
	s.resetImports(ctx)
	for {
		wait := s.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// resetImports queues imports again that were running when the server stopped;
// they are written to survive that (see importer.Place).
func (s *Service) resetImports(ctx context.Context) {
	if _, err := s.pool.Exec(ctx, `UPDATE downloads SET status = 'completed' WHERE status = 'importing'`); err != nil && ctx.Err() == nil {
		s.log.Warn("reset imports", "err", err)
	}
}

// RunOnce does one round of work and returns how long to wait before the next.
func (s *Service) RunOnce(ctx context.Context) time.Duration {
	wait := idleInterval
	open, err := s.pollDownloads(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("check downloads", "err", err)
	}
	if open > 0 {
		wait = activeInterval
	}
	if _, err := s.pool.Exec(ctx, `UPDATE wanted_albums SET status = 'wanted' WHERE status = 'searching' AND status_changed_at < $1`, s.now().Add(-stuckSearch)); err != nil && ctx.Err() == nil {
		s.log.Warn("reset stuck searches", "err", err)
	}
	s.maybeQueueUpgrades(ctx)
	imported, err := s.importNext(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("import finished downloads", "err", err)
	}
	if imported {
		wait = min(wait, searchPause) // there may be more
	} else if next := s.nextImportIn(ctx); next > 0 {
		wait = min(wait, next)
	}
	did, err := s.searchNext(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("search for wanted albums", "err", err)
	}
	if did {
		wait = min(wait, searchPause) // there may be more
	} else if open == 0 {
		if next, err := s.nextSearchIn(ctx); err == nil && next > 0 {
			wait = min(wait, next)
		}
	}
	return max(wait, time.Second)
}

// nextSearchIn is the time until the next wanted album is due, 0 if none waits.
func (s *Service) nextSearchIn(ctx context.Context) (time.Duration, error) {
	var at *time.Time
	err := s.pool.QueryRow(ctx, `SELECT min(next_search_at) FROM wanted_albums WHERE status = 'wanted' AND next_search_at IS NOT NULL`).Scan(&at)
	if err != nil || at == nil {
		return 0, err
	}
	return max(at.Sub(s.now()), time.Second), nil
}

// backoff is the wait before searching an album again after a fruitless search.
func backoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 30 * time.Minute
	case attempts == 2:
		return 2 * time.Hour
	case attempts < 10:
		return 6 * time.Hour
	}
	return 24 * time.Hour
}

// searchNext searches the album that is due next, if any. Older albums of
// monitored artists (source catalog) wait until nothing else is due, so a
// discography doesn't hold up somebody's single wish.
func (s *Service) searchNext(ctx context.Context) (bool, error) {
	var mbid string
	err := s.pool.QueryRow(ctx, `
		UPDATE wanted_albums SET status = 'searching', status_changed_at = $1
		 WHERE release_group_mbid = (
		       SELECT release_group_mbid FROM wanted_albums
		        WHERE status = 'wanted' AND (next_search_at IS NULL OR next_search_at <= $1)
		        ORDER BY (source = 'catalog'), next_search_at NULLS FIRST, added_at, first_release_date DESC LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING release_group_mbid::text`, s.now()).Scan(&mbid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	// Whatever happens, the album doesn't stay "searching".
	outcome := searchOutcome{status: "wanted", detail: "search_error", wait: 15 * time.Minute}
	defer func() { s.finishSearch(context.WithoutCancel(ctx), mbid, outcome) }()

	w, err := s.wantedRow(ctx, mbid)
	if err != nil {
		return true, err
	}
	if ok, err := s.Configured(ctx); err != nil || !ok {
		outcome = searchOutcome{status: "wanted", detail: "not_configured", wait: 10 * time.Minute, keepAttempts: true}
		return true, err
	}
	pc, err := s.prowlarrClient(ctx)
	if err != nil {
		outcome = searchOutcome{status: "wanted", detail: "not_configured", wait: 10 * time.Minute, keepAttempts: true}
		return true, nil
	}
	p, err := s.profileFor(ctx, w)
	if err != nil {
		return true, err
	}
	blocked, err := s.blocklist(ctx, mbid)
	if err != nil {
		return true, err
	}
	sctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	have, haveClean := "", false
	if w.Upgrade {
		if have, err = s.albumFormat(ctx, mbid); err != nil {
			return true, err
		}
		if have == "" { // the album left the library: it is an ordinary wish now
			w.Upgrade = false
			_, _ = s.pool.Exec(ctx, `UPDATE wanted_albums SET upgrade = false WHERE release_group_mbid = $1`, mbid)
		} else if p.PreferExplicit {
			if haveClean, err = s.albumClean(ctx, mbid); err != nil {
				return true, err
			}
		}
	}
	list, err := s.find(sctx, pc, w, p, blocked, false)
	if err != nil {
		s.log.Warn("prowlarr search failed", "album", w.Title, "err", err)
		return true, nil
	}
	for _, c := range list {
		if !c.Res.Accepted() {
			continue
		}
		// An upgrade must be better than what the library has: a better
		// format, or the explicit edition of a clean album in the same format or better.
		if w.Upgrade && !release.Better(c.Res.Info.Format, have) && !editionUpgrade(haveClean, have, c.Res.Info.Format, c.Res.Edition) {
			continue
		}
		if _, err := s.grab(ctx, w, c, false); err != nil {
			if errors.Is(err, ErrActiveDownload) {
				outcome = searchOutcome{status: "downloading"}
				return true, nil
			}
			s.log.Warn("could not send release to a download client", "album", w.Title, "release", c.Rel.Title, "err", err)
			outcome = searchOutcome{status: "wanted", detail: "send_failed", wait: 15 * time.Minute, keepAttempts: true}
			return true, nil
		}
		outcome = searchOutcome{skip: true} // grab updated the album
		return true, nil
	}
	detail := "no_results"
	if len(list) > 0 {
		detail = "only_rejected"
	}
	outcome = searchOutcome{status: "wanted", detail: detail, wait: backoff(w.Attempts + 1), countAttempt: true}
	if w.Upgrade {
		outcome = searchOutcome{status: "wanted", detail: detail, wait: upgradeBackoff(w.Attempts + 1), countAttempt: true}
		if w.Attempts+1 >= maxUpgradeAttempts {
			outcome = searchOutcome{revert: true}
		}
	}
	s.log.Info("no usable release found", "album", w.Title, "artist", w.Artist, "found", len(list), "next", outcome.wait)
	return true, nil
}

type searchOutcome struct {
	status, detail string
	wait           time.Duration
	countAttempt   bool
	keepAttempts   bool
	// skip: the album was updated already.
	skip bool
	// revert: an upgrade found nothing; the album goes back to "imported" and rests.
	revert bool
}

func (s *Service) finishSearch(ctx context.Context, mbid string, o searchOutcome) {
	if o.skip {
		return
	}
	now := s.now()
	if o.revert {
		_, err := s.pool.Exec(ctx, `
			UPDATE wanted_albums SET status = 'imported', upgrade = false, status_detail = 'upgrade_none', search_attempts = 0, next_search_at = NULL,
			       last_searched_at = $2, upgrade_retry_at = $3, status_changed_at = $2
			 WHERE release_group_mbid = $1 AND status = 'searching'`, mbid, now, now.Add(upgradeRest))
		if err != nil {
			s.log.Warn("record upgrade result", "err", err)
		}
		return
	}
	attempts := "search_attempts"
	if o.countAttempt {
		attempts = "search_attempts + 1"
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE wanted_albums SET status = $2, status_detail = $3, last_searched_at = $4, next_search_at = $5,
		       search_attempts = `+attempts+`, status_changed_at = $4
		 WHERE release_group_mbid = $1 AND status = 'searching'`, mbid, o.status, o.detail, now, now.Add(o.wait))
	if err != nil {
		s.log.Warn("record search result", "err", err)
	}
}
