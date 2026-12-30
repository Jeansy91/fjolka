package retouch

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// OutdatedSQL is true for a row cr of cover_retouch whose result comes from a
// detector older than $1, the current version, so the cover is looked at again:
// no logo, a logo found, or a proposal made from a finding (score above 0).
// Boxes drawn by hand (score 0) and the admin's decisions (accepted, rejected)
// stay, failures are retried on their own. While the service is unavailable $1
// is 0 and nothing is outdated.
const OutdatedSQL = `(cr.detector < $1 AND (cr.status IN ('none', 'found')
	OR (cr.status = 'ready' AND coalesce(cr.score, 0) > 0)))`

// sameLogo is the overlap (intersection over union) from which a new box is
// taken for the logo a proposal was already made for.
const sameLogo = 0.5

// dueFrom selects the albums the scan looks at: with a cover that isn't known
// to be free of the logo, not retouched, and without a current decision. A decision is
// current while its base_rev matches the album's art_rev; failures are
// retried after a day, and a logo found without a rendered image is retried.
// Outdated results (see OutdatedSQL) are looked at again.
const dueFrom = `
	  FROM albums al JOIN artists ar ON ar.id = al.artist_id
	  LEFT JOIN cover_retouch cr ON cr.album_id = al.id
	 WHERE (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL)
	   AND al.art_clean IS NOT TRUE AND al.art_source IS DISTINCT FROM 'retouch'
	   AND (cr.album_id IS NULL OR cr.base_rev <> al.art_rev OR cr.status = 'found'
	        OR ` + OutdatedSQL + `
	        OR (cr.status = 'failed' AND cr.updated_at < now() - interval '1 day'))`

// Progress describes the scan job.
type Progress struct {
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Current    string     `json:"current,omitempty"`
	Processed  int64      `json:"processed"`
	Queued     int64      `json:"queued"`
	// Proposed counts the proposals made in this run (status ready).
	Proposed int64  `json:"proposed"`
	Failed   int64  `json:"failed"`
	Error    string `json:"error,omitempty"`
}

// Counts are the current decisions by status, plus the albums the next scan
// would look at.
type Counts struct {
	None     int `json:"none"`
	Found    int `json:"found"`
	Ready    int `json:"ready"`
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
	Failed   int `json:"failed"`
	Pending  int `json:"pending"`
}

// Status is the answer of the status endpoint.
type Status struct {
	Enabled   bool     `json:"enabled"`
	Available bool     `json:"available"`
	Running   bool     `json:"running"`
	Progress  Progress `json:"progress"`
	Counts    Counts   `json:"counts"`
}

// Status returns the service state, the progress of the current or last
// scan and the counts. When retouch is off it only says so.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{Enabled: s.Enabled()}
	if !st.Enabled {
		return st, nil
	}
	st.Available = s.Available(ctx)
	st.Running = s.running.Load()
	s.mu.Lock()
	st.Progress = s.st
	s.mu.Unlock()
	st.Progress.Running = st.Running
	if st.Running {
		st.Progress.Processed, st.Progress.Queued = s.processed.Load(), s.queued.Load()
		st.Progress.Proposed, st.Progress.Failed = s.proposed.Load(), s.failed.Load()
		st.Progress.Current, _ = s.current.Load().(string)
	}
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE cr.status = 'none'), count(*) FILTER (WHERE cr.status = 'found'),
		       count(*) FILTER (WHERE cr.status = 'ready'), count(*) FILTER (WHERE cr.status = 'accepted'),
		       count(*) FILTER (WHERE cr.status = 'rejected'), count(*) FILTER (WHERE cr.status = 'failed')
		  FROM cover_retouch cr JOIN albums al ON al.id = cr.album_id WHERE cr.base_rev = al.art_rev`).
		Scan(&st.Counts.None, &st.Counts.Found, &st.Counts.Ready, &st.Counts.Accepted, &st.Counts.Rejected, &st.Counts.Failed)
	if err != nil {
		return st, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*)`+dueFrom, s.DetectorVersion(ctx)).Scan(&st.Counts.Pending)
	return st, err
}

// Start runs the scan in the background. It returns ErrDisabled without a
// service, ErrNotReady while the service isn't up, and ErrRunning if a scan
// is active.
func (s *Service) Start(ctx context.Context) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	go func() {
		err := s.run(ctx)
		s.running.Store(false)
		if err != nil && ctx.Err() == nil {
			s.log.Error("retouch scan failed", "err", err)
		}
	}()
	return nil
}

// Run scans synchronously, for tests.
func (s *Service) Run(ctx context.Context) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	defer s.running.Store(false)
	return s.run(ctx)
}

func (s *Service) begin(ctx context.Context) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	if !s.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	if !s.Available(ctx) {
		s.running.Store(false)
		return ErrNotReady
	}
	return nil
}

func (s *Service) run(ctx context.Context) (err error) {
	start := time.Now()
	for _, c := range []interface{ Store(int64) }{&s.processed, &s.queued, &s.proposed, &s.failed} {
		c.Store(0)
	}
	s.current.Store("")
	s.mu.Lock()
	s.st = Progress{StartedAt: &start}
	s.mu.Unlock()
	defer func() {
		end := time.Now()
		p := Progress{StartedAt: &start, FinishedAt: &end, Processed: s.processed.Load(), Queued: s.queued.Load(),
			Proposed: s.proposed.Load(), Failed: s.failed.Load()}
		if err != nil && ctx.Err() == nil {
			p.Error = err.Error()
		}
		s.mu.Lock()
		s.st = p
		s.mu.Unlock()
		if err == nil {
			s.log.Info("retouch scan finished", "took", end.Sub(start).Round(time.Second),
				"processed", p.Processed, "proposed", p.Proposed, "failed", p.Failed)
		}
	}()

	detector := s.DetectorVersion(ctx)
	var todo int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+dueFrom, detector).Scan(&todo); err != nil {
		return err
	}
	s.queued.Store(todo)
	if todo == 0 {
		return nil
	}
	s.log.Info("retouch scan started", "queued", todo)

	var last int64
	fails := 0
	for {
		rows, err := s.pool.Query(ctx, `
			SELECT al.id, al.title, ar.name, al.art_rev, coalesce(al.cover_path, ''), coalesce(al.art_source, ''), coalesce(al.art_path, '')`+
			dueFrom+` AND al.id > $2 ORDER BY al.id LIMIT $3`, detector, last, batchSize)
		if err != nil {
			return err
		}
		var batch []albumState
		for rows.Next() {
			a, err := scanState(rows)
			if err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, a := range batch {
			last = a.id
			s.current.Store(a.artist + " – " + a.title)
			// An admin may have decided since the batch was read.
			var due bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1`+dueFrom+` AND al.id = $2)`, detector, a.id).Scan(&due); err != nil {
				return err
			}
			if !due {
				s.processed.Add(1)
				continue
			}
			err := s.process(ctx, a)
			s.processed.Add(1)
			switch {
			case err == nil:
				fails = 0
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.Is(err, ErrChanged):
				// The cover was changed during the run; the next scan sees it.
			case errors.Is(err, ErrUnavailable), errors.Is(err, ErrNotReady):
				s.failed.Add(1)
				fails++
				s.log.Warn("retouch service failed", "album", a.artist+" – "+a.title, "err", err)
				if fails >= maxFailures {
					return fmt.Errorf("giving up after %d failures in a row: %w", maxFailures, err)
				}
			default:
				// A problem with this one image: remember it and go on.
				s.failed.Add(1)
				fails = 0
				s.log.Warn("retouch failed for album", "album", a.artist+" – "+a.title, "err", err)
				// A failed recheck keeps the old finding; it stays outdated,
				// so the next scan tries again.
				old, serr := s.outdatedFinding(ctx, a, detector)
				if serr != nil {
					return serr
				}
				if old {
					continue
				}
				if serr := s.save(ctx, a, result{status: StatusFailed, err: err.Error()}); serr != nil && !errors.Is(serr, ErrChanged) {
					return serr
				}
			}
		}
	}
}

// outdatedFinding reports whether the stored result of the album's cover is an
// outdated finding (see OutdatedSQL).
func (s *Service) outdatedFinding(ctx context.Context, a albumState, detector int) (bool, error) {
	var old bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cover_retouch cr
		 WHERE cr.album_id = $2 AND cr.base_rev = $3 AND cr.status <> 'none' AND `+OutdatedSQL+`)`,
		detector, a.id, a.rev).Scan(&old)
	return old, err
}

// process detects the logo on one album and renders a proposal. It never
// applies one: that takes an admin.
func (s *Service) process(ctx context.Context, a albumState) error {
	img, err := s.loadCover(a)
	if err != nil {
		return err
	}
	box, v, err := s.detect(ctx, a, img)
	if err != nil || box == nil {
		return err
	}
	if err := s.render(ctx, a, img, *box, v); err != nil {
		return err
	}
	s.proposed.Add(1)
	return nil
}
