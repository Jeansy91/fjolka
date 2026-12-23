// Package coverfile finds and reads the image the cover endpoint serves for
// an album: the stored cover in the artwork cache directory (downloaded or
// retouched) if there is one, else the folder image in the music folder, else
// the art embedded in an audio file. The cover endpoint, cover retouch and
// cover check share it, so the latter two look at exactly what listeners see.
package coverfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.senan.xyz/taglib"
)

var (
	// ErrNoCover means the album has no cover image to work on.
	ErrNoCover = errors.New("album has no cover")
	// ErrTooLarge means the cover is bigger than MaxRead.
	ErrTooLarge = errors.New("cover is larger than 20 MiB")
)

// MaxRead limits the size of a cover read from disk.
const MaxRead = 20 << 20

// Kind says where a cover comes from.
type Kind string

const (
	// KindStored is a file in the artwork cache directory (online or retouched).
	KindStored Kind = "stored"
	// KindLocal is an image file in the music folder.
	KindLocal Kind = "local"
	// KindEmbedded is a picture inside an audio file in the music folder.
	KindEmbedded Kind = "embedded"
)

// Locator knows the two directories covers live in.
type Locator struct {
	// CacheDir is the artwork cache directory; "" if there is none.
	CacheDir string
	// MusicDir is the library root, ideally absolute.
	MusicDir string
}

// File is the file a cover is read from.
type File struct {
	Kind Kind
	// Path is the image file, or for KindEmbedded the audio file holding the art.
	Path    string
	Size    int64
	ModTime time.Time
}

// CachePath returns the path of a stored cover by file name, or "".
func (l Locator) CachePath(name string) string {
	if l.CacheDir == "" || name == "" {
		return ""
	}
	return filepath.Join(l.CacheDir, filepath.Base(name))
}

// LibraryPath checks that a path from the database lies inside the music
// folder. The check is lexical on purpose: symlinks inside the library that
// point elsewhere (a common setup) keep working.
func (l Locator) LibraryPath(p string) (string, bool) {
	if l.MusicDir == "" || p == "" {
		return "", false
	}
	rel, err := filepath.Rel(l.MusicDir, filepath.Clean(p))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.Join(l.MusicDir, rel), true
}

// IsImage reports whether a cover_path is an image file, not an audio file
// with embedded art.
func IsImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

// Find returns the file the album's cover comes from, without reading it.
// artPath is albums.art_path (a name in the cache dir), local is
// albums.cover_path. It returns ErrNoCover when there is nothing to read; in
// the music folder only regular files count, see statLibraryFile.
func (l Locator) Find(artPath, local string) (File, error) {
	if p := l.CachePath(artPath); p != "" {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return File{Kind: KindStored, Path: p, Size: fi.Size(), ModTime: fi.ModTime()}, nil
		}
	}
	p, ok := l.LibraryPath(local)
	if !ok {
		return File{}, ErrNoCover
	}
	fi, err := l.statLibraryFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, ErrNoCover
	}
	if err != nil {
		return File{}, err
	}
	f := File{Kind: KindEmbedded, Path: p, Size: fi.Size(), ModTime: fi.ModTime()}
	if IsImage(p) {
		f.Kind = KindLocal
	}
	return f, nil
}

// statLibraryFile stats a file inside the music folder (already confined by
// LibraryPath). Only regular files qualify. A symlink is followed only if its
// final target is still inside the music folder, so a planted
// "cover.jpg -> /etc/passwd" is never served. A refused file is ErrNoCover.
func (l Locator) statLibraryFile(p string) (os.FileInfo, error) {
	li, err := os.Lstat(p) //nolint:gosec // confined to the music folder by LibraryPath
	if err != nil {
		return nil, err
	}
	if li.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, err
		}
		base, err := filepath.EvalSymlinks(l.MusicDir)
		if err != nil {
			return nil, err
		}
		if rel, err := filepath.Rel(base, target); err != nil || !filepath.IsLocal(rel) {
			return nil, ErrNoCover
		}
	}
	fi, err := os.Stat(p) //nolint:gosec // see above
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrNoCover
	}
	return fi, nil
}

// Read returns the image bytes of f.
func (l Locator) Read(f File) ([]byte, error) {
	if f.Kind != KindEmbedded {
		b, err := readLimited(f.Path)
		if errors.Is(err, os.ErrNotExist) && f.Kind == KindLocal {
			return nil, ErrNoCover
		}
		return b, err
	}
	b, err := taglib.ReadImage(f.Path)
	if err != nil || len(b) == 0 {
		return nil, ErrNoCover
	}
	if len(b) > MaxRead {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Load reads the cover image of an album, see Find.
func (l Locator) Load(artPath, local string) ([]byte, error) {
	f, err := l.Find(artPath, local)
	if err != nil {
		return nil, err
	}
	return l.Read(f)
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // artwork cache or confined to the music folder
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxRead+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxRead {
		return nil, ErrTooLarge
	}
	return b, nil
}
