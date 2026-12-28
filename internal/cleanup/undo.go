package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
)

type undoOp struct {
	id       int64
	itemID   *int64
	op       string
	old, new string
	data     []byte
}

// Undo reverts the last run that changed something, also one that was stopped
// or interrupted: renamed files go back (the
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
		SELECT id, category FROM cleanup_runs WHERE kind = 'apply' AND status IN ('done', 'failed')
		   AND id = (SELECT max(id) FROM cleanup_runs WHERE kind = 'apply') AND EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = cleanup_runs.id)`).Scan(&runID, &cat)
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

// forgetRemovedEPs drops the notes of the EPs a run removed (see noteRemovedEP).
const forgetRemovedEPs = `DELETE FROM skipped_eps WHERE removed AND run_id = $1`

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
	r := &runner{s: s, runID: runID, coverDirs: map[string]bool{}, inUse: map[string]bool{}}
	s.lists.start()
	restored, failedN := 0, 0
	items := map[int64]bool{}
	i := 0
	r.revertAll(ctx, ops, func(o undoOp, err error) {
		if err != nil {
			failedN++
			s.log.Warn("library cleanup: could not revert a step", "op", o.op, "path", o.new, "err", err)
		} else {
			restored++
			_, _ = s.pool.Exec(ctx, `DELETE FROM cleanup_undo WHERE id = $1`, o.id)
			if o.itemID != nil {
				items[*o.itemID] = true
			}
		}
		if i++; i%5 == 0 {
			_, _ = s.pool.Exec(ctx, `UPDATE cleanup_runs SET done = $2, failed = $3 WHERE id = $1`, runID, i, failedN)
		}
	})
	ids := make([]int64, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	// What was reverted can be applied again.
	_, _ = s.pool.Exec(ctx, `UPDATE cleanup_items SET status = 'pending', error = '', run_id = NULL WHERE id = ANY($1) AND run_id = $2`, ids, runID)
	// Items that a folder rename settled have no step of their own.
	if cat == CatRename && failedN == 0 {
		_, _ = s.pool.Exec(ctx, `UPDATE cleanup_items SET status = 'pending', error = '', run_id = NULL WHERE run_id = $1 AND status = 'applied'`, runID)
	}
	// The EPs are back, so automatic downloads may treat them as before.
	if failedN == 0 {
		if _, err := s.pool.Exec(ctx, forgetRemovedEPs, runID); err != nil {
			s.log.Warn("library cleanup: could not forget a removed EP", "err", err)
		}
	}
	s.lists.stop()
	release()
	if s.scan != nil {
		for d := range r.coverDirs {
			if _, err := os.Stat(d); err != nil {
				continue
			}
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
	s.finalExec(ctx, `UPDATE cleanup_runs SET status = $2, done = $3, failed = $4, summary = summary || $5, undone_at = now() WHERE id = $1`,
		runID, status, len(ops), failedN, b)
}

// revertAll reverts the steps in the order given (newest first) and reports
// each. The lyrics files of an audio file were logged after it, so they go back
// first; an intent spans them and the audio file, so that a server that dies
// in between brings them together again.
func (r *runner) revertAll(ctx context.Context, ops []undoOp, report func(undoOp, error)) {
	s := r.s
	until, done := -1, func() {}
	for i, o := range ops {
		if i > until && o.op == "rename" && o.itemID != nil && *o.itemID != 0 && isLyricsExt(filepath.Ext(o.new)) {
			j := slices.IndexFunc(ops[i:], func(a undoOp) bool {
				return a.op == "rename" && a.itemID != nil && *a.itemID == *o.itemID && importer.IsAudio(a.new)
			})
			if j >= 0 {
				from, err1 := s.absOf(ops[i+j].old)
				to, err2 := s.absOf(ops[i+j].new)
				if err1 == nil && err2 == nil {
					if d, err := s.intend(ctx, from, "", to, false); err == nil {
						until, done = i+j, d
					}
				}
			}
		}
		report(o, r.revert(ctx, o))
		if i == until {
			done()
		}
	}
}

func (r *runner) revert(ctx context.Context, o undoOp) error {
	s := r.s
	switch o.op {
	case opAlbum:
		// The rows stay out while a file is missing, or the next scan would drop
		// them with what people did; the album can still be restored.
		if r.stuck {
			return errors.New("not every file is back")
		}
		return s.revertAlbum(ctx, o)
	case "rename":
		from, err := s.absOf(o.new)
		if err != nil {
			return err
		}
		to, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		from = s.realPath(from)
		// Folders keep their spelling here; "rename_dir" steps change it back.
		to = filepath.Join(s.realPath(filepath.Dir(to)), filepath.Base(to))
		if s.isBack(from, to) {
			return s.remapBack(ctx, from, to) // the database may still lag
		}
		if _, err := s.regularFile(from); err != nil {
			return err
		}
		if err := s.relocate(ctx, from, to, func() error { return s.remapBack(ctx, from, to) }); err != nil {
			return err
		}
		s.removeEmptyParents(filepath.Dir(from))
	case "rename_dir":
		from, err := s.absOf(o.new)
		if err != nil {
			return err
		}
		to, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		from = s.realPath(from)
		to = filepath.Join(filepath.Dir(from), filepath.Base(to))
		if from == to {
			return nil
		}
		if !s.sameEntry(from, to) {
			return fmt.Errorf("%s is not there to rename", o.new)
		}
		err = s.caseRename(ctx, from, to, true, func() error { return s.remapDir(ctx, from, to) })
		s.lists.clear()
		return err
	case "merge":
		if err := s.unmerge(ctx, o.data); err != nil {
			return err
		}
		p, err := s.absOf(o.new)
		if err != nil {
			return err
		}
		r.coverDirs[filepath.Dir(p)] = true
	case "repath":
		var d mergeData
		if err := json.Unmarshal(o.data, &d); err != nil {
			return err
		}
		to, err := s.absOf(o.old)
		if err != nil {
			return err
		}
		_, err = s.pool.Exec(ctx, `UPDATE tracks SET path = $2, size = $3, mtime_us = $4 WHERE id = $1`, d.Loser, to, d.Size, d.Mtime)
		return err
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
		defer s.forget(p)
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
		if s.isBack(from, to) {
			return nil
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
		if err := s.mkdirAll(p); err != nil {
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
		w, err := s.openWork(ctx, p)
		if err != nil {
			return err
		}
		defer w.close()
		tags, err := taglib.ReadTags(w.read())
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
		return r.rewriteFile(ctx, w, merged, nil)
	}
	return nil
}

// isBack reports whether the file of a move from to to from is at to already:
// a server died between logging the step and doing it, or while undoing it.
func (s *Service) isBack(from, to string) bool {
	if _, err := s.disk.Lstat(from); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	_, err := s.regularFile(to)
	return err == nil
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
