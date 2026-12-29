// The automatic removal of singles and EPs after an import, and their restore.
//
// An import puts its album folder into singles_queue; RunSingles works it off.
// Each single or EP it removes is a run of its own (kind "auto"), so that it can be
// restored by itself and doesn't get in the way of undoing the admin's runs.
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
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
)

const (
	runAuto = "auto"
	// maxTypeLookups bounds the MusicBrainz lookups of one queue entry.
	maxTypeLookups = 25
	// maxTries gives up on an entry that keeps failing, as does its age.
	maxTries = 20
)

// RemovedSingle is a single (or EP) that was removed automatically and can be restored.
type RemovedSingle struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	// AlbumID is 0 when the album is gone.
	AlbumID   int64     `json:"albumId"`
	Tracks    int       `json:"tracks"`
	RemovedAt time.Time `json:"removedAt"`
}

// Singles is the state of the automatic removal, of singles or of EPs.
type Singles struct {
	Auto    bool            `json:"auto"`
	Removed []RemovedSingle `json:"removed"`
}

// auto reports whether releases of a kind are removed after imports.
func (s *Service) auto(ctx context.Context, k coveredKind) (bool, error) {
	if s.settings == nil {
		return false, nil
	}
	v, err := s.settings.Get(ctx, k.setting, k.fallback)
	return v == "1", err
}

// SetAutoSingles switches the removal of singles after imports on or off.
func (s *Service) SetAutoSingles(ctx context.Context, on bool) error {
	return s.setAuto(ctx, singleKind, on)
}

// SetAutoEPs switches the removal of EPs after imports on or off.
func (s *Service) SetAutoEPs(ctx context.Context, on bool) error {
	return s.setAuto(ctx, epKind, on)
}

func (s *Service) setAuto(ctx context.Context, k coveredKind, on bool) error {
	if s.settings == nil {
		return ErrBadRequest
	}
	v := "0"
	if on {
		v = "1"
	}
	return s.settings.Set(ctx, k.setting, v)
}

// Singles lists the removed singles that can still be restored, newest first.
func (s *Service) Singles(ctx context.Context) (Singles, error) {
	return s.removedList(ctx, singleKind)
}

// EPs lists the removed EPs that can still be restored, newest first.
func (s *Service) EPs(ctx context.Context) (Singles, error) {
	return s.removedList(ctx, epKind)
}

func (s *Service) removedList(ctx context.Context, k coveredKind) (Singles, error) {
	out := Singles{Removed: []RemovedSingle{}}
	var err error
	if out.Auto, err = s.auto(ctx, k); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, coalesce(r.summary->>'title', ''), coalesce(r.summary->>'artist', ''), coalesce(r.summary->>'album', ''),
		       coalesce((SELECT a.id FROM albums a WHERE a.id = (r.summary->>'albumId')::bigint), 0),
		       coalesce((r.summary->>'tracks')::int, 0), coalesce(r.finished_at, r.started_at)
		  FROM cleanup_runs r
		 WHERE r.kind = $1 AND r.category = $2 AND r.status = 'done' AND EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = r.id)
		 ORDER BY r.id DESC LIMIT 100`, runAuto, k.category)
	if err != nil {
		return out, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RemovedSingle])
	if len(list) > 0 {
		out.Removed = list
	}
	return out, err
}

// RestoreSingle brings back one automatically removed single. It returns when
// the restore has started.
func (s *Service) RestoreSingle(ctx context.Context, runID int64) error {
	return s.restore(ctx, singleKind, runID)
}

// RestoreEP brings back one automatically removed EP, like RestoreSingle.
func (s *Service) RestoreEP(ctx context.Context, runID int64) error {
	return s.restore(ctx, epKind, runID)
}

func (s *Service) restore(ctx context.Context, k coveredKind, runID int64) error {
	if err := s.writable(); err != nil {
		return err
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
	// "restoring" says, also after a restart, that an admin wants it back.
	tag, err := s.pool.Exec(ctx, `
		UPDATE cleanup_runs r SET status = 'running', done = 0, failed = 0, summary = summary || '{"restoring": true}'
		 WHERE r.id = $1 AND r.kind = $2 AND r.category = $3 AND r.status = 'done' AND EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = r.id)`,
		runID, runAuto, k.category)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNothingToDo
	}
	if err != nil {
		release()
		s.end()
		return err
	}
	go func() {
		defer s.end()
		s.undoRun(runID, k.category, release)
	}()
	return nil
}

// recoverSingles takes back what a server that died in the middle of an
// automatic removal (or restore) had done, after recoverRenames has settled the
// file that was on its way. Albums an admin deleted work the same way: a
// deletion is taken back, a restore finished.
func (s *Service) recoverSingles(ctx context.Context) error {
	// Without the library the files can't be moved; the next start tries again.
	if s.writable() != nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM cleanup_runs WHERE kind IN ($1, $2) AND status = 'running' ORDER BY id DESC`, runAuto, runDelete)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.dropSettled(ctx, id); err != nil {
			return err
		}
		r := &runner{s: s, runID: id, coverDirs: map[string]bool{}, inUse: map[string]bool{}}
		r.rollback(ctx, 0)
		if !r.stuck {
			if _, err := s.pool.Exec(ctx, forgetRemovedEPs, id); err != nil {
				return err
			}
		}
		if _, err := s.pool.Exec(ctx, endedRun, id); err != nil {
			return err
		}
	}
	return nil
}

// dropSettled removes the undo steps of files that are back already.
func (s *Service) dropSettled(ctx context.Context, runID int64) error {
	rows, err := s.pool.Query(ctx, `SELECT id, old_path, new_path FROM cleanup_undo WHERE run_id = $1 AND op IN ('trash', 'rename')`, runID)
	if err != nil {
		return err
	}
	type step struct {
		ID       int64
		Old, New string
	}
	steps, err := pgx.CollectRows(rows, pgx.RowToStructByPos[step])
	if err != nil {
		return err
	}
	var settled []int64
	for _, st := range steps {
		old, err1 := s.absOf(st.Old)
		now, err2 := s.absOf(st.New)
		if err1 != nil || err2 != nil {
			continue
		}
		if _, err := s.disk.Lstat(now); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if _, err := s.regularFile(old); err == nil {
			settled = append(settled, st.ID)
		}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM cleanup_undo WHERE id = ANY($1)`, settled)
	return err
}

// --- queue ------------------------------------------------------------------

// AlbumArrived notes that an import filled the folder dir. It returns quickly;
// RunSingles does the work.
func (s *Service) AlbumArrived(ctx context.Context, dir string) {
	if !s.Enabled() || dir == "" {
		return
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO singles_queue (dir) VALUES ($1)`, dir); err != nil {
		s.log.Warn("library cleanup: could not queue an album for the singles check", "err", err)
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// RunSingles works off the queue of arrived albums until ctx ends.
func (s *Service) RunSingles(ctx context.Context) {
	wait := func(wake <-chan struct{}, d time.Duration) {
		var timer <-chan time.Time
		if d > 0 {
			timer = time.After(d)
		}
		select {
		case <-ctx.Done():
		case <-wake:
		case <-timer:
		}
	}
	for ctx.Err() == nil {
		var id int64
		var dir string
		_, err := s.pool.Exec(ctx, `DELETE FROM singles_queue WHERE tries >= $1 OR added_at < now() - interval '7 days'`, maxTries)
		if err == nil {
			err = s.pool.QueryRow(ctx, `SELECT id, dir FROM singles_queue ORDER BY tries, id LIMIT 1`).Scan(&id, &dir)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			wait(s.wake, 0)
			continue
		}
		if err == nil {
			err = s.arrived(ctx, dir)
		}
		if ctx.Err() != nil {
			return
		}
		switch {
		case err == nil:
			if _, err := s.pool.Exec(ctx, `DELETE FROM singles_queue WHERE id = $1`, id); err != nil {
				s.log.Warn("library cleanup: singles queue", "err", err)
				wait(nil, s.singlesRetry)
			}
		case errors.Is(err, ErrBusy), errors.Is(err, ErrScanRunning):
			wait(nil, s.singlesRetry)
		default:
			s.log.Warn("library cleanup: singles check failed, it is tried again", "err", err)
			_, _ = s.pool.Exec(ctx, `UPDATE singles_queue SET tries = tries + 1 WHERE id = $1`, id)
			wait(nil, s.singlesRetry)
		}
	}
}

// arrived removes the singles and EPs that the albums below dir cover, and
// these albums themselves where they are covered already, as far as the removal
// of their kind is on. Nothing else is touched.
func (s *Service) arrived(ctx context.Context, dir string) error {
	var kinds []coveredKind
	for _, k := range coveredKinds {
		on, err := s.auto(ctx, k)
		if err != nil {
			return err
		}
		if on {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	dir = filepath.Clean(dir)
	if dir == s.root || !importer.Under(s.root, dir) {
		return nil
	}
	if err := s.writable(); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT album_id FROM tracks WHERE starts_with(path, $1)`, dir+string(filepath.Separator))
	if err != nil {
		return err
	}
	arriving, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	if len(arriving) == 0 {
		if _, err := os.Stat(dir); err == nil && hasAudioBelow(dir) {
			return fmt.Errorf("the library has not read %s yet", s.relOf(dir))
		}
		return nil
	}
	artists, mbids := []int64{}, []string{}
	err = s.pool.QueryRow(ctx, `
		SELECT coalesce(array_agg(DISTINCT al.artist_id), '{}'), coalesce(array_agg(DISTINCT ar.mbid::text) FILTER (WHERE ar.mbid IS NOT NULL), '{}')
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id WHERE al.id = ANY($1)`, arriving).Scan(&artists, &mbids)
	if err != nil {
		return err
	}
	if err := s.arrivedTypes(ctx, kinds, arriving, artists, mbids); err != nil {
		return err
	}
	for _, k := range kinds {
		if err := s.arrivedKind(ctx, k, arriving, artists, mbids); err != nil {
			return err
		}
	}
	return nil
}

// arrivedKind removes the releases of one kind that the arrived albums concern.
func (s *Service) arrivedKind(ctx context.Context, k coveredKind, arriving, artists []int64, mbids []string) error {
	matches, err := s.findSingles(ctx, k, singleFilter{artists: artists, mbids: mbids}, false)
	if err != nil {
		return err
	}
	// What admins decided: ignored in the plan, or restored before.
	kept := `
		SELECT coalesce(detail->>'albumId', '') FROM cleanup_items
		 WHERE scan_id = (SELECT max(id) FROM cleanup_scans) AND category = $1 AND status = 'ignored'
		UNION ALL
		SELECT coalesce(summary->>'singleGroup', '') FROM cleanup_runs WHERE kind = $2 AND category = $1 AND (status = 'undone' OR summary ? 'restoring')`
	// An EP somebody asked for stays; removing it would undo what loading it did.
	// The sources are those of package acquisition, which imports this one.
	if k.category == epKind.category {
		kept += `
		UNION ALL
		SELECT release_group_mbid::text FROM wanted_albums WHERE source IN ('request', 'playlist')`
	}
	rows, err := s.pool.Query(ctx, kept, k.category, runAuto)
	if err != nil {
		return err
	}
	keep, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, m := range matches {
		concerned := slices.Contains(arriving, m.single.id) ||
			slices.ContainsFunc(m.pairs, func(p songPair) bool { return slices.Contains(arriving, p.album.id) })
		if !concerned || slices.Contains(keep, itoa(m.single.id)) || slices.Contains(keep, m.single.group) {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.removeAuto(ctx, k, m.single.id); err != nil {
			return err
		}
	}
	return nil
}

// arrivedTypes looks up the release group types the decision needs and the
// catalog does not have: of the arrived albums, and of the albums of their
// artists that are small enough to be one of the kinds. What stays unknown stays.
func (s *Service) arrivedTypes(ctx context.Context, kinds []coveredKind, arriving, artists []int64, mbids []string) error {
	if s.origDate == nil {
		return nil
	}
	first, err := s.unknownGroups(ctx, `al.id = ANY($1)`, arriving)
	if err != nil {
		return err
	}
	sizes := make([]string, len(kinds))
	for i, k := range kinds {
		sizes[i] = k.guessed()
	}
	rest, err := s.unknownGroups(ctx, `(`+strings.Join(sizes, " OR ")+`) AND (al.artist_id = ANY($1) OR al.artist_id IN (SELECT id FROM artists WHERE mbid = ANY($2::uuid[])))`,
		artists, mbids)
	if err != nil {
		return err
	}
	var groups []string
	for _, g := range append(first, rest...) {
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	for _, g := range groups[:min(len(groups), maxTypeLookups)] {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The lookup of the date caches the whole release group, type included.
		s.origDate(ctx, g, false)
	}
	return nil
}

// removeAuto removes one single or EP as a run of its own. A removal that fails is
// rolled back and recorded; only what keeps it from starting is an error.
func (s *Service) removeAuto(ctx context.Context, k coveredKind, albumID int64) error {
	if err := s.begin("apply"); err != nil {
		return err
	}
	defer s.end()
	release := func() {}
	if s.hold != nil {
		rel, err := s.hold()
		if err != nil {
			return ErrScanRunning
		}
		release = rel
	}
	defer func() { release() }()
	// The rule once more, now that nothing else moves files.
	matches, err := s.findSingles(ctx, k, singleFilter{ids: []int64{albumID}}, false)
	if err != nil || len(matches) == 0 {
		return err
	}
	m := matches[0]
	summary, _ := json.Marshal(map[string]any{
		k.category: 1, "title": m.single.title, "artist": m.single.artist, "album": m.pairs[0].album.title, "albumId": m.pairs[0].album.id,
		"tracks": len(m.pairs), "singleGroup": m.single.group,
	})
	fin := context.WithoutCancel(ctx)
	var runID int64
	if err := s.pool.QueryRow(fin, `INSERT INTO cleanup_runs (kind, category, total, summary) VALUES ($1, $2, $3, $4) RETURNING id`,
		runAuto, k.category, len(m.pairs), summary).Scan(&runID); err != nil {
		return err
	}
	r := &runner{s: s, runID: runID, category: k.category, moved: map[string]map[string]bool{}, coverDirs: map[string]bool{}, inUse: map[string]bool{}}
	s.lists.start()
	status, done, nfailed := "done", len(m.pairs), 0
	if err := r.removeSingle(fin, 0, m); err != nil {
		status, done, nfailed = "failed", 0, 1
		s.log.Warn("library cleanup: a release stays, removing it failed", "type", k.primary, "release", strings.TrimSpace(m.single.artist+" - "+m.single.title), "err", err)
	} else {
		s.log.Info("library cleanup: removed a release that is on an album", "type", k.primary, "artist", m.single.artist, "release", m.single.title, "album", m.pairs[0].album.title)
	}
	s.lists.stop()
	s.finalExec(fin, `UPDATE cleanup_runs SET status = $2, done = $3, failed = $4, finished_at = now() WHERE id = $1`, runID, status, done, nfailed)
	release()
	release = func() {}
	if s.scan != nil && status == "done" {
		for d := range r.coverDirs {
			if err := s.scan(fin, d, true); err != nil {
				s.log.Warn("library cleanup: scan of a folder failed, the next scan will find it", "err", err)
			}
		}
	}
	return nil
}
