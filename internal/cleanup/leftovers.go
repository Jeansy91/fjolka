// A server that dies while a run writes a file leaves it under its hidden name
// next to the original. The next start removes it. Only names that the
// interrupted run can have used are looked at; the library is never walked.
package cleanup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
)

const (
	// leftoverBefore and leftoverItems bound the unfinished items that are
	// looked at, around the place where the run stopped.
	leftoverBefore = 100
	leftoverItems  = 500
)

// cleanLeftovers removes the temporary files of the runs that did not end. It
// must run before they are marked as ended.
func (s *Service) cleanLeftovers(ctx context.Context) error {
	if s.root == "" {
		return nil
	}
	if fi, err := os.Stat(s.root); err != nil || !fi.IsDir() {
		return nil // not mounted
	}
	type run struct {
		ID       int64
		Scan     int64
		Category string
	}
	rows, err := s.pool.Query(ctx, `SELECT id, coalesce(scan_id, 0), category FROM cleanup_runs WHERE status = 'running' AND kind <> 'auto'`)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[run])
	if err != nil {
		return err
	}
	for _, r := range runs {
		// The files of the items the run had not finished. A migration of the
		// upgrade that interrupted it may have set some of them to ignored.
		rows, err := s.pool.Query(ctx, `
			WITH open AS (SELECT id, track_id, path FROM cleanup_items
			               WHERE scan_id = $1 AND category = $2 AND status IN ('pending', 'failed', 'ignored') AND run_id IS DISTINCT FROM $3),
			     first AS (SELECT id FROM open
			                WHERE id < coalesce((SELECT max(id) FROM cleanup_items WHERE run_id = $3 AND category = $2), 0)
			                ORDER BY id DESC OFFSET $4 LIMIT 1)
			SELECT CASE WHEN o.track_id IS NULL THEN '' ELSE coalesce(t.path, '') END, o.path
			  FROM open o LEFT JOIN tracks t ON t.id = o.track_id
			 WHERE o.id >= coalesce((SELECT id FROM first), 0) ORDER BY o.id LIMIT $5`,
			r.Scan, r.Category, r.ID, leftoverBefore, leftoverItems)
		if err != nil {
			return err
		}
		type open struct{ Track, Path string }
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[open])
		if err != nil {
			return err
		}
		for _, it := range items {
			switch {
			case it.Track != "":
				s.removeLeftovers(r.ID, filepath.Clean(it.Track))
			case r.Category == CatCover:
				s.removeCoverLeftovers(r.ID, it.Path)
			}
		}
		// An undo rewrites the files of its steps, the newest first.
		rows, err = s.pool.Query(ctx, `SELECT old_path FROM cleanup_undo WHERE run_id = $1 AND op = 'tags' ORDER BY id DESC LIMIT $2`, r.ID, leftoverBefore)
		if err != nil {
			return err
		}
		paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, rel := range paths {
			if p, err := s.absOf(rel); err == nil {
				s.removeLeftovers(r.ID, p)
			}
		}
	}
	return nil
}

// removeLeftovers removes what rewriting the audio file, or writing its lyrics
// file, can have left.
func (s *Service) removeLeftovers(runID int64, audio string) {
	dir, base := filepath.Dir(audio), filepath.Base(audio)
	prefix := fmt.Sprintf(".fjolka-%d-", runID)
	for _, name := range []string{prefix + base, ".fjolka-strip-" + prefix + base, prefix + filepath.Base(importer.LyricsPath(audio))} {
		s.removeLeftover(filepath.Join(dir, name))
	}
}

// removeCoverLeftovers removes what writing the covers of one folder can have
// left: the cover file and the files a cover is embedded in.
func (s *Service) removeCoverLeftovers(runID int64, rel string) {
	dir, err := s.absOf(rel)
	if err != nil {
		return
	}
	entries, err := s.disk.ReadDir(dir)
	if err != nil {
		return
	}
	names := []string{"cover.jpg"}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	for _, name := range names {
		s.removeLeftover(filepath.Join(dir, fmt.Sprintf(".fjolka-%d-%s", runID, name)))
	}
}

// removeLeftover removes p if it is a regular file inside the library.
func (s *Service) removeLeftover(p string) {
	if _, err := s.regularFile(p); err != nil {
		return
	}
	if err := s.disk.Remove(p); err != nil {
		s.log.Warn("library cleanup: could not remove a temporary file", "file", s.relOf(p), "err", err)
		return
	}
	s.log.Info("library cleanup: removed a temporary file of an interrupted run", "file", s.relOf(p))
}
