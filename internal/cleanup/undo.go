package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.senan.xyz/taglib"
)

type undoOp struct {
	id       int64
	itemID   *int64
	op       string
	old, new string
	data     []byte
}

// Undo reverts the last run that changed something: renamed files go back (the
// database follows, so plays and likes stay), removed tags are written again and
// added ones removed unless they were changed since,
// lyrics files that were created are deleted, moved orphans return from the
// trash, removed empty folders are made again. Cover and tag container changes
// can't be reverted. It returns when the undo has started.
func (s *Service) Undo(ctx context.Context) error {
	if err := s.writable(); err != nil {
		return err
	}
	var runID int64
	var cat string
	err := s.pool.QueryRow(ctx, `
		SELECT id, category FROM cleanup_runs WHERE kind = 'apply' AND status = 'done'
		   AND id = (SELECT max(id) FROM cleanup_runs) AND EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = cleanup_runs.id)`).Scan(&runID, &cat)
	if err != nil {
		return ErrNothingToDo
	}
	if err := s.begin("undo"); err != nil {
		return err
	}
	release := func() {}
	if s.hold != nil {
		rel, err := s.hold()
		if err != nil {
			s.end()
			return ErrScanRunning
		}
		release = rel
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cleanup_runs SET status = 'running', done = 0, failed = 0 WHERE id = $1`, runID); err != nil {
		release()
		s.end()
		return err
	}
	go func() {
		defer s.end()
		s.undoRun(runID, cat, release)
	}()
	return nil
}

func (s *Service) undoRun(runID int64, cat string, release func()) {
	ctx := context.WithoutCancel(s.baseCtx)
	rows, err := s.pool.Query(ctx, `SELECT id, item_id, op, old_path, new_path, data FROM cleanup_undo WHERE run_id = $1 ORDER BY id DESC`, runID)
	var ops []undoOp
	if err == nil {
		for rows.Next() {
			var o undoOp
			if err = rows.Scan(&o.id, &o.itemID, &o.op, &o.old, &o.new, &o.data); err != nil {
				break
			}
			ops = append(ops, o)
		}
		rows.Close()
	}
	if err != nil {
		s.log.Error("library cleanup: undo log unreadable", "err", err)
		release()
		_, _ = s.pool.Exec(ctx, `UPDATE cleanup_runs SET status = 'done' WHERE id = $1`, runID)
		return
	}
	_, _ = s.pool.Exec(ctx, `UPDATE cleanup_runs SET total = $2 WHERE id = $1`, runID, len(ops))
	r := &runner{s: s, runID: runID, coverDirs: map[string]bool{}}
	restored, failedN := 0, 0
	items := map[int64]bool{}
	for i, o := range ops {
		if err := r.revert(ctx, o); err != nil {
			failedN++
			s.log.Warn("library cleanup: could not revert a step", "op", o.op, "path", o.new, "err", err)
		} else {
			restored++
			_, _ = s.pool.Exec(ctx, `DELETE FROM cleanup_undo WHERE id = $1`, o.id)
			if o.itemID != nil {
				items[*o.itemID] = true
			}
		}
		if i%5 == 4 {
			_, _ = s.pool.Exec(ctx, `UPDATE cleanup_runs SET done = $2, failed = $3 WHERE id = $1`, runID, i+1, failedN)
		}
	}
	ids := make([]int64, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	// What was reverted can be applied again.
	_, _ = s.pool.Exec(ctx, `UPDATE cleanup_items SET status = 'pending', error = '', run_id = NULL WHERE id = ANY($1) AND run_id = $2`, ids, runID)
	release()
	if s.scan != nil {
		for d := range r.coverDirs {
			if err := s.scan(ctx, d, true); err != nil {
				s.log.Warn("library cleanup: scan of a folder failed, the next scan will find it", "err", err)
			}
		}
	}
	if s.scan != nil && cat == CatRename {
		if err := s.scan(ctx, s.root, false); err != nil {
			s.log.Warn("library cleanup: scan after undo failed, the next scan will do it", "err", err)
		}
	}
	status := "undone"
	if failedN > 0 {
		status = "done" // something is left in the log; undo can be tried again
	}
	b, _ := json.Marshal(map[string]any{"undo": map[string]int{"restored": restored, "failed": failedN}})
	_, _ = s.pool.Exec(ctx, `UPDATE cleanup_runs SET status = $2, done = $3, failed = $4, summary = summary || $5, undone_at = now() WHERE id = $1`,
		runID, status, len(ops), failedN, b)
}

func (r *runner) revert(ctx context.Context, o undoOp) error {
	s := r.s
	switch o.op {
	case "rename":
		from, err := s.absOf(o.new)
		if err != nil {
			return err
		}
		to, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		if _, err := s.regularFile(from); err != nil {
			return err
		}
		if err := s.moveInto(from, to); err != nil {
			return err
		}
		if err := s.remapBack(ctx, from, to); err != nil {
			_ = moveFile(to, from)
			return err
		}
		s.removeEmptyParents(filepath.Dir(from))
	case "lyrics_file":
		p, err := s.absOf(o.new)
		if err != nil {
			return err
		}
		if _, err := s.regularFile(p); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		return os.Remove(p)
	case "trash":
		from, err := s.absOf(o.new)
		if err != nil {
			return err
		}
		to, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		if _, err := s.regularFile(from); err != nil {
			return err
		}
		if err := s.moveInto(from, to); err != nil {
			return err
		}
		s.removeEmptyParents(filepath.Dir(from))
	case "rmdir":
		p, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			return err
		}
		return s.parentInside(p)
	case "tags":
		p, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		var d struct {
			Removed map[string][]string `json:"removed"`
			Added   map[string][]string `json:"added"`
		}
		if err := json.Unmarshal(o.data, &d); err != nil {
			return err
		}
		if len(d.Removed) == 0 && len(d.Added) == 0 {
			return nil
		}
		if _, err := s.regularFile(p); err != nil {
			return err
		}
		tags, err := taglib.ReadTags(p)
		if err != nil {
			return err
		}
		merged := map[string][]string{}
		for k, v := range tags {
			merged[strings.ToUpper(k)] = v
		}
		changed := false
		for k, v := range d.Added {
			// A value somebody changed since stays.
			if k = strings.ToUpper(k); slices.Equal(merged[k], v) {
				delete(merged, k)
				changed = true
				if k == taglib.DiscNumber {
					r.coverDirs[filepath.Dir(p)] = true
				}
			}
		}
		for k, v := range d.Removed {
			if _, ok := merged[strings.ToUpper(k)]; !ok {
				merged[strings.ToUpper(k)] = v
				changed = true
			}
		}
		if !changed {
			return nil
		}
		return r.rewriteFile(ctx, p, merged)
	}
	return nil
}

// remapBack is remapPath for an undone rename: the track whose file is at from
// gets the path to.
func (s *Service) remapBack(ctx context.Context, from, to string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	for _, q := range []string{`UPDATE tracks SET path = $2 WHERE path = $1`, `UPDATE tracks SET cover_path = $2 WHERE cover_path = $1`, `UPDATE albums SET cover_path = $2 WHERE cover_path = $1`} {
		if _, err := tx.Exec(ctx, q, from, to); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
