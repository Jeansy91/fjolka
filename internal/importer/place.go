package importer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Import modes.
const (
	ModeMove     = "move"
	ModeCopy     = "copy"
	ModeHardlink = "hardlink"
)

// ValidMode reports whether m is an import mode.
func ValidMode(m string) bool { return m == ModeMove || m == ModeCopy || m == ModeHardlink }

// ErrNotWritable means the library folder can't be written to.
var ErrNotWritable = errors.New("the library folder is not writable")

// ErrNoLibrary means the library folder doesn't exist.
var ErrNoLibrary = errors.New("the library folder does not exist")

// CheckWritable tries to create and remove a file in dir.
func CheckWritable(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return ErrNoLibrary
	}
	f, err := os.CreateTemp(dir, ".fjolka-write-test-*")
	if err != nil {
		return ErrNotWritable
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// Item is one file to place.
type Item struct {
	// Src is the downloaded file, Dst the final path in the library.
	Src, Dst string
	// Tags are written to the copy; nil leaves the file's tags alone.
	Tags map[string][]string
	// Link says the file may be hard linked when tags need no change and
	// source and target share a file system; otherwise it is copied.
	Link bool
}

// TempName is the hidden name an item is written under until all items are
// complete. The scanner ignores names with a leading dot. The extension stays,
// because tag libraries decide by it.
func TempName(dst string, id int64) string {
	return filepath.Join(filepath.Dir(dst), fmt.Sprintf(".fjolka-%d-%s", id, filepath.Base(dst)))
}

// CleanTemp removes leftovers of an earlier, interrupted run of an import.
func CleanTemp(dir string, id int64) {
	matches, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf(".fjolka-%d-*", id)))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

// Place writes all items below their folders. Each file is written under a
// temporary name next to its destination, tagged, and only when all of them
// are complete renamed to the final names, so a crash or an error never
// leaves a half written file under a real name. With replace set, files that
// exist at a destination are replaced (the repeated run of an interrupted
// import); otherwise an existing file is an error and nothing is written.
// It returns the number of files that were hard linked.
func Place(id int64, items []Item, replace bool) (linked int, err error) {
	for _, it := range items {
		if !replace {
			if _, err := os.Lstat(it.Dst); err == nil {
				return 0, fmt.Errorf("%w: %s", os.ErrExist, it.Dst)
			}
		}
	}
	var temps []string
	defer func() {
		if err != nil {
			for _, t := range temps {
				_ = os.Remove(t)
			}
		}
	}()
	dirs := map[string]bool{}
	for _, it := range items {
		dir := filepath.Dir(it.Dst)
		if !dirs[dir] {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return 0, err
			}
			CleanTemp(dir, id)
			dirs[dir] = true
		}
	}
	for _, it := range items {
		tmp := TempName(it.Dst, id)
		temps = append(temps, tmp)
		if it.Link && it.Tags == nil {
			if err := os.Link(it.Src, tmp); err == nil {
				linked++
				continue
			}
			// Another file system, or links aren't allowed: copy.
		}
		if err := copyFile(it.Src, tmp); err != nil {
			return 0, fmt.Errorf("copy %s: %w", filepath.Base(it.Src), err)
		}
		if it.Tags != nil {
			if err := WriteTags(tmp, it.Tags); err != nil {
				return 0, fmt.Errorf("tag %s: %w", filepath.Base(it.Dst), err)
			}
		}
	}
	for i, it := range items {
		if err := os.Rename(temps[i], it.Dst); err != nil {
			return 0, err
		}
		temps[i] = "" // placed, nothing to clean up
	}
	temps = nil
	return linked, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) //nolint:gosec // library files must stay readable by players, Samba and the scanner
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close %s: %w", dst, err)
	}
	return nil
}

// CopyLyrics copies the .lrc file that came with a download next to the
// placed audio file, unless a lyrics file is there already.
func CopyLyrics(src, dstAudio string, id int64) error {
	dst := strings.TrimSuffix(dstAudio, filepath.Ext(dstAudio)) + ".lrc"
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(dst), fmt.Sprintf(".fjolka-%d-%s", id, filepath.Base(dst)))
	if err := copyFile(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// RemoveSource deletes imported source files and, for a download folder
// without audio left, the folder with whatever else it holds. It never
// deletes root itself when keepRoot is set (the folder all downloads are in).
func RemoveSource(root string, files []string, keepRoot bool) {
	for _, f := range files {
		_ = os.Remove(f)
	}
	fi, err := os.Stat(root)
	if err != nil || !fi.IsDir() || keepRoot {
		return
	}
	left := false
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && IsAudio(d.Name()) {
			left = true
			return filepath.SkipAll
		}
		return nil
	})
	if !left {
		_ = os.RemoveAll(root)
	}
}

// Under reports whether p is dir or inside it.
func Under(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// HasAudio reports whether dir holds an audio file (not looking into
// folders whose name is hidden).
func HasAudio(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != dir && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && !strings.HasPrefix(d.Name(), ".") && IsAudio(d.Name()) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
