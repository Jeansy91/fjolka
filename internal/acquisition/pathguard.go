package acquisition

import (
	"errors"
	"path/filepath"
	"strings"
)

// ErrNoDownloadsDir means no downloads folder is configured, so nothing is imported.
var ErrNoDownloadsDir = errors.New("no downloads folder is configured")

// ErrOutsideDownloads means a path is not inside any of the downloads folders.
type ErrOutsideDownloads struct{ Dirs []string }

func (e ErrOutsideDownloads) Error() string {
	return "the path must be inside one of the downloads folders: " + strings.Join(e.Dirs, ", ")
}

// SplitDirs splits a list of folders separated like PATH and drops empty entries.
func SplitDirs(list string) []string {
	var out []string
	for _, d := range filepath.SplitList(list) {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// resolvePath makes p absolute and clean and follows symbolic links. A part
// that does not exist yet stays as it is, below its deepest existing folder.
func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", err
	}
	rest := ""
	for cur := abs; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// within returns p cleaned, absolute and with symbolic links resolved, when it
// is one of the roots or below one. Anything else, like "..", a link that
// leads out, or a sibling such as /downloads2, is refused.
func within(roots []string, p string) (string, error) {
	root, rel, err := withinRoot(roots, p)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, rel), nil
}

// withinRoot is like within, but returns the resolved root that contains p and
// the path of p relative to it ("." for the root itself). Use it with os.OpenRoot
// to access files without handing a user-derived absolute path to the os package.
func withinRoot(roots []string, p string) (root, rel string, err error) {
	if len(roots) == 0 {
		return "", "", ErrNoDownloadsDir
	}
	clean, err := resolvePath(p)
	if err != nil {
		return "", "", err
	}
	for _, r := range roots {
		base, err := resolvePath(r)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, clean)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return base, rel, nil
	}
	return "", "", ErrOutsideDownloads{Dirs: roots}
}
