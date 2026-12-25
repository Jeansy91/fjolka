// Renames that are blocked by each other: track 02 wants the name of 01 while
// 01 has not moved yet, or two files want to swap names.
package cleanup

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
)

// blocked reports whether the outcome may change once other items have moved.
func blocked(o outcome) bool {
	return o.status == StatusFailed && (o.msg == conflictExists || o.msg == conflictFormat)
}

// unblock tries the blocked items again as long as that gets somewhere, then
// resolves those that wait for each other in a circle. report is called for
// every item that did not stay blocked.
func (r *runner) unblock(ctx context.Context, items []pendingItem, report func(pendingItem, outcome)) {
	for progress := true; progress && ctx.Err() == nil; {
		progress = false
		var still []pendingItem
		for _, it := range items {
			if ctx.Err() != nil {
				return
			}
			out := r.do(ctx, it)
			if out.status == "" || blocked(out) {
				still = append(still, it)
				continue
			}
			report(it, out)
			progress = true
		}
		items = still
	}
	if ctx.Err() == nil {
		r.cycles(ctx, items, report)
	}
}

type waiting struct {
	it      pendingItem
	cur, to string
}

// cycles finds the circles among the blocked items and renames each through a
// temporary name.
func (r *runner) cycles(ctx context.Context, items []pendingItem, report func(pendingItem, outcome)) {
	s := r.s
	var list []waiting
	at := map[string]int{} // present path, in lower case
	for _, it := range items {
		var d struct{ To string }
		if json.Unmarshal(it.detail, &d) != nil {
			continue
		}
		to, err := s.absOf(d.To)
		if err != nil {
			continue
		}
		cur, err := r.trackPath(ctx, it.trackID)
		if err != nil {
			continue
		}
		if _, err := s.regularFile(cur); err != nil {
			continue
		}
		to = filepath.Join(s.realPath(filepath.Dir(to)), filepath.Base(to))
		at[strings.ToLower(cur)] = len(list)
		list = append(list, waiting{it, cur, to})
	}
	// next is the item whose file has the name that item i wants.
	next := func(i int) (int, bool) {
		j, ok := at[strings.ToLower(list[i].to)]
		return j, ok && j != i && s.sameFile(list[i].to, list[j].cur)
	}
	seen := map[int]bool{}
	for start := range list {
		var path []int
		pos := map[int]int{}
		for i := start; ctx.Err() == nil; {
			if from, ok := pos[i]; ok {
				r.rotate(ctx, list, path[from:], report)
				break
			}
			if seen[i] {
				break
			}
			seen[i] = true
			pos[i] = len(path)
			path = append(path, i)
			j, ok := next(i)
			if !ok {
				break
			}
			i = j
		}
	}
}

// rotate renames a circle: each member wants the name of the one after it, the
// last that of the first. All of it happens or nothing.
func (r *runner) rotate(ctx context.Context, list []waiting, circle []int, report func(pendingItem, outcome)) {
	s := r.s
	var mark int64
	if err := s.pool.QueryRow(context.WithoutCancel(ctx), `SELECT coalesce(max(id), 0) FROM cleanup_undo WHERE run_id = $1`, r.runID).Scan(&mark); err != nil {
		return
	}
	left := r.lyricsLeft
	first := list[circle[0]]
	tmp := s.tempName(first.cur, false)
	err := r.move(ctx, first.it, first.cur, tmp)
	for k := len(circle) - 1; k > 0 && err == nil; k-- {
		w := list[circle[k]]
		err = r.move(ctx, w.it, w.cur, w.to)
	}
	if err == nil {
		err = r.move(ctx, first.it, tmp, first.to)
	}
	if err != nil {
		s.log.Warn("library cleanup: could not swap names", "file", filepath.Base(first.cur), "err", err)
		r.rollback(context.WithoutCancel(ctx), mark)
		r.lyricsLeft = left
		return
	}
	for _, i := range circle {
		report(list[i].it, applied())
	}
}

// rollback reverts the moves and row changes of this run that were logged after mark.
func (r *runner) rollback(ctx context.Context, mark int64) {
	s := r.s
	rows, err := s.pool.Query(ctx, `SELECT id, item_id, op, old_path, new_path, data FROM cleanup_undo WHERE run_id = $1 AND id > $2 AND op IN ('rename', 'trash', 'merge', 'repath', 'album') ORDER BY id DESC`, r.runID, mark)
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
		return
	}
	r.revertAll(ctx, ops, func(o undoOp, err error) {
		if err != nil {
			r.stuck = true
			s.log.Error("library cleanup: could not revert a step", "path", o.new, "err", err)
			return
		}
		_, _ = s.pool.Exec(ctx, `DELETE FROM cleanup_undo WHERE id = $1`, o.id)
		if o.op == "rename" {
			r.moves--
		}
	})
}
