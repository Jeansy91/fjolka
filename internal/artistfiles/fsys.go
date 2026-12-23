package artistfiles

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
)

// All access to the music folder goes through an os.Root, so that no link can
// lead out of the library.

var errTooLarge = errors.New("file too large")

// file is a plain file of an artist folder.
type file struct {
	name string
	size int64
	mtim int64
}

// stamp changes when the file does, or another one takes its place.
func (f *file) stamp(folder string) string {
	return fmt.Sprintf("%s/%s:%d:%d", folder, f.name, f.size, f.mtim)
}

// listing is what an artist folder holds.
type listing struct {
	// nfo, primary and backdrop are nil when there is no such plain file.
	nfo, primary, backdrop *file
	// The has flags count anything of the name, also links and folders:
	// nothing is written over those.
	hasNFO, hasPrimary, hasBackdrop bool
	// audio is set when the folder itself holds audio files. A folder image
	// there is an album cover, so images are neither read nor written.
	audio bool
}

// list reads the folder dir (relative to root, with "/").
func list(root *os.Root, dir string) (listing, error) {
	var l listing
	d, err := root.Open(filepath.FromSlash(dir))
	if err != nil {
		return l, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return l, err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		if a.Name() < b.Name() {
			return -1
		}
		return 1
	})
	info := func(e fs.DirEntry) *file {
		if !e.Type().IsRegular() {
			return nil
		}
		fi, err := e.Info()
		if err != nil {
			return nil
		}
		return &file{name: e.Name(), size: fi.Size(), mtim: fi.ModTime().UnixNano()}
	}
	primaryRank, backdropRank := len(primaryStems), len(backdropStems)
	for _, e := range entries {
		name := e.Name()
		if name != "" && name[0] == '.' {
			continue
		}
		if IsNFO(name) {
			l.hasNFO = true
			if f := info(e); f != nil && (l.nfo == nil || name == nfoName) {
				l.nfo = f
			}
			continue
		}
		if e.Type().IsRegular() && importer.IsAudio(name) {
			l.audio = true
			continue
		}
		stem, ext := splitName(name)
		if !slices.Contains(imageExts, ext) {
			continue
		}
		if i := slices.Index(primaryStems, stem); i >= 0 {
			l.hasPrimary = true
			if f := info(e); f != nil && i < primaryRank {
				l.primary, primaryRank = f, i
			}
		}
		if i := slices.Index(backdropStems, stem); i >= 0 {
			l.hasBackdrop = true
			if f := info(e); f != nil && i < backdropRank {
				l.backdrop, backdropRank = f, i
			}
		}
	}
	return l, nil
}

// readFile returns the content of a regular file of at most limit bytes.
func readFile(root *os.Root, rel string, limit int64) ([]byte, error) {
	p := filepath.FromSlash(rel)
	fi, err := root.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, importer.ErrNotRegular
	}
	if fi.Size() > limit {
		return nil, errTooLarge
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) {
		return nil, importer.ErrNotRegular
	}
	return readLimited(f, limit)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errTooLarge
	}
	return b, nil
}

// imageExt is the extension that fits the content of a picture, "" if it is
// none Fjolka takes.
func imageExt(b []byte) string {
	switch http.DetectContentType(b) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	}
	return ""
}

// cacheName is the name a picture has in the artist cache, the same as
// package artistinfo gives its downloads.
func cacheName(b []byte, ext string) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:24] + ext
}

// storeCache puts a picture into the artist cache.
func storeCache(dir, name string, b []byte) error {
	p := filepath.Join(dir, name)
	if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
		// Young files are kept by the sweep of the artist info job.
		now := time.Now()
		_ = os.Chtimes(p, now, now)
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".local-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// writeNew creates the file dir/name with the content b. It never replaces
// anything: an existing name is os.ErrExist. The content is written under a
// hidden name first, so the file appears complete or not at all.
func writeNew(root *os.Root, dir, name string, b []byte) (*file, error) {
	var r [8]byte
	_, _ = rand.Read(r[:])
	tmp := filepath.Join(filepath.FromSlash(dir), ".fjolka-"+hex.EncodeToString(r[:])+".tmp")
	dst := filepath.Join(filepath.FromSlash(dir), name)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Remove(tmp) }() // gone already after a rename
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o644) // whatever the umask says
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if err := root.Link(tmp, dst); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, syscall.EROFS) {
			return nil, err
		}
		// No hard links here: check, then rename.
		if _, serr := root.Lstat(dst); serr == nil {
			return nil, os.ErrExist
		}
		if err := root.Rename(tmp, dst); err != nil {
			return nil, err
		}
	}
	fi, err := root.Lstat(dst)
	if err != nil {
		return nil, err
	}
	return &file{name: name, size: fi.Size(), mtim: fi.ModTime().UnixNano()}, nil
}

// writableDir reports why nothing can be written into dir, or nil.
func writableDir(dir string) error {
	const wOK = 2 // W_OK of access(2)
	return syscall.Access(dir, wOK)
}
