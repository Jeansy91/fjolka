package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
)

// Counts of one category by status.
type Counts struct {
	Pending int `json:"pending"`
	Applied int `json:"applied"`
	Ignored int `json:"ignored"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
	// Duplicate counts open rename items that are duplicates; they are not
	// part of Pending and Failed.
	Duplicate int `json:"duplicate"`
}

// ScanInfo is the plan and how far its scan has come.
type ScanInfo struct {
	ID int64 `json:"id"`
	// Status is scanning, paused, ready or failed.
	Status string `json:"status"`
	// Phase is names, years, tracks, folders or done.
	Phase       string     `json:"phase"`
	CheckCover  bool       `json:"checkCover"`
	Total       int        `json:"total"`
	Done        int        `json:"done"`
	Skipped     int        `json:"skipped"`
	FoldersSeen int        `json:"foldersSeen"`
	Error       string     `json:"error,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// RunInfo is one application of items.
type RunInfo struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Category string `json:"category"`
	// Status is running, done, undone or failed.
	Status     string          `json:"status"`
	Total      int             `json:"total"`
	Done       int             `json:"done"`
	Failed     int             `json:"failed"`
	Summary    json.RawMessage `json:"summary"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	// Undoable is set for the newest ended run (also a stopped or interrupted one) that was not undone and has something to revert.
	Undoable bool `json:"undoable"`
}

// Trash says what the trash folder holds.
type Trash struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Status is everything the page shows.
type Status struct {
	// Library is ok, not_set, not_found or not_writable.
	Library string `json:"library"`
	Path    string `json:"path"`
	// Running is the job that runs: scan, apply, undo, trash or "".
	Running string            `json:"running"`
	Scan    *ScanInfo         `json:"scan,omitempty"`
	Counts  map[string]Counts `json:"counts"`
	Run     *RunInfo          `json:"run,omitempty"`
	Trash   Trash             `json:"trash"`
}

// Status reads the state.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{Path: s.root, Library: "ok", Running: s.Running(), Counts: map[string]Counts{}}
	switch err := s.writable(); {
	case errors.Is(err, ErrNoLibrary) && s.root == "":
		st.Library = "not_set"
	case errors.Is(err, ErrNoLibrary):
		st.Library = "not_found"
	case err != nil:
		st.Library = "not_writable"
	}
	for _, c := range Categories {
		st.Counts[c] = Counts{}
	}
	var sc ScanInfo
	err := s.pool.QueryRow(ctx, `
		SELECT id, status, phase, check_cover, total, done, skipped, folders_seen, error, started_at, finished_at
		  FROM cleanup_scans ORDER BY id DESC LIMIT 1`).
		Scan(&sc.ID, &sc.Status, &sc.Phase, &sc.CheckCover, &sc.Total, &sc.Done, &sc.Skipped, &sc.FoldersSeen, &sc.Error, &sc.StartedAt, &sc.FinishedAt)
	switch {
	case err == nil:
		st.Scan = &sc
	case !errors.Is(err, pgx.ErrNoRows):
		return st, err
	}
	if st.Scan != nil {
		rows, err := s.pool.Query(ctx, `SELECT category, status, `+isDuplicate+`, count(*) FROM cleanup_items WHERE scan_id = $1 GROUP BY 1, 2, 3`, sc.ID)
		if err != nil {
			return st, err
		}
		for rows.Next() {
			var cat, status string
			var n int
			var dup bool
			if err := rows.Scan(&cat, &status, &dup, &n); err != nil {
				rows.Close()
				return st, err
			}
			c := st.Counts[cat]
			if dup && (status == StatusPending || status == StatusFailed) {
				c.Duplicate += n
				st.Counts[cat] = c
				continue
			}
			switch status {
			case StatusPending:
				c.Pending = n
			case StatusApplied:
				c.Applied = n
			case StatusIgnored:
				c.Ignored = n
			case StatusFailed:
				c.Failed = n
			case StatusSkipped:
				c.Skipped = n
			}
			st.Counts[cat] = c
		}
		rows.Close()
	}
	var run RunInfo
	var summary []byte
	err = s.pool.QueryRow(ctx, `
		SELECT id, kind, category, status, total, done, failed, summary, started_at, finished_at
		  FROM cleanup_runs WHERE kind = 'apply' ORDER BY id DESC LIMIT 1`).
		Scan(&run.ID, &run.Kind, &run.Category, &run.Status, &run.Total, &run.Done, &run.Failed, &summary, &run.StartedAt, &run.FinishedAt)
	switch {
	case err == nil:
		run.Summary = summary
		if run.Kind == "apply" && (run.Status == "done" || run.Status == "failed") {
			_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cleanup_undo WHERE run_id = $1)`, run.ID).Scan(&run.Undoable)
		}
		st.Run = &run
	case !errors.Is(err, pgx.ErrNoRows):
		return st, err
	}
	st.Trash = s.trashInfo()
	return st, nil
}

// trashMaxAge is how old the trash numbers may get while a run fills it.
const trashMaxAge = 30 * time.Second

// trashCache keeps the numbers of the trash folder: counting them stats every
// file in it, which takes seconds on a network mount.
type trashCache struct {
	// changes counts the jobs that may have changed the trash.
	changes atomic.Uint64

	mu   sync.Mutex // held while counting, so only one request does it
	info Trash
	at   time.Time // zero: never counted
	seen uint64    // changes when info was counted
}

// trashInfo counts what is in the trash folder. It counts again when a job has
// ended since the last time, and every trashMaxAge while a run or undo works.
func (s *Service) trashInfo() Trash {
	if s.root == "" {
		return Trash{}
	}
	c := &s.trash
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := c.changes.Load()
	if job := s.Running(); !c.at.IsZero() && seen == c.seen && (job != "apply" && job != "undo" || s.now().Sub(c.at) < trashMaxAge) {
		return c.info
	}
	var t Trash
	_ = filepath.WalkDir(filepath.Join(s.root, TrashDir), func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			t.Files++
			t.Bytes += fi.Size()
		}
		return nil
	})
	c.info, c.at, c.seen = t, s.now(), seen
	return t
}

// Item is a finding for the list.
type Item struct {
	ID       int64           `json:"id"`
	Category string          `json:"category"`
	Path     string          `json:"path"`
	Detail   json.RawMessage `json:"detail"`
	Status   string          `json:"status"`
	Error    string          `json:"error,omitempty"`
	// Duplicate compares the two files, in the list of duplicates.
	Duplicate *Duplicate `json:"duplicate,omitempty"`
}

// StatusDuplicate filters the items that are duplicates.
const StatusDuplicate = "duplicate"

// Items lists the findings of a category of the current plan, page by page.
// status "" lists the ones that still matter (pending and failed), without the
// duplicates, which have StatusDuplicate.
func (s *Service) Items(ctx context.Context, category, status string, offset, limit int) ([]Item, int, error) {
	if !validCategory(category) {
		return nil, 0, ErrBadRequest
	}
	limit = min(max(limit, 1), 200)
	offset = max(offset, 0)
	where := `i.scan_id = (SELECT max(id) FROM cleanup_scans) AND i.category = $1 AND i.status = ANY($2)`
	statuses := []string{StatusPending, StatusFailed}
	switch status {
	case "", StatusFailed:
		if status != "" {
			statuses = []string{status}
		}
		where += ` AND NOT ` + isDuplicate
	case StatusDuplicate:
		where += ` AND ` + isDuplicate
	default:
		statuses = []string{status}
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM cleanup_items i WHERE `+where, category, statuses).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.category, i.path, i.detail, i.status, i.error, coalesce(i.track_id, 0) FROM cleanup_items i WHERE `+where+` ORDER BY i.path, i.id OFFSET $3 LIMIT $4`,
		category, statuses, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Item{}
	var tracks []int64
	for rows.Next() {
		var it Item
		var det []byte
		var track int64
		if err := rows.Scan(&it.ID, &it.Category, &it.Path, &det, &it.Status, &it.Error, &track); err != nil {
			return nil, 0, err
		}
		it.Detail = det
		out = append(out, it)
		tracks = append(tracks, track)
	}
	rows.Close()
	if err := rows.Err(); err != nil || status != StatusDuplicate {
		return out, total, err
	}
	// The files are looked at now, not as they were at the scan.
	kept := out[:0]
	for i, it := range out {
		d, err := s.compare(ctx, tracks[i], it.Detail)
		if err == nil && d == nil && s.Running() == "" {
			// Nothing stands in the way any more: an ordinary rename again.
			if _, err := s.pool.Exec(ctx, `UPDATE cleanup_items SET detail = detail - 'conflict', status = 'pending', error = '' WHERE id = $1`, it.ID); err != nil {
				return nil, 0, err
			}
			total--
			continue
		}
		// A file that is gone or unreadable leaves the item without comparison.
		it.Duplicate = d
		kept = append(kept, it)
	}
	return kept, total, nil
}

// Ignore marks items as ignored (they stay out of "apply all"), or puts them back.
func (s *Service) Ignore(ctx context.Context, ids []int64, ignore bool) error {
	if len(ids) == 0 || len(ids) > 5000 {
		return ErrBadRequest
	}
	from, to := StatusPending, StatusIgnored
	if !ignore {
		from, to = StatusIgnored, StatusPending
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE cleanup_items SET status = $3, error = '' WHERE id = ANY($1) AND status IN ($2, 'failed') AND scan_id = (SELECT max(id) FROM cleanup_scans)`,
		ids, from, to)
	return err
}

// EmptyTrash deletes what the cleanup moved into the trash folder.
func (s *Service) EmptyTrash(ctx context.Context) error {
	if err := s.writable(); err != nil {
		return err
	}
	if err := s.begin("trash"); err != nil {
		return err
	}
	defer s.end()
	dir := filepath.Join(s.root, TrashDir)
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || !importer.Under(s.root, dir) {
		return importer.ErrNotRegular // a link or a file is not our trash folder
	}
	// RemoveAll doesn't follow links inside.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	// What was in the trash can't be restored any more.
	// An automatically removed single can't be restored in parts, so the moves
	// of its lyrics files go too.
	_, err = s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM cleanup_undo WHERE op IN ('trash', 'merge', 'repath', 'album')
		OR op = 'rename' AND run_id IN (SELECT id FROM cleanup_runs WHERE kind = 'auto')`)
	return err
}
