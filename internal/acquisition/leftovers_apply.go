package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// protocolFolder marks an import job of a leftover item: its files are moved.
const protocolFolder = "folder"

// readSource reads what an import job works on.
func (s *Service) readSource(j importJob, local string) (importer.Source, error) {
	if j.Files == nil {
		return importer.Scan(local)
	}
	src, err := importer.ScanFiles(local, j.Files)
	// Images next to loose files in a downloads folder belong to none of them.
	if slices.ContainsFunc(s.leftoverRoots(), func(r string) bool { return r == local }) {
		src.Cover = ""
	}
	return src, err
}

// savePlan stores what an import is about to write and the record of what it
// wrote (see import_record.go); an empty dir and nil summary forget both.
// Leftover jobs have a negative ID.
func (s *Service) savePlan(ctx context.Context, id int64, albumDir string, summary []byte) error {
	if id < 0 {
		_, err := s.pool.Exec(ctx, `UPDATE leftover_items SET import_dir = $2, summary = $3 WHERE id = $1`, -id, albumDir, summary)
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE downloads SET import_dir = $2, import_summary = $3 WHERE id = $1`, id, albumDir, summary)
	return err
}

// resetLeftovers tidies up after a restart: an import that was running waits
// for an admin. Queued items stay queued, a scan is resumeLeftoverScan's.
func (s *Service) resetLeftovers(ctx context.Context) {
	for _, q := range []string{
		`UPDATE leftover_items SET status = 'open', error = '` + errInterrupted + `' WHERE status = 'importing'`,
	} {
		if _, err := s.pool.Exec(ctx, q); err != nil && ctx.Err() == nil {
			s.log.Warn("reset leftovers", "err", logsafe.Err(err))
		}
	}
}

// ---- checks ------------------------------------------------------------------

// noLinks checks that no part of rel below the root is a symbolic link.
func noLinks(r *os.Root, rel string) error {
	cur := ""
	for _, part := range strings.Split(rel, "/") {
		cur = path.Join(cur, part)
		fi, err := r.Lstat(cur)
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return errors.New("a symbolic link in the path")
		}
	}
	return nil
}

// sameAsScanned reports whether rel is still the regular file f.
func sameAsScanned(r *os.Root, rel string, f leftoverFile) bool {
	if noLinks(r, rel) != nil {
		return false
	}
	fi, err := r.Lstat(rel)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == f.Size && fi.ModTime().UnixNano() == f.MTime
}

// unchanged reports whether the files of an item are as the scan saw them.
func unchanged(it *leftoverRow) bool {
	r, err := os.OpenRoot(it.Root)
	if err != nil {
		return false
	}
	defer r.Close()
	for _, f := range it.Files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) || !sameAsScanned(r, f.Path, f) {
			return false
		}
	}
	return len(it.Files) > 0
}

// libraryOwns reports whether one of the files is, under another name, a file
// of the library (a link from the library into the downloads folder, or a
// folder mounted twice): moving it would take it out of the library.
func (s *Service) libraryOwns(files, libPaths []string) bool {
	lib := s.resolvedLibrary()
	for _, p := range libPaths {
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		li, err := os.Lstat(target)
		if err != nil {
			continue
		}
		linkedOut := lib != "" && !importer.Under(lib, target)
		for _, f := range files {
			fi, err := os.Lstat(f)
			if err != nil || !os.SameFile(fi, li) {
				continue
			}
			// A hard link has a name of its own; one name seen twice does not.
			if st, ok := fi.Sys().(*syscall.Stat_t); linkedOut || ok && uint64(st.Nlink) < 2 { //nolint:unconvert // the type differs by platform
				return true
			}
		}
	}
	return false
}

// usedByLibrary is libraryOwns for every track of the library that has the
// size of one of the item's files.
func (s *Service) usedByLibrary(ctx context.Context, it *leftoverRow) (bool, error) {
	sizes := make([]int64, len(it.Files))
	for i, f := range it.Files {
		sizes[i] = f.Size
	}
	rows, err := s.pool.Query(ctx, `SELECT path FROM tracks WHERE size = ANY($1)`, sizes)
	if err != nil {
		return false, err
	}
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, err
	}
	return s.libraryOwns(it.abs(), paths), nil
}

// covered reports whether every library file of an album is really there, apart
// from the downloads folders.
func (s *Service) covered(files, libPaths []string) bool {
	if len(libPaths) == 0 {
		return false
	}
	lib := s.resolvedLibrary()
	for _, p := range libPaths {
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return false
		}
		if fi, err := os.Lstat(target); err != nil || !fi.Mode().IsRegular() {
			return false
		}
		if lib == "" || !importer.Under(lib, target) {
			if _, err := within(s.downloadsDirs, target); err == nil {
				return false // lives in the downloads folder
			}
		}
	}
	return !s.libraryOwns(files, libPaths)
}

func (s *Service) sideFiles(it *leftoverRow, use *leftoverUse) []string {
	var out []string
	for _, f := range importer.SideFiles(it.group(), importer.SideOptions{Skip: []string{s.resolvedLibrary()}, Shared: use.shared[it.Dir]}) {
		if importer.Under(it.Root, f) && !use.file(it.Root, f) {
			out = append(out, f)
		}
	}
	return out
}

// ---- moving files ------------------------------------------------------------

// moveInRoot moves a regular file inside a downloads folder. It never
// overwrites and never follows a link out of the folder.
func moveInRoot(r *os.Root, src, dst string) error {
	if err := noLinks(r, src); err != nil {
		return err
	}
	fi, err := r.Lstat(src)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return importer.ErrNotRegular
	}
	dir := path.Dir(dst)
	if err := r.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if dir != "." {
		if err := noLinks(r, dir); err != nil {
			return err
		}
	}
	if _, err := r.Lstat(dst); err == nil {
		return os.ErrExist
	}
	err = r.Link(src, dst) // refuses an existing name
	switch {
	case err == nil:
		if err := r.Remove(src); err != nil {
			_ = r.Remove(dst)
			return err
		}
		return nil
	case errors.Is(err, os.ErrExist):
		return os.ErrExist
	case !errors.Is(err, syscall.EXDEV):
		// No hard links on this file system.
		if _, serr := r.Lstat(dst); serr == nil {
			return os.ErrExist
		}
		if err = r.Rename(src, dst); !errors.Is(err, syscall.EXDEV) {
			return err
		}
	}
	return copyInRoot(r, src, dst, fi)
}

// copyInRoot moves across file systems: copy, sync, then remove the source.
func copyInRoot(r *os.Root, src, dst string, fi os.FileInfo) (err error) {
	in, err := r.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil || !os.SameFile(fi, st) {
		return importer.ErrNotRegular
	}
	out, err := r.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = out.Close()
			_ = r.Remove(dst)
		}
	}()
	n, err := io.Copy(out, in)
	if err != nil {
		return err
	}
	if n != fi.Size() {
		return io.ErrShortWrite
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if err = r.Chtimes(dst, fi.ModTime(), fi.ModTime()); err != nil {
		return err
	}
	return r.Remove(src)
}

func trashPath(id int64, rel string) string {
	return path.Join(LeftoverTrashDir, strconv.FormatInt(id, 10), rel)
}

// trashSafe refuses a trash folder that is a link or a file.
func trashSafe(r *os.Root) error {
	fi, err := r.Lstat(LeftoverTrashDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !fi.IsDir() {
		return ErrLeftoverTrashLink
	}
	return nil
}

// moveAll moves the files one by one; on a failure those moved are put back.
func moveAll(r *os.Root, moves [][2]string) error {
	for i, m := range moves {
		if err := moveInRoot(r, m[0], m[1]); err != nil {
			for k := i - 1; k >= 0; k-- {
				if back := moveInRoot(r, moves[k][1], moves[k][0]); back != nil {
					return errors.Join(err, errPutBack, back)
				}
			}
			return err
		}
	}
	return nil
}

var errPutBack = errors.New("not every file could be put back")

// removeEmpty removes the folders of the files, and their parents, while they
// are empty. A downloads folder and shared folders stay.
func (s *Service) removeEmpty(ctx context.Context, root string, files []string) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer r.Close()
	var dirs []string
	for _, f := range files {
		for d := filepath.Dir(f); d != root && importer.Under(root, d); d = filepath.Dir(d) {
			if !slices.Contains(dirs, d) {
				dirs = append(dirs, d)
			}
		}
	}
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) }) // inside out
	for _, d := range dirs {
		if _, err := os.Lstat(d); err != nil || s.keepSourceRoot(ctx, d, "") {
			continue
		}
		_ = r.Remove(relSlash(root, d)) // fails while something is in it
	}
}

// ---- trash -------------------------------------------------------------------

// TrashLeftovers moves items to the trash of their downloads folder: those
// with the ids, or with view "duplicate" all duplicates. A duplicate is
// compared with the library again right before it is moved.
func (s *Service) TrashLeftovers(ctx context.Context, ids []int64, view string) (moved, failed int, err error) {
	if err := s.leftoverWritable(); err != nil {
		return 0, 0, err
	}
	ctx = context.WithoutCancel(ctx) // a closed browser must not stop it halfway
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	if view != "" {
		if view != VerdictDuplicate {
			return 0, 0, ErrBadFilter
		}
		rows, err := s.pool.Query(ctx, `SELECT id FROM leftover_items WHERE status = 'open' AND verdict = 'duplicate' ORDER BY id`)
		if err != nil {
			return 0, 0, err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
			return 0, 0, err
		}
	}
	if len(ids) == 0 {
		return 0, 0, ErrLeftoverNothing
	}
	use, err := s.inUse(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		ok, err := s.trashOne(ctx, id, use)
		if err != nil {
			return moved, failed, err
		}
		if ok {
			moved++
		} else {
			failed++
		}
	}
	return moved, failed, nil
}

func (s *Service) itemError(ctx context.Context, id int64, status, code, detail string) error {
	_, err := s.pool.Exec(ctx, `UPDATE leftover_items SET status = $2, error = $3, error_detail = $4, retry_at = NULL, updated_at = $5 WHERE id = $1`,
		id, status, code, detail, s.now())
	return err
}

// stale sends an item whose files changed back to the next scan.
func (s *Service) stale(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE leftover_items SET status = 'new', verdict = '', looked_up = false, sig = '', error = 'changed', error_detail = '',
		       retry_at = NULL, updated_at = $2 WHERE id = $1`, id, s.now())
	return err
}

func (s *Service) trashOne(ctx context.Context, id int64, use *leftoverUse) (bool, error) {
	it, err := s.leftover(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch it.Status {
	case LeftoverNew, LeftoverOpen, LeftoverIgnored:
	default:
		return false, nil
	}
	if !slices.Contains(s.leftoverRoots(), it.Root) || !unchanged(it) {
		return false, s.stale(ctx, id)
	}
	files := it.abs()
	if use.torrents {
		return false, s.itemError(ctx, id, it.Status, string(ErrLeftoverClient), "")
	}
	if use.uses(it.Root, it.Dir, files) {
		if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET verdict = 'in_use' WHERE id = $1`, id); err != nil {
			return false, err
		}
		return false, s.itemError(ctx, id, it.Status, string(ErrLeftoverInUse), "")
	}
	if owned, err := s.usedByLibrary(ctx, it); err != nil {
		return false, err
	} else if owned {
		return false, s.itemError(ctx, id, it.Status, string(ErrLeftoverInUse), "")
	}
	if it.Verdict == VerdictDuplicate {
		c, err := s.classify(ctx, it)
		if err != nil {
			return false, err
		}
		if c.verdict != VerdictDuplicate || !s.covered(files, c.lib.paths) {
			it.apply(c)
			if it.Verdict == VerdictDuplicate {
				it.Verdict = VerdictUnsure
			}
			if err := s.saveClass(ctx, it); err != nil {
				return false, err
			}
			return false, s.itemError(ctx, id, it.Status, errNotCovered, "")
		}
	}

	r, err := os.OpenRoot(it.Root)
	if err != nil {
		return false, s.itemError(ctx, id, it.Status, errMoveFailed, "")
	}
	defer r.Close()
	if trashSafe(r) != nil {
		return false, s.itemError(ctx, id, it.Status, errMoveFailed, string(ErrLeftoverTrashLink))
	}
	side, ok := statFiles(it.Root, s.sideFiles(it, use))
	if !ok {
		return false, s.itemError(ctx, id, it.Status, errMoveFailed, "")
	}
	list := append(slices.Clone(it.Files), side...)
	// Recorded before moving: after a crash in between, restore brings back
	// what was moved already.
	raw, err := json.Marshal(list)
	if err != nil {
		return false, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET status = 'trashed', trash_files = $2, error = '', error_detail = '', updated_at = $3 WHERE id = $1`,
		id, raw, s.now()); err != nil {
		return false, err
	}
	moves := make([][2]string, len(list))
	var abs []string
	for i, f := range list {
		moves[i] = [2]string{f.Path, trashPath(id, f.Path)}
		abs = append(abs, filepath.Join(it.Root, filepath.FromSlash(f.Path)))
	}
	if err := moveAll(r, moves); err != nil {
		s.log.Warn("could not move leftovers to the trash", "item", it.ID, "err", logsafe.Err(err))
		status := it.Status
		if errors.Is(err, errPutBack) {
			status = LeftoverTrashed // restore can bring the rest back
		}
		return false, s.itemError(ctx, id, status, errMoveFailed, "")
	}
	s.removeEmpty(ctx, it.Root, abs)
	return true, nil
}

// RestoreLeftovers moves trashed items back. Nothing is overwritten.
func (s *Service) RestoreLeftovers(ctx context.Context, ids []int64) (restored, failed int, err error) {
	if err := s.leftoverRootsWritable(); err != nil {
		return 0, 0, err
	}
	if len(ids) == 0 {
		return 0, 0, ErrLeftoverNothing
	}
	ctx = context.WithoutCancel(ctx)
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	for _, id := range ids {
		ok, err := s.restoreOne(ctx, id)
		if err != nil {
			return restored, failed, err
		}
		if ok {
			restored++
		} else {
			failed++
		}
	}
	return restored, failed, nil
}

func (s *Service) restoreOne(ctx context.Context, id int64) (bool, error) {
	it, err := s.leftover(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if it.Status != LeftoverTrashed {
		return false, nil
	}
	fail := func(code string) (bool, error) { return false, s.itemError(ctx, id, LeftoverTrashed, code, "") }
	var busy bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM leftover_items WHERE item_key = $1 AND status IN ('queued', 'importing'))`, it.Key).Scan(&busy); err != nil {
		return false, err
	}
	if busy {
		return fail(string(ErrLeftoverBusy))
	}
	if !slices.Contains(s.leftoverRoots(), it.Root) {
		return fail(errMoveFailed)
	}
	r, err := os.OpenRoot(it.Root)
	if err != nil {
		return fail(errMoveFailed)
	}
	defer r.Close()
	if trashSafe(r) != nil {
		return fail(errMoveFailed)
	}
	var moves [][2]string
	for _, f := range it.Trash {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fail(errMoveFailed)
		}
		from := trashPath(id, f.Path)
		_, inTrash := r.Lstat(from)
		_, atHome := r.Lstat(f.Path)
		switch {
		case inTrash == nil && atHome == nil:
			return fail(errExists)
		case inTrash == nil:
			moves = append(moves, [2]string{from, f.Path})
		case atHome != nil || !sameAsScanned(r, f.Path, f):
			return fail(errMoveFailed)
		}
	}
	if err := moveAll(r, moves); err != nil {
		s.log.Warn("could not restore leftovers", "item", it.ID, "err", logsafe.Err(err))
		if errors.Is(err, os.ErrExist) {
			return fail(errExists)
		}
		return fail(errMoveFailed)
	}
	var trashed []string
	for _, m := range moves {
		trashed = append(trashed, filepath.Join(it.Root, filepath.FromSlash(m[0])))
	}
	s.removeEmptyTrash(r, it.Root, trashed)
	// A newer row of the same files gives way to the restored one.
	if _, err := s.pool.Exec(ctx, `DELETE FROM leftover_items WHERE item_key = $1 AND id <> $2 AND status IN ('new', 'open', 'ignored')`, it.Key, id); err != nil {
		return false, err
	}
	status := LeftoverNew
	if it.LookedUp {
		status = LeftoverOpen
		c, err := s.classify(ctx, it)
		if err != nil {
			return false, err
		}
		it.apply(c)
	} else {
		it.Verdict = ""
	}
	if err := s.saveClass(ctx, it); err != nil {
		return false, err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE leftover_items SET status = $2, trash_files = NULL, error = '', error_detail = '',
		       seen_scan = coalesce((SELECT seq FROM leftover_scan WHERE id = 1), 0) WHERE id = $1`, id, status)
	return err == nil, err
}

// removeEmptyTrash removes the folders of the trash that a restore emptied.
func (s *Service) removeEmptyTrash(r *os.Root, root string, files []string) {
	for _, f := range files {
		for d := filepath.Dir(f); d != root && importer.Under(root, d); d = filepath.Dir(d) {
			if r.Remove(relSlash(root, d)) != nil {
				break
			}
		}
	}
}

// EmptyLeftoverTrash deletes the trash of all downloads folders for good.
func (s *Service) EmptyLeftoverTrash(ctx context.Context) error {
	if err := s.leftoverRootsWritable(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	var roots []*os.Root
	defer func() {
		for _, r := range roots {
			_ = r.Close()
		}
	}()
	dirs := s.leftoverRoots()
	// All are checked before anything is deleted.
	for _, d := range dirs {
		r, err := os.OpenRoot(d)
		if err != nil {
			return err
		}
		roots = append(roots, r)
		if err := trashSafe(r); err != nil {
			return err
		}
	}
	for i, r := range roots {
		if err := r.RemoveAll(LeftoverTrashDir); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM leftover_items WHERE status = 'trashed' AND root = $1`, dirs[i]); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET trash_files = NULL WHERE root = $1 AND status <> 'trashed'`, dirs[i]); err != nil {
			return err
		}
	}
	return nil
}

// ---- import ------------------------------------------------------------------

// worse reports whether what the library has of an item changed so that
// importing it now is not what was asked for.
func worse(before leftoverRow, now classification) bool {
	if now.verdict == VerdictFits {
		return false
	}
	had := before.LibraryAlbum != nil
	return now.verdict != before.Verdict && before.Verdict != VerdictInUse ||
		had != (len(now.lib.tracks) > 0) || now.lib.format != before.LibraryFormat || now.lib.count != before.LibraryTracks
}

// ImportLeftovers queues items for import: those with the ids, or all of the
// view "fits" or "better". releaseID chooses another release for a single item.
// The background job imports them one at a time.
func (s *Service) ImportLeftovers(ctx context.Context, ids []int64, view, releaseID string) (int, error) {
	if err := s.leftoverWritable(); err != nil {
		return 0, err
	}
	if view != "" && view != VerdictFits && view != VerdictBetter {
		return 0, ErrBadFilter
	}
	if releaseID != "" {
		if view != "" || len(ids) != 1 {
			return 0, ErrBadFilter
		}
		if _, err := s.MatchLeftover(ctx, ids[0], releaseID); err != nil {
			return 0, err
		}
	}
	if view != "" {
		rows, err := s.pool.Query(ctx, `SELECT id FROM leftover_items WHERE status = 'open' AND verdict = $1 ORDER BY lower(artist), lower(album), id`, view)
		if err != nil {
			return 0, err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
			return 0, err
		}
	}
	// Matches from before audiobooks were told apart are asked about first,
	// without the lock. A chosen release has just been looked at.
	if releaseID == "" && s.online && s.mb != nil {
		for _, id := range ids {
			it, err := s.leftover(ctx, id)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return 0, err
			}
			if it.untyped() {
				if err := s.learnType(ctx, it, false); err != nil {
					return 0, ErrUnavailable
				}
			}
		}
	}
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	queued := 0
	for _, id := range ids {
		it, err := s.leftover(ctx, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return queued, err
		}
		if (it.Status != LeftoverOpen && it.Status != LeftoverIgnored) || it.Release == "" {
			continue
		}
		c, err := s.classify(ctx, it)
		if err != nil {
			return queued, err
		}
		changed := releaseID == "" && worse(*it, c)
		it.apply(c)
		if err := s.saveClass(ctx, it); err != nil {
			return queued, err
		}
		// Importing would put a second copy next to an album that only its name
		// gives away; the item says already_in_library.
		// An audiobook only goes in with a release the admin chose.
		if changed || c.lib.unresolved || (releaseID == "" && c.verdict == VerdictAudiobook) {
			continue // the admin looks again
		}
		if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET status = 'queued', queued_at = $2, retry_at = NULL, error = '', error_detail = '' WHERE id = $1`,
			id, s.now()); err != nil {
			return queued, err
		}
		queued++
	}
	if queued == 0 {
		return 0, ErrLeftoverNothing
	}
	s.forgetUse()
	s.wakeImports()
	return queued, nil
}

// leftoverNext imports the oldest queued item that is due, if any. It returns
// how long to wait for the next one.
func (s *Service) leftoverNext(ctx context.Context) time.Duration {
	if s.libraryDir == "" || len(s.downloadsDirs) == 0 {
		return idleInterval
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
		UPDATE leftover_items SET status = 'importing', updated_at = $1
		 WHERE id = (SELECT id FROM leftover_items WHERE status = 'queued' AND (retry_at IS NULL OR retry_at <= $1)
		              ORDER BY queued_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id`, s.now()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		var at *time.Time
		if err := s.pool.QueryRow(ctx, `SELECT min(retry_at) FROM leftover_items WHERE status = 'queued'`).Scan(&at); err != nil || at == nil {
			return idleInterval
		}
		return max(at.Sub(s.now()), time.Second)
	}
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("import leftovers", "err", logsafe.Err(err))
		}
		return idleInterval
	}
	if err := s.importLeftover(ctx, id); err != nil {
		s.log.Warn("import leftover", "item", id, "err", logsafe.Err(err))
		if _, err := s.pool.Exec(context.WithoutCancel(ctx), `UPDATE leftover_items SET status = 'queued', retry_at = $2 WHERE id = $1 AND status = 'importing'`,
			id, s.now().Add(retryLibrary)); err != nil {
			s.log.Warn("queue leftover again", "err", logsafe.Err(err))
		}
	}
	return searchPause
}

func (s *Service) retryLeftover(ctx context.Context, id int64, code string, after time.Duration) error {
	if after <= 0 {
		after = retryLibrary
	}
	_, err := s.pool.Exec(ctx, `UPDATE leftover_items SET status = 'queued', error = $2, error_detail = '', retry_at = $3, updated_at = $4 WHERE id = $1`,
		id, code, s.now().Add(after), s.now())
	return err
}

func (s *Service) importLeftover(ctx context.Context, id int64) error {
	fctx := context.WithoutCancel(ctx)
	it, err := s.leftover(ctx, id)
	if err != nil {
		return err
	}
	if err := s.leftoverRootsWritable(); err != nil {
		return s.retryLeftover(fctx, id, err.Error(), retryLibrary)
	}
	if !slices.Contains(s.leftoverRoots(), it.Root) || !unchanged(it) {
		return s.stale(fctx, id)
	}
	use, err := s.batchUse(ctx)
	if err != nil {
		return err
	}
	if use.torrents {
		return s.itemError(fctx, id, LeftoverOpen, string(ErrLeftoverClient), "")
	}
	files := it.abs()
	if use.uses(it.Root, it.Dir, files) {
		if _, err := s.pool.Exec(fctx, `UPDATE leftover_items SET verdict = 'in_use' WHERE id = $1`, id); err != nil {
			return err
		}
		return s.itemError(fctx, id, LeftoverOpen, string(ErrLeftoverInUse), "")
	}
	c, err := s.classify(ctx, it)
	if err != nil {
		return err
	}
	changed := worse(*it, c)
	it.apply(c)
	if changed || c.lib.unresolved {
		if err := s.saveClass(fctx, it); err != nil {
			return err
		}
		return s.itemError(fctx, id, LeftoverOpen, "", "")
	}
	if owned, err := s.usedByLibrary(ctx, it); err != nil {
		return err
	} else if owned {
		return s.itemError(fctx, id, LeftoverOpen, string(ErrLeftoverInUse), "")
	}
	j := importJob{
		ID: -id, MBID: it.Group, Forced: it.Release, Manual: true, Protocol: protocolFolder, ClientPath: it.Dir, Files: files,
		Upgrade: len(c.lib.tracks) > 0 && !c.lib.conflict, Title: filepath.Base(it.Dir) + " " + it.Album,
		Album: it.MatchAlbum, Artist: it.MatchArtist, ImportDir: it.ImportDir, Placed: it.Placed,
		Tracked: it.Tracked, Written: it.Written, Complete: it.Complete,
	}
	out := s.runImport(ctx, j)
	switch {
	case out.done:
		return s.finishLeftover(fctx, it, out, use)
	case ctx.Err() != nil:
		return ctx.Err() // shutting down: it goes back into the queue
	case out.blocked != nil:
		audio := it.Report.Audiobook
		it.Report = *out.blocked
		it.Report.Audiobook = audio
		// Shown to the admin: paths below the downloads folder, not the container's.
		for i := range it.Report.Reasons {
			x := &it.Report.Reasons[i]
			if x.Code != ReasonOutsideDownloads {
				x.Detail = strings.ReplaceAll(x.Detail, it.Root+string(filepath.Separator), "")
			}
		}
		if it.Report.Candidates == nil {
			if old, err := s.leftover(fctx, id); err == nil {
				it.Report.Candidates = old.Report.Candidates
			}
		}
		if it.Verdict != VerdictAudiobook {
			it.Verdict = VerdictUnsure
		}
		if err := s.saveClass(fctx, it); err != nil {
			return err
		}
		detail := ""
		if len(out.blocked.Reasons) > 0 {
			detail = out.blocked.Reasons[0].Code
		}
		s.log.Warn("leftover import needs a decision", "album", j.Album, "artist", j.Artist, "reason", detail)
		return s.itemError(fctx, id, LeftoverOpen, "", "")
	}
	return s.retryLeftover(fctx, id, out.errCode, out.retryAfter)
}

// finishLeftover records a successful import and moves the side files of the
// album to the trash.
func (s *Service) finishLeftover(ctx context.Context, it *leftoverRow, out importOutcome, use *leftoverUse) error {
	var summary []byte
	if out.summary != nil {
		summary, _ = json.Marshal(out.summary)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE leftover_items SET status = 'imported', verdict = '', error = '', error_detail = '', retry_at = NULL, import_dir = $2, summary = $3, updated_at = $4
		 WHERE id = $1`, it.ID, out.albumDir, summary, s.now()); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE wanted_albums SET status = 'imported', status_detail = '', upgrade = false, upgrade_retry_at = NULL, status_changed_at = $2
		 WHERE release_group_mbid = $1 AND status = 'wanted' AND NOT EXISTS (SELECT 1 FROM downloads d WHERE d.release_group_mbid = $1
		       AND d.status IN ('queued', 'downloading', 'completed', 'importing', 'import_blocked', 'set_aside'))`, it.Group, s.now()); err != nil {
		s.log.Warn("mark wanted album as imported", "err", logsafe.Err(err))
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM deleted_albums WHERE release_group_mbid = nullif($1, '')::uuid`, it.Group); err != nil {
		s.log.Warn("clear a deleted album that is back", "err", logsafe.Err(err))
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM skipped_eps WHERE release_group_mbid = nullif($1, '')::uuid`, it.Group); err != nil {
		s.log.Warn("clear a skipped EP that is here", "err", logsafe.Err(err))
	}
	s.log.Info("imported leftover", "album", it.MatchAlbum, "artist", it.MatchArtist, "to", out.albumDir)
	s.notifyImported()
	defer s.notifyAlbum(ctx, out.albumDir)
	files := it.abs()
	// A source that is still there (lyrics that couldn't be saved) keeps everything.
	if slices.ContainsFunc(files, func(f string) bool { _, err := os.Lstat(f); return err == nil }) {
		return nil
	}
	s.leftovers.mu.Lock()
	defer s.leftovers.mu.Unlock()
	s.tidyLeftover(ctx, it, use)
	return nil
}

// tidyLeftover moves the side files of an imported item to the trash and
// removes the folders that are empty then. What goes wrong is logged.
func (s *Service) tidyLeftover(ctx context.Context, it *leftoverRow, use *leftoverUse) {
	files := it.abs()
	r, err := os.OpenRoot(it.Root)
	if err != nil {
		return
	}
	defer r.Close()
	side, ok := statFiles(it.Root, s.sideFiles(it, use))
	if ok && len(side) > 0 && trashSafe(r) == nil {
		raw, _ := json.Marshal(side)
		if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET trash_files = $2 WHERE id = $1`, it.ID, raw); err != nil {
			s.log.Warn("record side files", "err", logsafe.Err(err))
			return
		}
		var moved []leftoverFile
		for _, f := range side {
			if err := moveInRoot(r, f.Path, trashPath(it.ID, f.Path)); err != nil {
				s.log.Warn("could not move a side file to the trash", "item", it.ID, "err", logsafe.Err(err))
				continue
			}
			moved = append(moved, f)
			files = append(files, filepath.Join(it.Root, filepath.FromSlash(f.Path)))
		}
		// What didn't move is not in the trash.
		if len(moved) < len(side) {
			var raw []byte
			if len(moved) > 0 {
				raw, _ = json.Marshal(moved)
			}
			if _, err := s.pool.Exec(ctx, `UPDATE leftover_items SET trash_files = $2 WHERE id = $1`, it.ID, raw); err != nil {
				s.log.Warn("record side files", "err", logsafe.Err(err))
			}
		}
	}
	s.removeEmpty(ctx, it.Root, files)
}
