package cleanup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeansy91/fjolka/internal/importer"
)

// errOutside means a path leaves the library folder (also through a link).
var errOutside = errors.New("outside the library folder")

// absOf turns a path below the library, written with "/", into an absolute one.
// It refuses absolute paths, "..", NUL and the library folder itself.
func (s *Service) absOf(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", errOutside
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." || seg == "" {
			return "", errOutside
		}
	}
	p := filepath.Join(s.root, filepath.FromSlash(rel))
	if p == s.root || !importer.Under(s.root, p) {
		return "", errOutside
	}
	return p, nil
}

// relOf is the path below the library, with "/".
func (s *Service) relOf(abs string) string {
	rel, err := filepath.Rel(s.root, abs)
	if err != nil {
		return abs
	}
	return filepath.ToSlash(rel)
}

// parentInside checks that the folder of p, with links resolved, lies inside
// the library folder (also resolved). A symlinked folder pointing out of the
// library is refused.
func (s *Service) parentInside(p string) error {
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		return err
	}
	if !importer.Under(root, dir) {
		return errOutside
	}
	return nil
}

// regularFile checks that p is a regular file (no link, pipe, device or
// folder) inside the library.
func (s *Service) regularFile(p string) (os.FileInfo, error) {
	if !importer.Under(s.root, p) {
		return nil, errOutside
	}
	fi, err := s.disk.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, importer.ErrNotRegular
	}
	if err := s.parentInside(p); err != nil {
		return nil, err
	}
	return fi, nil
}

// moveFile moves a regular file without ever overwriting: a hard link is made
// (which refuses an existing name) and the old name removed; where links are
// not possible, a check followed by a rename.
func (s *Service) moveFile(src, dst string) error {
	defer s.forget(src, dst)
	if _, err := s.disk.Lstat(dst); err == nil {
		return fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(dst))
	}
	err := s.disk.Link(src, dst)
	switch {
	case err == nil:
		if rerr := s.disk.Remove(src); rerr != nil {
			_ = s.disk.Remove(dst)
			return rerr
		}
		return nil
	case errors.Is(err, os.ErrExist):
		return fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(dst))
	}
	if _, serr := s.disk.Lstat(dst); serr == nil {
		return fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(dst))
	}
	return s.disk.Rename(src, dst)
}

// moveInto is moveFile that creates the folder of dst first, inside the library.
func (s *Service) moveInto(src, dst string) error {
	if !importer.Under(s.root, dst) || !importer.Under(s.root, src) {
		return errOutside
	}
	if err := s.mkdirAll(filepath.Dir(dst)); err != nil {
		return err
	}
	if err := s.parentInside(dst); err != nil {
		return err
	}
	return s.moveFile(src, dst)
}

func (s *Service) mkdirAll(dir string) error {
	// Folders that get made change the listings above them.
	var made []string
	for d := dir; d != s.root && importer.Under(s.root, d); d = filepath.Dir(d) {
		if _, err := s.disk.Lstat(d); err == nil {
			break
		}
		made = append(made, d)
	}
	defer s.forget(made...)
	return s.disk.MkdirAll(dir, 0o755)
}

// removeEmptyParents removes dir and its parents while they are empty, never
// the library folder itself nor anything outside it.
func (s *Service) removeEmptyParents(dir string) {
	for dir != s.root && importer.Under(s.root, dir) {
		fi, err := s.disk.Lstat(dir)
		if err != nil || !fi.IsDir() {
			return
		}
		err = s.disk.Remove(dir)
		s.forget(dir)
		if err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}
