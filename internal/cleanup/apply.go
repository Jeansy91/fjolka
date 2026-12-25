package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/importer"
)

// outcome is what happened to one item.
type outcome struct {
	status string // applied, skipped or failed
	msg    string
}

func applied() outcome             { return outcome{status: StatusApplied} }
func skipped(why string) outcome   { return outcome{StatusSkipped, why} }
func failed(err error) outcome     { return outcome{StatusFailed, asError(err)} }
func failedMsg(msg string) outcome { return outcome{StatusFailed, msg} }

// unusable is the outcome when the file of an item can't be worked on. One that
// is gone leaves nothing to do: the item is skipped, not failed.
func unusable(err error) outcome {
	if errors.Is(err, os.ErrNotExist) {
		return skipped("missing")
	}
	return failed(err)
}

// runner carries one run.
type runner struct {
	s        *Service
	runID    int64
	cfg      Config
	category string
	// moved maps the folder files left it to the folders they went to.
	moved map[string]map[string]bool
	// coverDirs are folders whose covers or disc numbers changed and need a rescan.
	coverDirs map[string]bool
	// claimed are folders, in lower case, whose spelling this run has settled.
	claimed map[string]bool
	moves   int
	// lyricsLeft counts lyrics files that stayed behind: their target is taken.
	lyricsLeft int
	// res is set when the run settles duplicates.
	res *resolving
	// inUse are folders, in lower case, that could not be renamed in this run.
	inUse map[string]bool
	// came maps a folder files were renamed into to the folders they left.
	came map[string]map[string]bool
}

// Apply applies the items of a category: the ids, or all that are pending (or
// failed before) when ids is empty. It returns when the run has started; the
// run goes on in the background and is reported by Status.
func (s *Service) Apply(ctx context.Context, category string, ids []int64) (int64, error) {
	if !validCategory(category) || len(ids) > 20000 {
		return 0, ErrBadRequest
	}
	return s.start(ctx, category, ids, nil)
}

// start launches a run over items; res settles duplicates, nil applies.
func (s *Service) start(ctx context.Context, category string, ids []int64, res *resolving) (int64, error) {
	if err := s.writable(); err != nil {
		return 0, err
	}
	if ids == nil {
		ids = []int64{}
	}
	cfg, err := s.cfg(ctx)
	if err != nil {
		return 0, err
	}
	if err := s.begin("apply"); err != nil {
		return 0, err
	}
	release := func() {}
	if s.hold != nil {
		rel, err := s.hold()
		if err != nil {
			s.end()
			return 0, ErrScanRunning
		}
		release = rel
	}
	fail := func(err error) (int64, error) {
		release()
		s.end()
		return 0, err
	}
	var scanID int64
	var total int
	err = s.pool.QueryRow(ctx, `
		SELECT coalesce(max(id), 0), (SELECT count(*) FROM cleanup_items i WHERE i.scan_id = (SELECT max(id) FROM cleanup_scans) AND i.category = $1
		                               AND i.status IN ('pending', 'failed') AND (cardinality($2::bigint[]) = 0 AND NOT `+isDuplicate+` OR i.id = ANY($2)))
		  FROM cleanup_scans`, category, ids).Scan(&scanID, &total)
	if err != nil {
		return fail(err)
	}
	if scanID == 0 {
		return fail(ErrNoScan)
	}
	if total == 0 {
		return fail(ErrNothingToDo)
	}
	var runID int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO cleanup_runs (scan_id, category, total) VALUES ($1, $2, $3) RETURNING id`, scanID, category, total).Scan(&runID); err != nil {
		return fail(err)
	}
	jctx, cancel := context.WithCancel(s.baseCtx)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	r := &runner{s: s, runID: runID, cfg: cfg, category: category, moved: map[string]map[string]bool{}, coverDirs: map[string]bool{}, claimed: map[string]bool{}, res: res, came: map[string]map[string]bool{}, inUse: map[string]bool{}}
	go func() {
		defer s.end()
		defer cancel()
		r.run(jctx, scanID, ids, release)
	}()
	return runID, nil
}

type pendingItem struct {
	id      int64
	trackID int64
	path    string
	detail  []byte
}

func (r *runner) run(ctx context.Context, scanID int64, ids []int64, release func()) {
	s := r.s
	fin := context.WithoutCancel(s.baseCtx)
	counts := map[string]int{}
	done, nfailed := 0, 0
	var waits []pendingItem // blocked renames, tried again after the others
	s.lists.start()
	setItem := func(it pendingItem, out outcome) {
		// A duplicate the run did not dare to settle stays one.
		if out.status == StatusSkipped && (out.msg == openDifferentLength || out.msg == openUnreadable) {
			out.status = StatusPending
		}
		_, _ = s.pool.Exec(fin, `UPDATE cleanup_items SET status = $2, error = $3, run_id = $4 WHERE id = $1`, it.id, out.status, out.msg, r.runID)
	}
	process := func(it pendingItem) {
		var out outcome
		if ctx.Err() != nil {
			out = skipped("stopped")
		} else {
			out = r.apply(ctx, it)
		}
		counts[out.status]++
		if out.status == StatusFailed {
			nfailed++
		}
		done++
		if r.category == CatRename && r.res == nil && blocked(out) {
			waits = append(waits, it)
		}
		setItem(it, out)
		if done%5 == 0 {
			_, _ = s.pool.Exec(fin, `UPDATE cleanup_runs SET done = $2, failed = $3 WHERE id = $1`, r.runID, done, nfailed)
		}
	}
	q := `SELECT id, coalesce(track_id, 0), path, detail FROM cleanup_items
	       WHERE scan_id = $1 AND category = $2 AND status IN ('pending', 'failed') AND (cardinality($3::bigint[]) = 0 AND NOT ` + isDuplicate + ` OR id = ANY($3)) AND id > $4
	       ORDER BY id LIMIT 100`
	var all []pendingItem
	var last int64
	for ctx.Err() == nil {
		rows, err := s.pool.Query(ctx, q, scanID, r.category, ids, last)
		if err != nil {
			s.log.Error("library cleanup: list items", "err", err)
			break
		}
		var batch []pendingItem
		for rows.Next() {
			var it pendingItem
			if err := rows.Scan(&it.id, &it.trackID, &it.path, &it.detail); err != nil {
				break
			}
			batch = append(batch, it)
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		last = batch[len(batch)-1].id
		if r.category == CatFolders {
			all = append(all, batch...) // deepest first, below
			continue
		}
		for _, it := range batch {
			process(it)
		}
	}
	if r.category == CatFolders {
		sort.SliceStable(all, func(i, j int) bool { return len(all[i].path) > len(all[j].path) })
		for _, it := range all {
			process(it)
		}
	}
	r.unblock(ctx, waits, func(it pendingItem, out outcome) {
		counts[StatusFailed]--
		nfailed--
		counts[out.status]++
		if out.status == StatusFailed {
			nfailed++
		}
		setItem(it, out)
	})
	// What stayed blocked is a duplicate for the admin to settle.
	for _, it := range waits {
		var kind string
		if s.pool.QueryRow(fin, `SELECT error FROM cleanup_items WHERE id = $1 AND status = 'failed' AND error IN ('exists', 'other_format')`, it.id).Scan(&kind) == nil {
			s.markConflict(fin, it.id, kind)
		}
	}
	r.finishMoves(fin)
	s.lists.stop()
	release()
	r.scanAfter(fin)
	trashed, differentLength := 0, 0
	if r.res != nil {
		trashed, differentLength = r.res.trashed, r.res.differentLength
	}
	singles := 0
	if r.category == CatSingles {
		singles = counts[StatusApplied]
	}
	summary, _ := json.Marshal(map[string]any{"singles": singles, "applied": counts[StatusApplied], "skipped": counts[StatusSkipped], "failed": counts[StatusFailed], "movedFiles": r.moves, "lyricsLeft": r.lyricsLeft,
		"trashed": trashed, "differentLength": differentLength})
	status := "done"
	if ctx.Err() != nil {
		status = "failed"
	}
	s.finalExec(fin, `UPDATE cleanup_runs SET status = $2, done = $3, failed = $4, summary = $5, finished_at = now() WHERE id = $1`, r.runID, status, done, nfailed, summary)
}

// maxScanDirs is how many folders a run that settled duplicates scans one by
// one; above it the whole library is scanned.
const maxScanDirs = 50

// scanAfter lets the library scanner see what the run changed: covers and disc
// numbers that appeared are read again. Renamed files were remapped in the
// database and need no re-reading, but a run of renames ends with a scan of the
// library. That takes minutes on a large one, so a run that settled duplicates
// scans only the folders it touched.
func (r *runner) scanAfter(ctx context.Context) {
	s := r.s
	if s.scan == nil {
		return
	}
	full := r.category == CatRename
	dirs := map[string]bool{} // folder -> read unchanged files again
	for d := range r.coverDirs {
		dirs[d] = true
	}
	if r.res != nil {
		if touched, ok := r.touched(ctx); ok {
			dirs, full = touched, false
		}
	}
	for d, reread := range dirs {
		if err := s.scan(ctx, d, reread); err != nil {
			s.log.Warn("library cleanup: scan of a folder failed, the next scan will find it", "err", err)
		}
	}
	if full {
		if err := s.scan(ctx, s.root, false); err != nil {
			s.log.Warn("library cleanup: scan after renaming failed, the next scan will do it", "err", err)
		}
	}
}

// touched are the folders that the discarded and the kept files lay in, before
// and after a move, none inside another, each with whether its files are read
// again. ok is false when the whole library is to be scanned: there are too
// many folders, or a file lay directly in the library folder.
func (r *runner) touched(ctx context.Context) (map[string]bool, bool) {
	s := r.s
	all := map[string]bool{}
	for d := range r.coverDirs {
		all[d] = true
	}
	// Only the folders of covers are read again.
	add := func(dir string) { all[dir] = r.coverDirs[dir] }
	for src, dsts := range r.moved {
		add(src)
		for d := range dsts {
			add(d)
		}
	}
	if _, root := all[s.root]; root || len(all) > maxScanDirs {
		return nil, false
	}
	exists := func(dir string) bool {
		_, err := os.Stat(dir)
		return !errors.Is(err, os.ErrNotExist)
	}
	there := map[string]bool{}
	for d, reread := range all {
		d = s.realPath(d) // the scanner takes the spelling it is given
		if !exists(d) {
			// The scanner can't look at a folder that is gone. Tracks left below
			// it are dropped by a scan of the nearest folder that is still there.
			var left bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE starts_with(path, $1))`, d+string(filepath.Separator)).Scan(&left); err != nil {
				s.log.Warn("library cleanup: could not look up the tracks of a folder", "err", err)
				return nil, false
			}
			if !left {
				continue
			}
			for d != s.root && !exists(d) {
				d = filepath.Dir(d)
			}
			if d == s.root {
				continue // not worth a scan of everything: the next one does it
			}
		}
		there[d] = there[d] || reread
	}
	// A scan of a folder covers the folders in it.
	paths := make([]string, 0, len(there))
	for d := range there {
		paths = append(paths, d)
	}
	sort.Strings(paths) // a folder comes before what is in it
	out := map[string]bool{}
next:
	for _, d := range paths {
		for up := d; up != s.root && up != filepath.Dir(up); up = filepath.Dir(up) {
			if _, ok := out[up]; ok {
				out[up] = out[up] || there[d]
				continue next
			}
		}
		out[d] = there[d]
	}
	return out, true
}

// finalPauses are the waits between the tries of the last write of a run; a
// database that restarts needs about half a minute.
var finalPauses = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// finalExec is the write that says a run has ended. Losing it would leave the
// run "running", so it is tried a few times.
func (s *Service) finalExec(ctx context.Context, sql string, args ...any) {
	s.trash.changes.Add(1) // the files are moved; who sees the run ended counts anew
	_, err := s.pool.Exec(ctx, sql, args...)
	for i := 0; err != nil && i < len(finalPauses) && s.baseCtx.Err() == nil; i++ {
		time.Sleep(finalPauses[i])
		_, err = s.pool.Exec(ctx, sql, args...)
	}
	if err != nil {
		s.log.Error("library cleanup: could not store the end of the run", "err", err)
	}
}

// apply carries out one item.
func (r *runner) apply(ctx context.Context, it pendingItem) outcome {
	switch r.category {
	case CatRename:
		if r.res != nil {
			return r.resolve(ctx, it)
		}
		return r.rename(ctx, it)
	case CatSingles:
		return r.single(ctx, it)
	case CatFill:
		return r.fill(ctx, it)
	case CatTags, CatContainers:
		return r.rewrite(ctx, it)
	case CatLyrics:
		return r.extractLyrics(ctx, it)
	case CatCover:
		return r.cover(ctx, it)
	case CatOrphans:
		return r.orphan(ctx, it)
	case CatFolders:
		return r.folder(ctx, it)
	}
	return failedMsg("unknown category")
}

// record writes one step of the undo log.
func (r *runner) record(itemID int64, op, oldPath, newPath string, data any) {
	b, _ := json.Marshal(data)
	if data == nil {
		b = []byte("{}")
	}
	if _, err := r.s.pool.Exec(context.WithoutCancel(r.s.baseCtx), `INSERT INTO cleanup_undo (run_id, item_id, op, old_path, new_path, data) VALUES ($1, $2, $3, $4, $5, $6)`,
		r.runID, itemID, op, oldPath, newPath, b); err != nil {
		r.s.log.Error("library cleanup: could not write the undo log", "err", err)
	}
}

// trackPath is the file of a track as the database knows it now.
func (r *runner) trackPath(ctx context.Context, id int64) (string, error) {
	var p string
	if err := r.s.pool.QueryRow(ctx, `SELECT path FROM tracks WHERE id = $1`, id).Scan(&p); err != nil {
		return "", fmt.Errorf("the track is gone: %w", os.ErrNotExist)
	}
	return filepath.Clean(p), nil
}

// --- renames ---------------------------------------------------------------

func (r *runner) rename(ctx context.Context, it pendingItem) outcome {
	s := r.s
	var d struct{ From, To string }
	if json.Unmarshal(it.detail, &d) != nil {
		return failedMsg("bad item")
	}
	cur, err := r.trackPath(ctx, it.trackID)
	if err != nil {
		return skipped("track_gone")
	}
	to, err := s.absOf(d.To)
	if err != nil {
		return failed(err)
	}
	// A path stored in another case than the disk has takes the disk's.
	if spelled := s.realPath(cur); spelled != cur {
		if err := s.remapPath(ctx, cur, spelled, it.trackID); err != nil {
			return failed(err)
		}
		cur = spelled
	}
	// The plan may spell a folder as it was before this run changed its case.
	want, err := s.absOf(d.From)
	changed := err != nil || !s.sameEntry(want, cur)
	if cur == to {
		if !changed && want != cur {
			return applied()
		}
		return skipped("already_there")
	}
	if changed {
		return skipped("changed")
	}
	if _, err := s.regularFile(cur); err != nil {
		return unusable(err)
	}
	before := cur
	to, err = r.alignDirs(ctx, it.id, to)
	if err != nil {
		return failed(err)
	}
	if cur, err = r.trackPath(ctx, it.trackID); err != nil {
		return skipped("track_gone")
	}
	if cur == to {
		// Settled by the change of a folder.
		if cur != before || cur != want {
			return applied()
		}
		return skipped("already_there")
	}
	if other := s.otherFormat(cur, to); other != "" && !r.cameFrom(other, filepath.Dir(cur)) {
		return failed(errOtherFormat)
	}
	if err := r.move(ctx, it, cur, to); err != nil {
		return failed(err)
	}
	return applied()
}

// cameFrom reports whether this run renamed a file out of dir into the folder
// of p: then the two lay together before, and no rename mixes them.
func (r *runner) cameFrom(p, dir string) bool { return r.came[filepath.Dir(p)][dir] }

// move renames the audio file of an item, with its lyrics files, and logs it.
func (r *runner) move(ctx context.Context, it pendingItem, cur, to string) error {
	s := r.s
	// Stored first, so a server that dies on the way brings the lyrics along.
	done, err := s.intend(ctx, cur, "", to, false)
	if err != nil {
		return err
	}
	lyrics := s.lyricsOf(cur)
	dbFailed := false
	err = s.relocate(ctx, cur, to, func() error {
		err := s.remapPath(ctx, cur, to, it.trackID)
		dbFailed = err != nil
		return err
	})
	if err != nil {
		// After a database error the next start checks what the database says.
		if !dbFailed {
			done()
		}
		return err
	}
	r.record(it.id, "rename", s.relOf(cur), s.relOf(to), nil)
	moved, left := s.moveLyrics(ctx, lyrics, to)
	for _, m := range moved {
		r.record(it.id, "rename", s.relOf(m[0]), s.relOf(m[1]), nil)
		r.moves++
	}
	r.lyricsLeft += left
	done()
	dst := r.moved[filepath.Dir(cur)]
	if dst == nil {
		dst = map[string]bool{}
		r.moved[filepath.Dir(cur)] = dst
	}
	dst[filepath.Dir(to)] = true
	if r.came[filepath.Dir(to)] == nil {
		r.came[filepath.Dir(to)] = map[string]bool{}
	}
	r.came[filepath.Dir(to)][filepath.Dir(cur)] = true
	return nil
}

// remapPath points the database at the new place of a file, so plays, likes
// and playlists stay with the track instead of a rescan making a new one.
func (s *Service) remapPath(ctx context.Context, from, to string, trackID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if trackID > 0 {
		if _, err := tx.Exec(ctx, `UPDATE tracks SET path = $2 WHERE id = $1 AND path = $3`, trackID, to, from); err != nil {
			return err
		}
	}
	for _, q := range []string{`UPDATE tracks SET cover_path = $2 WHERE cover_path = $1`, `UPDATE albums SET cover_path = $2 WHERE cover_path = $1`} {
		if _, err := tx.Exec(ctx, q, from, to); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// finishMoves lets the other files of a folder follow its audio files (cover
// image, booklet, ...) when every audio file left it for one new folder, and
// removes the folders that are empty afterwards.
func (r *runner) finishMoves(ctx context.Context) {
	s := r.s
	for src, dsts := range r.moved {
		if len(dsts) != 1 {
			continue
		}
		var dst string
		for d := range dsts {
			dst = d
		}
		if dst == src || s.sameFile(src, dst) || importer.HasAudioIn(src) {
			continue
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			continue
		}
		for _, e := range entries {
			// An artist.nfo belongs to the artist, not to an album: see below.
			if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") || artistfiles.IsNFO(e.Name()) {
				continue
			}
			from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
			if err := s.moveInto(from, to); err != nil {
				continue // a file of that name is there already: it stays
			}
			_ = s.remapPath(ctx, from, to, 0)
			r.record(0, "rename", s.relOf(from), s.relOf(to), nil)
			r.moves++
		}
		s.removeEmptyParents(src)
	}
	r.moveArtistFiles(ctx)
	// Folders that the moves emptied.
	for src := range r.moved {
		s.removeEmptyParents(src)
	}
}

// moveArtistFiles takes artist.nfo and the artist images along when a whole
// artist folder was renamed: the albums left the old folder one by one for one
// new folder, and nothing to play stayed behind.
func (r *runner) moveArtistFiles(ctx context.Context) {
	s := r.s
	albumOf := func(dir string) string {
		if artistfiles.IsDiscFolder(filepath.Base(dir)) {
			return filepath.Dir(dir)
		}
		return dir
	}
	moves := map[string]map[string]bool{} // old artist folder -> new ones
	for src, dsts := range r.moved {
		// Tracks that lay in the artist folder itself.
		flat := hasNFO(src)
		for dst := range dsts {
			old, to := filepath.Dir(albumOf(src)), filepath.Dir(albumOf(dst))
			if flat {
				old = src
				if to == s.root {
					to = albumOf(dst)
				}
			}
			if moves[old] == nil {
				moves[old] = map[string]bool{}
			}
			moves[old][to] = true
		}
	}
	for old, news := range moves {
		if len(news) != 1 || old == s.root || !importer.Under(s.root, old) {
			continue
		}
		var to string
		for d := range news {
			to = d
		}
		if to == old || to == s.root || s.sameFile(old, to) || hasAudioBelow(old) {
			continue
		}
		entries, err := os.ReadDir(old)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.Type().IsRegular() || !artistfiles.IsArtistFile(e.Name()) || (artistfiles.IsNFO(e.Name()) && hasNFO(to)) {
				continue
			}
			from, dst := filepath.Join(old, e.Name()), filepath.Join(to, e.Name())
			if err := s.moveInto(from, dst); err != nil {
				continue // a file of that name is there already: it stays
			}
			_ = s.remapPath(ctx, from, dst, 0)
			r.record(0, "rename", s.relOf(from), s.relOf(dst), nil)
			r.moves++
		}
		s.removeEmptyParents(old)
	}
}

// hasNFO reports whether dir holds an artist.nfo, in any case of letters.
func hasNFO(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return artistfiles.IsNFO(e.Name()) })
}

// hasAudioBelow reports whether dir or a folder in it holds audio, or could
// not be looked through.
func hasAudioBelow(dir string) bool {
	found := false
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !strings.HasPrefix(d.Name(), ".") && importer.IsAudio(d.Name()) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found || err != nil
}

// --- tags and containers ------------------------------------------------

var errVerify = errors.New("the rewritten file did not pass the check, it was left as it was")

func isLyricsKey(k string) bool {
	k = strings.ToUpper(k)
	for _, p := range []string{"LYRICS", "UNSYNCEDLYRICS", "SYNCEDLYRICS", "USLT", "SYLT"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

func (r *runner) rewrite(ctx context.Context, it pendingItem) outcome {
	s := r.s
	cur, err := r.trackPath(ctx, it.trackID)
	if err != nil {
		return skipped("track_gone")
	}
	if _, err := s.regularFile(cur); err != nil {
		return unusable(err)
	}
	pol := importer.TagPolicy{KeepAliases: true}
	if r.category == CatTags {
		pol = r.cfg.Policy
	}
	tags, err := taglib.ReadTags(cur)
	if err != nil {
		return failed(err)
	}
	change := importer.PlanCleanup(tags, pol)
	rep, err := importer.InspectTags(cur)
	if err != nil {
		return failed(err)
	}
	if len(change.Removed) == 0 && rep.Clean() {
		return skipped("nothing_to_do")
	}
	// Lyrics go into a .lrc file before the tags that hold them are removed.
	var lrc string
	if slices.ContainsFunc(change.Removed, isLyricsKey) {
		lrc, err = importer.ExtractLyrics(tags, cur, r.runID)
		if err != nil {
			return failedMsg("could not save the lyrics as a file: " + err.Error())
		}
		if lrc != "" {
			r.record(it.id, "lyrics_file", "", s.relOf(lrc), nil)
		}
	}
	removed := map[string][]string{}
	for _, k := range change.Removed {
		for have, v := range tags {
			if strings.EqualFold(have, k) {
				removed[have] = v
			}
		}
	}
	added := addedTags(tags, change)
	if err := r.rewriteFile(ctx, cur, change.Result); err != nil {
		if lrc != "" {
			// The tags stay as they were, so the extra file is not needed.
			_ = os.Remove(lrc)
			r.dropLastRecord(it.id, "lyrics_file")
		}
		return failed(err)
	}
	if lrc != "" {
		// The finding "lyrics only in the tag" is settled by this as well.
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `
			UPDATE cleanup_items SET status = 'skipped', error = 'with_tags', run_id = $2
			 WHERE scan_id = (SELECT max(id) FROM cleanup_scans) AND category = 'lyrics' AND track_id = $1 AND status IN ('pending', 'failed')`, it.trackID, r.runID)
	}
	r.recordTags(it.id, cur, removed, added)
	return applied()
}

// recordTags writes the undo step of a tag change and remembers folders whose
// disc numbers the scanner has to read again.
func (r *runner) recordTags(itemID int64, path string, removed, added map[string][]string) {
	if len(removed) == 0 && len(added) == 0 { // doubled containers and repeated values can't be put back
		return
	}
	data := map[string]any{"removed": removed}
	if len(added) > 0 {
		data["added"] = added
	}
	if _, ok := added[taglib.DiscNumber]; ok {
		r.coverDirs[filepath.Dir(path)] = true
	}
	rel := r.s.relOf(path)
	r.record(itemID, "tags", rel, rel, data)
}

// fill adds the tags that are missing and known. It plans from the file as it
// is now; nothing is overwritten.
func (r *runner) fill(ctx context.Context, it pendingItem) outcome {
	s := r.s
	cur, err := r.trackPath(ctx, it.trackID)
	if err != nil {
		return skipped("track_gone")
	}
	if _, err := s.regularFile(cur); err != nil {
		return unusable(err)
	}
	var date string
	if err := s.pool.QueryRow(ctx, `SELECT al.original_date FROM tracks t JOIN albums al ON al.id = t.album_id WHERE t.id = $1`, it.trackID).Scan(&date); err != nil {
		return failed(err)
	}
	tags, err := taglib.ReadTags(cur)
	if err != nil {
		return failed(err)
	}
	change := importer.PlanFill(tags, date)
	if len(change.Changed) == 0 {
		return skipped("nothing_to_do")
	}
	removed := map[string][]string{}
	for _, k := range change.Removed {
		for have, v := range tags {
			if strings.EqualFold(have, k) {
				removed[have] = v
			}
		}
	}
	if err := r.rewriteFile(ctx, cur, change.Result); err != nil {
		return failed(err)
	}
	r.recordTags(it.id, cur, removed, addedTags(tags, change))
	return applied()
}

func (r *runner) dropLastRecord(itemID int64, op string) {
	_, _ = r.s.pool.Exec(context.WithoutCancel(r.s.baseCtx), `
		DELETE FROM cleanup_undo WHERE id = (SELECT max(id) FROM cleanup_undo WHERE run_id = $1 AND item_id = $2 AND op = $3)`, r.runID, itemID, op)
}

// rewriteFile replaces the tags of the file at path by tags: the file is copied
// under a hidden name, written there (one tag container, no repeats), checked,
// and renamed over the original. A failure leaves the original untouched.
func (r *runner) rewriteFile(ctx context.Context, path string, tags map[string][]string) error {
	s := r.s
	fi, err := s.regularFile(path)
	if err != nil {
		return err
	}
	props, perr := taglib.ReadProperties(path)
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".fjolka-%d-%s", r.runID, filepath.Base(path)))
	if err := copyExclusive(path, tmp, fi.Mode().Perm()); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := importer.WriteTags(tmp, tags); err != nil {
		return err
	}
	// Check what was written before it replaces anything.
	got, err := taglib.ReadTags(tmp)
	if err != nil {
		return err
	}
	for k, want := range tags {
		if !slices.Equal(valuesOf(got, k), want) {
			return fmt.Errorf("%w (%s)", errVerify, k)
		}
	}
	if rep, err := importer.InspectTags(tmp); err != nil || !rep.Clean() {
		return fmt.Errorf("%w (tag containers)", errVerify)
	}
	if p2, err := taglib.ReadProperties(tmp); perr == nil && (err != nil || p2.Length != props.Length) {
		return fmt.Errorf("%w (length)", errVerify)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	if st, err := os.Stat(path); err == nil {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE tracks SET size = $2, mtime_us = $3 WHERE path = $1`, path, st.Size(), st.ModTime().UnixMicro())
	}
	return nil
}

func valuesOf(tags map[string][]string, key string) []string {
	if v, ok := tags[key]; ok {
		return v
	}
	for k, v := range tags {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

// copyExclusive copies src to a new file dst (which must not exist).
func copyExclusive(src, dst string, perm os.FileMode) error {
	in, _, err := importer.OpenRegular(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm|0o600) //nolint:gosec // library files keep their mode
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// --- lyrics ----------------------------------------------------------------

func (r *runner) extractLyrics(ctx context.Context, it pendingItem) outcome {
	cur, err := r.trackPath(ctx, it.trackID)
	if err != nil {
		return skipped("track_gone")
	}
	if _, err := r.s.regularFile(cur); err != nil {
		return unusable(err)
	}
	tags, err := taglib.ReadTags(cur)
	if err != nil {
		return failed(err)
	}
	created, err := importer.ExtractLyrics(tags, cur, r.runID)
	if err != nil {
		return failed(err)
	}
	if created == "" {
		return skipped("nothing_to_do")
	}
	r.record(it.id, "lyrics_file", "", r.s.relOf(created), nil)
	return applied()
}

// --- covers ----------------------------------------------------------------

func (r *runner) cover(ctx context.Context, it pendingItem) outcome {
	s := r.s
	dir, err := s.absOf(it.path)
	if err != nil {
		return failed(err)
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return skipped("missing")
	}
	if err := s.parentInside(dir); err != nil {
		return failed(err)
	}
	var audio, without []string
	entries, _ := os.ReadDir(dir)
	source := importer.CoverFile(dir)
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") || !importer.IsAudio(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		audio = append(audio, p)
		if img, err := taglib.ReadImage(p); err == nil && len(img) > 0 {
			if source == "" {
				source = p
			}
		} else {
			without = append(without, p)
		}
	}
	if source == "" || len(audio) == 0 {
		return skipped("no_cover")
	}
	plan := importer.PlanCover(source, dir, audio, r.cfg.Cover, false)
	plan.Embed = without // files with a picture of their own keep it
	if r.cfg.Cover == importer.CoverFolder {
		plan.Embed = nil
	}
	if plan.Empty() {
		return skipped("nothing_to_do")
	}
	res, err := importer.ApplyCover(ctx, plan, s.images, r.runID)
	for _, p := range plan.Embed {
		if st, e := os.Stat(p); e == nil {
			_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE tracks SET size = $2, mtime_us = $3 WHERE path = $1`, p, st.Size(), st.ModTime().UnixMicro())
		}
	}
	if res.Changed() {
		r.coverDirs[dir] = true
	}
	switch {
	case err != nil && !res.Changed():
		return failedMsg(err.Error())
	case err != nil:
		return outcome{StatusApplied, err.Error()}
	case !res.Changed():
		return skipped("nothing_to_do")
	}
	return applied()
}

// --- orphans and folders -------------------------------------------------

func (r *runner) orphan(_ context.Context, it pendingItem) outcome {
	s := r.s
	p, err := s.absOf(it.path)
	if err != nil {
		return failed(err)
	}
	if ext := strings.ToLower(filepath.Ext(p)); ext != ".lrc" && ext != ".txt" {
		return failedMsg("not a lyrics file")
	}
	if _, err := s.regularFile(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return skipped("missing")
		}
		return failed(err)
	}
	// Still without an audio file of the same name?
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
	entries, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range entries {
		if importer.IsAudio(e.Name()) && strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))) == stem {
			return skipped("has_audio")
		}
	}
	trash := filepath.Join(s.root, TrashDir)
	if fi, err := os.Lstat(trash); err == nil && !fi.IsDir() {
		return failedMsg("the trash folder is not a folder")
	}
	dst := filepath.Join(trash, fmt.Sprint(r.runID), filepath.FromSlash(it.path))
	if err := s.moveInto(p, dst); err != nil {
		return failed(err)
	}
	r.record(it.id, "trash", it.path, s.relOf(dst), nil)
	s.removeEmptyParents(filepath.Dir(p))
	return applied()
}

func (r *runner) folder(_ context.Context, it pendingItem) outcome {
	s := r.s
	dir, err := s.absOf(it.path)
	if err != nil {
		return failed(err)
	}
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return skipped("missing")
	}
	if err != nil || !fi.IsDir() {
		return failed(importer.ErrNotRegular)
	}
	if err := s.parentInside(dir); err != nil {
		return failed(err)
	}
	err = os.Remove(dir) // fails while anything is inside
	s.forget(dir)
	if err != nil {
		return skipped("not_empty")
	}
	r.record(it.id, "rmdir", it.path, "", nil)
	return applied()
}
