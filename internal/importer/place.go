package importer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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
	// Replace allows an existing regular file at Dst to be replaced. It is set
	// only for files an earlier, interrupted run of the same import wrote.
	Replace bool
	// Own, when set, is asked about the file that is at Dst right before it is
	// replaced; a file it doesn't recognise is left alone, as without Replace.
	Own func(os.FileInfo) bool
}

// replaceable reports whether the file at Dst may be replaced.
func (it Item) replaceable(fi os.FileInfo) bool {
	return it.Replace && fi.Mode().IsRegular() && (it.Own == nil || it.Own(fi))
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
// are complete moved to the final names, so a crash or an error never leaves
// a half written file under a real name. An existing file at a destination is
// an error and nothing is written, unless the item has Replace set (the file
// was written by an earlier run of the same import). A file that shows up at a
// destination while the items are written is never overwritten.
// It returns the number of files that were hard linked.
func Place(id int64, items []Item) (linked int, err error) {
	return PlaceWith(id, items, nil)
}

// PlaceWith is Place with a step in between: ready, when set, gets the
// temporary files (in the order of items) once all of them are complete and
// none has its final name yet. Renaming keeps a file's size and time, so what
// ready records about them recognises the placed files later. When it fails,
// nothing is placed.
func PlaceWith(id int64, items []Item, ready func(temps []string) error) (linked int, err error) {
	for _, it := range items {
		fi, err := os.Lstat(it.Dst)
		switch {
		case err != nil:
		case it.replaceable(fi):
		default:
			return 0, fmt.Errorf("%w: %s", os.ErrExist, it.Dst)
		}
	}
	var temps []string
	defer func() {
		if err != nil {
			for _, t := range temps {
				if t != "" {
					_ = os.Remove(t)
				}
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
			if fi, err := os.Lstat(it.Src); err == nil && fi.Mode().IsRegular() {
				if err := os.Link(it.Src, tmp); err == nil {
					linked++
					continue
				}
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
	if ready != nil {
		if err := ready(temps); err != nil {
			return 0, err
		}
	}
	for i, it := range items {
		// Asked again: the copies took a while. A free name is taken without
		// replacing, so nothing that appears now is overwritten.
		fi, serr := os.Lstat(it.Dst)
		replace := serr == nil && it.replaceable(fi)
		if err := moveInto(temps[i], it.Dst, replace); err != nil {
			return 0, err
		}
		temps[i] = "" // placed, nothing to clean up
	}
	temps = nil
	return linked, nil
}

// MoveNoReplace moves the file src to dst on the same file system. It never
// overwrites: when dst exists it fails with os.ErrExist and src stays.
func MoveNoReplace(src, dst string) error { return moveInto(src, dst, false) }

// moveInto makes tmp the file dst. Without replace it fails when dst exists,
// also when it was created a moment ago: a hard link is made, which refuses to
// overwrite, and the temporary name is removed. Where links are not possible
// it falls back to a check followed by a rename.
func moveInto(tmp, dst string, replace bool) error {
	if replace {
		if fi, err := os.Lstat(dst); err == nil && !fi.Mode().IsRegular() {
			return fmt.Errorf("%w: %s", os.ErrExist, dst)
		}
		return os.Rename(tmp, dst)
	}
	err := os.Link(tmp, dst)
	switch {
	case err == nil:
		return os.Remove(tmp)
	case errors.Is(err, os.ErrExist):
		return fmt.Errorf("%w: %s", os.ErrExist, dst)
	}
	if _, serr := os.Lstat(dst); serr == nil {
		return fmt.Errorf("%w: %s", os.ErrExist, dst)
	}
	return os.Rename(tmp, dst)
}

func copyFile(src, dst string) error {
	in, _, err := OpenRegular(src)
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
// placed audio file, unless a lyrics file is there already. Only a regular
// UTF-8 file of at most MaxLyricsBytes is taken over.
func CopyLyrics(src, dstAudio string, id int64) error {
	dst := strings.TrimSuffix(dstAudio, filepath.Ext(dstAudio)) + ".lrc"
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	b, err := readLyrics(src)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(dst), fmt.Sprintf(".fjolka-%d-%s", id, filepath.Base(dst)))
	if err := os.WriteFile(tmp, b, 0o644); err != nil { //nolint:gosec // library files must stay readable by players, Samba and the scanner
		_ = os.Remove(tmp)
		return err
	}
	if err := moveInto(tmp, dst, false); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// RemoveSource deletes the files a move took over and then the folders that
// are empty because of it, from the inside out. It stops at top: top itself is
// removed only when keepTop is false and it is empty, nothing above it is
// touched, and a folder with anything else in it stays. Files outside top are
// left alone.
func RemoveSource(top string, files []string, keepTop bool) {
	top = filepath.Clean(top)
	dirs := map[string]bool{}
	for _, f := range files {
		f = filepath.Clean(f)
		if f == top || !Under(top, f) {
			continue
		}
		if fi, err := os.Lstat(f); err != nil || fi.IsDir() {
			continue
		}
		_ = os.Remove(f)
		for d := filepath.Dir(f); Under(top, d); d = filepath.Dir(d) {
			dirs[d] = true
			if d == top {
				break
			}
		}
	}
	list := make([]string, 0, len(dirs))
	for d := range dirs {
		if d == top && keepTop {
			continue
		}
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	for _, d := range list {
		_ = os.Remove(d) // fails while something is left in it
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

// HasAudioIn reports whether dir itself (not its subfolders) holds an audio file.
func HasAudioIn(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && IsAudio(e.Name()) {
			return true
		}
	}
	return false
}
