package covercheck

import (
	"context"
	"time"

	"github.com/jeansy91/fjolka/internal/retouch"
)

// Progress describes the check job.
type Progress struct {
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Current    string     `json:"current,omitempty"`
	Processed  int64      `json:"processed"`
	Queued     int64      `json:"queued"`
	// Flagged counts the albums flagged in this run.
	Flagged int64  `json:"flagged"`
	Failed  int64  `json:"failed"`
	Error   string `json:"error,omitempty"`
}

// Counts are the current results by status, plus the albums with a cover that
// have no current result.
type Counts struct {
	Flagged  int `json:"flagged"`
	Problems int `json:"problems"`
	Hints    int `json:"hints"`
	Ignored  int `json:"ignored"`
	OK       int `json:"ok"`
	Failed   int `json:"failed"`
	Pending  int `json:"pending"`
}

// Settings are the values admins can change.
type Settings struct {
	MinSize int `json:"minSize"`
}

// Status is the answer of the status endpoint.
type Status struct {
	Running  bool           `json:"running"`
	Progress Progress       `json:"progress"`
	Counts   Counts         `json:"counts"`
	Issues   map[string]int `json:"issues"`
	Settings Settings       `json:"settings"`
	// PADetection is true when the retouch service is configured and reachable,
	// so Parental Advisory logos are looked for.
	PADetection bool `json:"paDetection"`
}

// outdatedLogo is true for albums whose logo result is outdated for detector
// version $1 (see retouch.OutdatedSQL), so it is asked again. It leaves out what
// advisory skips, and results with an error, which never get that far.
const outdatedLogo = `(al.art_clean IS NOT TRUE AND al.art_source IS DISTINCT FROM 'retouch' AND cc.error IS NULL
	AND EXISTS (SELECT 1 FROM cover_retouch cr WHERE cr.album_id = al.id AND cr.base_rev = al.art_rev
	               AND ` + retouch.OutdatedSQL + `))`

// Status returns the progress of the current or last run, the counts of the
// review queue and the settings.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{Running: s.runner.Running(), Issues: map[string]int{}}
	s.mu.Lock()
	st.Progress = s.st
	s.mu.Unlock()
	st.Progress.Running = st.Running
	if st.Running {
		st.Progress.Processed, st.Progress.Queued = s.processed.Load(), s.queued.Load()
		st.Progress.Flagged, st.Progress.Failed = s.flagged.Load(), s.failed.Load()
		st.Progress.Current, _ = s.current.Load().(string)
	}
	minSize, err := s.MinSize(ctx)
	if err != nil {
		return st, err
	}
	st.Settings.MinSize = minSize
	st.PADetection = s.retouch.Available(ctx)
	c := &st.Counts
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE cc.status = 'flagged'),
		       count(*) FILTER (WHERE cc.status = 'flagged' AND cc.severity = 'problem'),
		       count(*) FILTER (WHERE cc.status = 'flagged' AND cc.severity = 'hint'),
		       count(*) FILTER (WHERE cc.status = 'ignored'), count(*) FILTER (WHERE cc.status = 'ok'),
		       count(*) FILTER (WHERE cc.status = 'failed')
		  FROM cover_check cc JOIN albums al ON al.id = cc.album_id WHERE `+currentCond).
		Scan(&c.Flagged, &c.Problems, &c.Hints, &c.Ignored, &c.OK, &c.Failed)
	if err != nil {
		return st, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FROM albums al LEFT JOIN cover_check cc ON cc.album_id = al.id
		 WHERE (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL)
		   AND (cc.album_id IS NULL OR cc.version <> $2 OR NOT starts_with(cc.fingerprint, 'r' || al.art_rev || '|')
		        OR `+outdatedLogo+`)`, s.retouch.DetectorVersion(ctx), checkerVersion).
		Scan(&c.Pending)
	if err != nil {
		return st, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT i->>'code', count(*)
		  FROM cover_check cc JOIN albums al ON al.id = cc.album_id
		 CROSS JOIN LATERAL jsonb_array_elements(cc.issues) i
		 WHERE cc.status = 'flagged' AND `+currentCond+`
		 GROUP BY 1`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var n int
		if err := rows.Scan(&code, &n); err != nil {
			return st, err
		}
		st.Issues[code] = n
	}
	return st, rows.Err()
}

// Start runs the check in the background. It returns ErrRunning if a run is
// active.
func (s *Service) Start(ctx context.Context) error {
	return s.runner.Start(ErrRunning, func() func() {
		err := s.run(ctx)
		return func() {
			if err != nil && ctx.Err() == nil {
				s.log.Error("cover check failed", "err", err)
			}
		}
	})
}

// Run checks synchronously, for tests.
func (s *Service) Run(ctx context.Context) error {
	return s.runner.Run(ErrRunning, func() error { return s.run(ctx) })
}

func (s *Service) run(ctx context.Context) (err error) {
	start := time.Now()
	for _, c := range []interface{ Store(int64) }{&s.processed, &s.queued, &s.flagged, &s.failed} {
		c.Store(0)
	}
	s.current.Store("")
	s.paFails.Store(0)
	s.mu.Lock()
	s.st = Progress{StartedAt: &start}
	s.mu.Unlock()
	defer func() {
		end := time.Now()
		p := Progress{StartedAt: &start, FinishedAt: &end, Processed: s.processed.Load(), Queued: s.queued.Load(),
			Flagged: s.flagged.Load(), Failed: s.failed.Load()}
		if err != nil && ctx.Err() == nil {
			p.Error = err.Error()
		}
		s.mu.Lock()
		s.st = p
		s.mu.Unlock()
		if err == nil {
			s.log.Info("cover check finished", "took", end.Sub(start).Round(time.Second),
				"processed", p.Processed, "flagged", p.Flagged, "failed", p.Failed)
		}
	}()

	minSize, err := s.MinSize(ctx)
	if err != nil {
		return err
	}
	due, err := s.due(ctx, minSize)
	if err != nil {
		return err
	}
	s.queued.Store(int64(len(due)))
	if len(due) == 0 {
		return nil
	}
	s.log.Info("cover check started", "queued", len(due))

	// One album at a time, so the job stays cheap on small machines.
	for len(due) > 0 {
		ids := due[:min(batchSize, len(due))]
		due = due[len(ids):]
		rows, err := s.pool.Query(ctx, albumSelect+` WHERE al.id = ANY($1) AND (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL) ORDER BY al.id`, ids)
		if err != nil {
			return err
		}
		var batch []album
		for rows.Next() {
			a, err := scanAlbum(rows)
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
		s.processed.Add(int64(len(ids) - len(batch))) // albums that lost their cover meanwhile
		for _, a := range batch {
			s.current.Store(a.artist + " – " + a.title)
			status, err := s.process(ctx, a, minSize)
			if err != nil {
				return err
			}
			s.processed.Add(1)
			switch status {
			case StatusFlagged:
				s.flagged.Add(1)
			case StatusFailed:
				s.failed.Add(1)
			}
		}
	}
	return nil
}

// dueRow is an album with its stored result, for deciding whether it needs a check.
type dueRow struct {
	id             int64
	rev            int
	artPath, local string
	// stored result; fingerprint is nil when there is none
	fingerprint   *string
	version       int
	status        string
	checkedAt     *time.Time
	width, height int
	hasLow, hasPA bool
	// paNow is true when the retouch feature has a current logo finding.
	paNow bool
	// paOld is true when a newer detector should look again (see outdatedLogo).
	paOld bool
}

// needsCheck decides whether the stored result is out of date: there is none,
// the checks or the image changed, a failure is old enough to try again, the
// size limit moved over the image, the retouch feature found a logo since, or
// its service has a newer detector to look again.
func (r dueRow) needsCheck(fp string, minSize int, now time.Time) bool {
	switch {
	case r.fingerprint == nil || *r.fingerprint != fp || r.version != checkerVersion:
		return true
	case r.status == StatusFailed:
		return r.checkedAt == nil || now.Sub(*r.checkedAt) > retryFailedAfter
	case r.paNow != r.hasPA || r.paOld:
		return true
	case r.width > 0 && r.height > 0:
		return (min(r.width, r.height) < minSize) != r.hasLow
	}
	return false
}

// due lists the ids of the albums with a cover that need a check. Looking at a
// file takes a stat call, no more.
func (s *Service) due(ctx context.Context, minSize int) ([]int64, error) {
	var ids []int64
	var last int64
	now := time.Now()
	detector := s.retouch.DetectorVersion(ctx)
	for {
		rows, err := s.pool.Query(ctx, `
			SELECT al.id, al.art_rev, coalesce(al.art_path, ''), coalesce(al.cover_path, ''),
			       cc.fingerprint, coalesce(cc.version, 0), coalesce(cc.status, ''), cc.checked_at,
			       coalesce(cc.width, 0), coalesce(cc.height, 0),
			       coalesce(cc.issues @> '[{"code": "low_resolution"}]'::jsonb, false),
			       coalesce(cc.issues @> '[{"code": "parental_advisory"}]'::jsonb, false),
			       EXISTS (SELECT 1 FROM cover_retouch cr WHERE cr.album_id = al.id AND cr.base_rev = al.art_rev
			                  AND cr.status IN ('found', 'ready')),
			       `+outdatedLogo+`
			  FROM albums al LEFT JOIN cover_check cc ON cc.album_id = al.id
			 WHERE (al.cover_path IS NOT NULL OR al.art_path IS NOT NULL) AND al.id > $2
			 ORDER BY al.id LIMIT $3`, detector, last, scanBatch)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			var r dueRow
			if err := rows.Scan(&r.id, &r.rev, &r.artPath, &r.local, &r.fingerprint, &r.version, &r.status, &r.checkedAt,
				&r.width, &r.height, &r.hasLow, &r.hasPA, &r.paNow, &r.paOld); err != nil {
				rows.Close()
				return nil, err
			}
			n++
			last = r.id
			f, ferr := s.covers.Find(r.artPath, r.local)
			if r.needsCheck(fingerprint(r.rev, f, ferr), minSize, now) {
				ids = append(ids, r.id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if n < scanBatch {
			return ids, nil
		}
	}
}
