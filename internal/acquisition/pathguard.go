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
// leads out, or a sibling such as /downloads2, is refused. Only the returned
// path may be used for file access.
func within(roots []string, p string) (string, error) {
	if len(roots) == 0 {
		return "", ErrNoDownloadsDir
	}
	clean, err := resolvePath(p)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		base, err := resolvePath(root)
		if err != nil {
			continue
		}
		prefix := base
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}
		if clean == base || strings.HasPrefix(clean, prefix) {
			return clean, nil
		}
	}
	return "", ErrOutsideDownloads{Dirs: roots}
}
