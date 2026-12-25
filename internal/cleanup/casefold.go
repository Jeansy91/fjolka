// Renames on file systems that ignore the case of names (a Windows drive
// mounted into the server): there "a" and "A" are one directory entry, so the
// target of a case-only rename "exists" and a direct rename does nothing.
package cleanup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
)

// fileSystem are the calls whose behaviour depends on how the file system
// treats the case of names; tests put a case-insensitive one in their place.
type fileSystem interface {
	Lstat(path string) (os.FileInfo, error)
	ReadDir(dir string) ([]os.DirEntry, error)
	Rename(from, to string) error
	Link(from, to string) error
	Remove(path string) error
	MkdirAll(dir string, perm os.FileMode) error
}

type osFS struct{}

func (osFS) Lstat(p string) (os.FileInfo, error)       { return os.Lstat(p) }
func (osFS) ReadDir(d string) ([]os.DirEntry, error)   { return os.ReadDir(d) }
func (osFS) Rename(a, b string) error                  { return os.Rename(a, b) }
func (osFS) Link(a, b string) error                    { return os.Link(a, b) }
func (osFS) Remove(p string) error                     { return os.Remove(p) }
func (osFS) MkdirAll(d string, perm os.FileMode) error { return os.MkdirAll(d, perm) }

// --- names on disk ---------------------------------------------------------

// Listing folders is slow on a network mount, and a run asks for the same
// ones for every file. While a run has a cache (s.lists, keyed by the folder in
// lower case, then by its spelling) everything that changes a folder forgets it.

func (s *Service) names(dir string) ([]string, error) {
	dir = filepath.Clean(dir)
	key := strings.ToLower(dir)
	if n, ok := s.lists[key][dir]; ok {
		return n, nil
	}
	entries, err := s.disk.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	if s.lists != nil {
		if s.lists[key] == nil {
			s.lists[key] = map[string][]string{}
		}
		s.lists[key][dir] = names
	}
	return names, nil
}

// forget drops the cached listings of the folders that hold the paths.
func (s *Service) forget(paths ...string) {
	for _, p := range paths {
		delete(s.lists, strings.ToLower(filepath.Dir(p)))
	}
}

// listed reports whether the folder of p has an entry of exactly this name.
func (s *Service) listed(p string) (bool, error) {
	names, err := s.names(filepath.Dir(p))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return slices.Contains(names, filepath.Base(p)), err
}

// sameFile reports whether both paths lead to one file or folder.
func (s *Service) sameFile(a, b string) bool {
	ai, err := s.disk.Lstat(a)
	if err != nil {
		return false
	}
	bi, err := s.disk.Lstat(b)
	return err == nil && os.SameFile(ai, bi)
}

// diskName is how the folder parent spells the entry name: the name itself, or
// the one entry that differs only in case and that the file system takes for
// it. ok is false when there is no such entry.
func (s *Service) diskName(parent, name string) (string, bool) {
	names, err := s.names(parent)
	if err != nil {
		return name, false
	}
	if slices.Contains(names, name) {
		return name, true
	}
	for _, n := range names {
		if strings.EqualFold(n, name) && s.sameFile(filepath.Join(parent, name), filepath.Join(parent, n)) {
			return n, true
		}
	}
	return name, false
}

// realPath spells p, below the library, the way the disk does, as far as it
// exists.
func (s *Service) realPath(p string) string {
	rel, err := filepath.Rel(s.root, p)
	if err != nil || rel == "." || !importer.Under(s.root, p) {
		return p
	}
	parts := strings.Split(rel, string(filepath.Separator))
	out := s.root
	for i, c := range parts {
		name, ok := s.diskName(out, c)
		if !ok {
			return filepath.Join(out, filepath.Join(parts[i:]...))
		}
		out = filepath.Join(out, name)
	}
	return out
}

// sameEntry reports whether a and b are two spellings of one directory entry:
// equal but for the case, the same file, and the disk lists only one of them.
// Two hard links "a" and "A" on a case-sensitive file system are two entries.
func (s *Service) sameEntry(a, b string) bool {
	if a == b {
		return true
	}
	if !strings.EqualFold(a, b) || !s.sameFile(a, b) {
		return false
	}
	as, bs := strings.Split(a, string(filepath.Separator)), strings.Split(b, string(filepath.Separator))
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if as[i] == bs[i] {
			continue
		}
		parent := strings.Join(as[:i], string(filepath.Separator))
		names, err := s.names(parent + string(filepath.Separator))
		if err != nil || slices.Contains(names, as[i]) && slices.Contains(names, bs[i]) {
			return false
		}
	}
	return true
}

// --- lyrics files ------------------------------------------------------------

func isLyricsExt(ext string) bool {
	return strings.EqualFold(ext, ".lrc") || strings.EqualFold(ext, ".txt")
}

func stemOf(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }

// lyricsOf are the lyrics files that belong to an audio file (which need not be
// there any more): the same name, in any case of letters, unless another audio
// file has exactly the name of the lyrics. Each file is listed once.
func (s *Service) lyricsOf(audio string) []string {
	dir, stem := filepath.Dir(audio), stemOf(filepath.Base(audio))
	names, _ := s.names(dir)
	var out []string
	for _, n := range names {
		if !isLyricsExt(filepath.Ext(n)) || !strings.EqualFold(stemOf(n), stem) {
			continue
		}
		if stemOf(n) != stem && slices.ContainsFunc(names, func(o string) bool { return importer.IsAudio(o) && stemOf(o) == stemOf(n) }) {
			continue
		}
		p := filepath.Join(dir, n)
		if _, err := s.regularFile(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// moveLyrics gives the lyrics files the name of the audio file at to. It never
// overwrites: a file whose name is taken stays where it is. It returns the
// moves that were made and how many files stayed behind.
func (s *Service) moveLyrics(ctx context.Context, files []string, to string) (moved [][2]string, left int) {
	for _, from := range files {
		dst := stemOf(to) + filepath.Ext(from)
		if from == dst {
			continue
		}
		if err := s.relocate(ctx, from, dst, nil); err != nil {
			s.log.Warn("library cleanup: lyrics file stays behind, nothing is overwritten", "file", s.relOf(from), "target", s.relOf(dst), "err", err)
			left++
			continue
		}
		moved = append(moved, [2]string{from, dst})
	}
	return moved, left
}

// --- moves -----------------------------------------------------------------

// relocate moves a file without overwriting and lets the database follow with
// update (nil: nothing to do there). When update fails, the file is put back,
// so disk and database agree.
func (s *Service) relocate(ctx context.Context, src, dst string, update func() error) error {
	if src != dst && filepath.Dir(src) == filepath.Dir(dst) && s.sameEntry(src, dst) {
		return s.caseRename(ctx, src, dst, false, update)
	}
	if err := s.moveInto(src, dst); err != nil {
		return err
	}
	if update == nil {
		return nil
	}
	if err := update(); err != nil {
		if back := s.moveFile(dst, src); back != nil {
			s.log.Error("library cleanup: could not undo a rename after a database error", "err", back)
		}
		return err
	}
	return nil
}

// free fails unless nothing has the name p.
func (s *Service) free(p string) error {
	switch _, err := s.disk.Lstat(p); {
	case err == nil:
		return fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(p))
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	return nil
}

// rename renames within one folder to a name nothing has.
func (s *Service) rename(from, to string) error {
	if err := s.free(to); err != nil {
		return err
	}
	defer s.forget(from, to)
	return s.disk.Rename(from, to)
}

// tempName is a free name next to p. It is not hidden, and keeps the extension
// of a file, so that a file left behind is found again.
func (s *Service) tempName(p string, isDir bool) string {
	ext := ""
	if !isDir {
		ext = filepath.Ext(p)
	}
	return filepath.Join(filepath.Dir(p), "fjolka-rename-"+strconv.FormatInt(time.Now().UnixNano(), 36)+ext)
}

// intend stores what is about to be renamed, see recoverRenames. done forgets
// it again.
func (s *Service) intend(ctx context.Context, src, tmp, dst string, isDir bool) (done func(), err error) {
	ctx = context.WithoutCancel(ctx)
	rel := ""
	if tmp != "" {
		rel = s.relOf(tmp)
	}
	var id int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO cleanup_renames (old_path, temp_path, new_path, is_dir) VALUES ($1, $2, $3, $4) RETURNING id`,
		s.relOf(src), rel, s.relOf(dst), isDir).Scan(&id); err != nil {
		return nil, err
	}
	return func() {
		if _, err := s.pool.Exec(ctx, `DELETE FROM cleanup_renames WHERE id = $1`, id); err != nil {
			s.log.Warn("library cleanup: could not clear a finished rename, the next start does it", "err", err)
		}
	}, nil
}

// errInUse is a folder that could not be renamed because a file in it is open,
// for example a song that is playing: a Windows drive refuses that.
var errInUse = errors.New("in_use")

var (
	// openPauses are the waits for a folder with an open file: three tries.
	openPauses = []time.Duration{500 * time.Millisecond, time.Second}
	// stuckPauses are the waits, about half a minute, when a name is left under
	// a temporary one: its songs can't be played until it is back.
	stuckPauses = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}
)

// retry runs op again after each pause while again says its error may pass.
func retry(pauses []time.Duration, again func(error) bool, op func() error) error {
	err := op()
	for i := 0; err != nil && again(err) && i < len(pauses); i++ {
		time.Sleep(pauses[i])
		err = op()
	}
	return err
}

func denied(err error) bool   { return errors.Is(err, os.ErrPermission) }
func notTaken(err error) bool { return !errors.Is(err, os.ErrExist) }

// caseRename changes the case of a name. It tries the direct rename, which
// never leaves a temporary name behind; where the file system does nothing for
// that, it takes two steps through a temporary name.
func (s *Service) caseRename(ctx context.Context, src, dst string, isDir bool, update func() error) error {
	if !importer.Under(s.root, src) || !importer.Under(s.root, dst) {
		return errOutside
	}
	if err := s.parentInside(src); err != nil {
		return err
	}
	// Only two spellings of one entry: then a direct rename overwrites nothing.
	if !s.sameEntry(src, dst) {
		return fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(dst))
	}
	tmp := s.tempName(src, isDir)
	done, err := s.intend(ctx, src, tmp, dst, isDir)
	if err != nil {
		return err
	}
	// first renames away from the old name; a folder may have an open file.
	first := func(to string, op func() error) error {
		if !isDir {
			return op()
		}
		err := retry(openPauses, denied, op)
		if denied(err) {
			return fmt.Errorf("%w: %s", errInUse, filepath.Base(to))
		}
		return err
	}
	// putBack undoes, trying for longer.
	putBack := func(from, to string) error {
		return retry(stuckPauses, notTaken, func() error { return s.rename(from, to) })
	}
	direct := func() error {
		defer s.forget(src, dst)
		return s.disk.Rename(src, dst)
	}
	if err := first(dst, direct); err != nil {
		done()
		return err
	}
	// Whether it worked shows in the listing, read anew.
	changed, err := s.listed(dst)
	if err != nil {
		return err // the next start looks
	}
	if !changed {
		if err := first(tmp, func() error { return s.rename(src, tmp) }); err != nil {
			done()
			return err
		}
		if err := retry(stuckPauses, notTaken, func() error { return s.rename(tmp, dst) }); err != nil {
			if back := putBack(tmp, src); back != nil {
				s.log.Error("library cleanup: could not put a name back, the next start does it", "path", s.relOf(tmp), "err", back)
				return err
			}
			done()
			return err
		}
	}
	if update != nil {
		if err := update(); err != nil {
			// The intent stays: the commit may have reached the database, and
			// the next start makes it agree with the disk.
			back := retry(stuckPauses, notTaken, func() error {
				defer s.forget(src, dst)
				return s.disk.Rename(dst, src)
			})
			if old, lerr := s.listed(src); back == nil && lerr == nil && !old {
				if back = putBack(dst, tmp); back == nil {
					back = putBack(tmp, src)
				}
			}
			if back != nil {
				s.log.Error("library cleanup: could not undo a rename after a database error", "err", back)
			}
			return err
		}
	}
	done()
	return nil
}

// recoverRenames finishes or reverts the renames a dying server left behind.
// It must run before the library is scanned: the scanner would take a file
// under a temporary or another spelling for a new one and drop the old row
// with its likes.
func (s *Service) recoverRenames(ctx context.Context) error {
	if s.root == "" {
		return nil
	}
	if fi, err := os.Stat(s.root); err != nil || !fi.IsDir() {
		return nil // not mounted: keep the intents
	}
	type intent struct {
		id           int64
		old, tmp, to string
		isDir        bool
	}
	// Newest first: a change of case can be one step of a larger move.
	rows, err := s.pool.Query(ctx, `SELECT id, old_path, temp_path, new_path, is_dir FROM cleanup_renames ORDER BY id DESC`)
	if err != nil {
		return err
	}
	var list []intent
	for rows.Next() {
		var i intent
		if err := rows.Scan(&i.id, &i.old, &i.tmp, &i.to, &i.isDir); err != nil {
			rows.Close()
			return err
		}
		list = append(list, i)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, i := range list {
		if err := s.recoverRename(ctx, i.old, i.tmp, i.to, i.isDir); err != nil {
			s.log.Error("library cleanup: an interrupted rename is left as it is", "from", i.old, "temporary", i.tmp, "to", i.to, "err", err)
			continue
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM cleanup_renames WHERE id = $1`, i.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) recoverRename(ctx context.Context, oldRel, tmpRel, newRel string, isDir bool) error {
	old, err := s.absOf(oldRel)
	if err != nil {
		return err
	}
	to, err := s.absOf(newRel)
	if err != nil {
		return err
	}
	if tmpRel != "" {
		tmp, err := s.absOf(tmpRel)
		if err != nil {
			return err
		}
		switch _, err := s.disk.Lstat(tmp); {
		case err == nil:
			// Stopped between the two steps: back to the old name, which the
			// database still has.
			if err := s.parentInside(tmp); err != nil {
				return err
			}
			if err := s.rename(tmp, old); err != nil {
				if !errors.Is(err, os.ErrExist) {
					return err
				}
				if err := s.rename(tmp, to); err != nil {
					return err
				}
			}
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	if s.inTrash(to) {
		return s.recoverDiscard(ctx, old, to)
	}
	// The database takes the spelling the disk has.
	hasOld, err := s.listed(old)
	if err != nil {
		return err
	}
	hasNew, err := s.listed(to)
	if err != nil || hasOld == hasNew {
		return err
	}
	now, other := to, old
	if hasOld {
		now, other = old, to
	}
	if isDir {
		return s.remapDir(ctx, other, now)
	}
	if err := s.remapBack(ctx, other, now); err != nil {
		return err
	}
	// Lyrics files follow their audio file, wherever it ended up.
	if importer.IsAudio(now) {
		s.moveLyrics(ctx, s.lyricsOf(other), now)
		s.moveLyrics(ctx, s.lyricsOf(now), now)
	}
	return nil
}

// remapDir points everything below the folder from at to, in one transaction.
func (s *Service) remapDir(ctx context.Context, from, to string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// starts_with takes "%" and "_" as they are; the separator keeps
	// "Album 2" out of "Album".
	move := func(table, column, from, to string) error {
		if _, err := tx.Exec(ctx, `UPDATE `+table+` SET `+column+` = $2::text || substr(`+column+`, length($1::text) + 1) WHERE starts_with(`+column+`, $1::text)`,
			from+"/", to+"/"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE `+table+` SET `+column+` = $2 WHERE `+column+` = $1`, from, to)
		return err
	}
	for _, c := range [][2]string{{"tracks", "path"}, {"tracks", "cover_path"}, {"albums", "cover_path"}, {"downloads", "import_dir"}, {"leftover_items", "import_dir"}} {
		if err := move(c[0], c[1], from, to); err != nil {
			return err
		}
	}
	// This one is below the library.
	if err := move("artist_files", "folder", s.relOf(from), s.relOf(to)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// --- folders of a run ------------------------------------------------------

// alignDirs prepares the folders of the target to of an item. A folder that is
// there in another case only is renamed, once per run: the first item that
// wants a spelling wins. It returns to with the folders spelled as on disk.
func (r *runner) alignDirs(ctx context.Context, itemID int64, to string) (string, error) {
	s := r.s
	rel, err := filepath.Rel(s.root, filepath.Dir(to))
	if err != nil || rel == "." {
		return to, err
	}
	parts := strings.Split(rel, string(filepath.Separator))
	dir := s.root
	for i, c := range parts {
		have, ok := s.diskName(dir, c)
		if !ok {
			return filepath.Join(dir, filepath.Join(parts[i:]...), filepath.Base(to)), nil
		}
		cur := filepath.Join(dir, have)
		key := strings.ToLower(cur)
		if have != c && !r.claimed[key] {
			if fi, err := s.disk.Lstat(cur); err == nil && fi.IsDir() {
				if err := r.recaseDir(ctx, itemID, cur, filepath.Join(dir, c)); err != nil {
					return "", err
				}
				cur = filepath.Join(dir, c)
			}
		}
		r.claimed[key] = true
		dir = cur
	}
	return filepath.Join(dir, filepath.Base(to)), nil
}

func (r *runner) recaseDir(ctx context.Context, itemID int64, from, to string) error {
	s := r.s
	// Each file of a blocked folder would wait again.
	if r.inUse[strings.ToLower(from)] {
		return errInUse
	}
	if !s.sameEntry(from, to) {
		return fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(to))
	}
	err := s.caseRename(ctx, from, to, true, func() error { return s.remapDir(context.WithoutCancel(ctx), from, to) })
	clear(s.lists) // every listing below has a new path
	if errors.Is(err, errInUse) {
		r.inUse[strings.ToLower(from)] = true
	}
	if err != nil {
		return err
	}
	r.record(itemID, "rename_dir", s.relOf(from), s.relOf(to), nil)
	r.moves++
	// Folders noted earlier in this run have the new spelling now.
	re := func(p string) string {
		if p == from || strings.HasPrefix(p, from+string(filepath.Separator)) {
			return to + p[len(from):]
		}
		return p
	}
	moved := map[string]map[string]bool{}
	for src, dsts := range r.moved {
		m := moved[re(src)]
		if m == nil {
			m = map[string]bool{}
			moved[re(src)] = m
		}
		for d := range dsts {
			m[re(d)] = true
		}
	}
	r.moved = moved
	covers := map[string]bool{}
	for d := range r.coverDirs {
		covers[re(d)] = true
	}
	r.coverDirs = covers
	return nil
}
