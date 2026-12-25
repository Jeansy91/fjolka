// Rewriting the tags of a file. On a network mount every request costs a round
// trip, so the file is copied to a local disk once, in large blocks, edited and
// checked there, and written back once.
package cleanup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
)

const (
	// copyBlock is the size of the blocks files are copied in.
	copyBlock = 1 << 20
	// workPrefix starts the names of the folders in the temporary folder.
	workPrefix = "fjolka-edit-"
)

var errChanged = errors.New("the file changed while it was rewritten, it was left as it was")

// writeError marks a copy that failed on the side of the destination.
type writeError struct{ error }

func (e writeError) Unwrap() error { return e.error }

// workFile is a library file that is about to be rewritten.
type workFile struct {
	path string
	// fi is the file as it was before it was read.
	fi os.FileInfo
	// dir holds the local copy; both are "" when there is none.
	dir, local string
}

// read is the file to read tags and properties from.
func (w *workFile) read() string {
	if w.local != "" {
		return w.local
	}
	return w.path
}

// close removes the local copy.
func (w *workFile) close() {
	if w.dir != "" {
		_ = os.RemoveAll(w.dir)
	}
	w.dir, w.local = "", ""
}

// openWork checks the file at path and copies it to the temporary folder. When
// that folder can't be used (full, not writable), there is no copy and the file
// is worked on where it is.
func (s *Service) openWork(ctx context.Context, path string) (*workFile, error) {
	fi, err := s.regularFile(path)
	if err != nil {
		return nil, err
	}
	w := &workFile{path: path, fi: fi}
	if s.tempDir != "" {
		err = os.MkdirAll(s.tempDir, 0o700)
	}
	if err == nil {
		w.dir, err = os.MkdirTemp(s.tempDir, workPrefix+"*")
	}
	if err != nil {
		s.log.Warn("library cleanup: no temporary folder, working in the library", "err", err)
		return w, nil
	}
	// The extension says what kind of file it is.
	local := filepath.Join(w.dir, "audio"+filepath.Ext(path))
	n, err := copyBlocks(ctx, path, local, 0o600, false)
	var we writeError
	switch {
	case errors.As(err, &we):
		s.log.Warn("library cleanup: could not copy to the temporary folder, working in the library", "err", err)
		w.close()
		return w, nil
	case err != nil:
		w.close()
		return nil, err
	case n != fi.Size():
		w.close()
		return nil, errChanged
	}
	w.local = local
	return w, nil
}

// cleanTempDir removes the copies a server that died left behind. Only a folder
// of our own is looked at: the system's temporary folder is shared.
func (s *Service) cleanTempDir() {
	if s.tempDir == "" {
		return
	}
	entries, _ := os.ReadDir(s.tempDir)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), workPrefix) {
			_ = os.RemoveAll(filepath.Join(s.tempDir, e.Name()))
		}
	}
}

// hiddenName is the name a file is written under next to the original.
func (r *runner) hiddenName(path string) string {
	return filepath.Join(filepath.Dir(path), fmt.Sprintf(".fjolka-%d-%s", r.runID, filepath.Base(path)))
}

// rewriteFile replaces the tags of the file of w by tags: the file is edited in
// a local copy (one tag container, no repeats), checked, written under a hidden
// name next to the original and renamed over it. A failure leaves the original
// untouched. commit, when set, is called right before the rename, and what it
// returns when the rename fails.
func (r *runner) rewriteFile(ctx context.Context, w *workFile, tags map[string][]string, commit func() func()) error {
	s := r.s
	path, tmp := w.path, r.hiddenName(w.path)
	perm := w.fi.Mode().Perm() | 0o600
	ok := false
	// Only what this call created is removed.
	created := false
	defer func() {
		if created && !ok {
			_ = os.Remove(tmp)
		}
	}()
	if w.local != "" {
		if err := editTags(w.local, tags); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The temporary folder may be full: try it where the file is.
			s.log.Debug("library cleanup: editing the local copy failed, working in the library", "file", s.relOf(path), "err", err)
			w.close()
		}
	}
	if w.local != "" {
		st, err := os.Stat(w.local)
		if err != nil {
			return err
		}
		if _, err := copyBlocks(ctx, w.local, tmp, perm, true); err != nil {
			return err
		}
		created = true
		if got, err := os.Stat(tmp); err != nil || got.Size() != st.Size() {
			return fmt.Errorf("%w (size)", errVerify)
		}
	} else {
		if _, err := copyBlocks(ctx, path, tmp, perm, true); err != nil {
			return err
		}
		created = true
		if err := editTags(tmp, tags); err != nil {
			return err
		}
	}
	if s.replaceHook != nil {
		s.replaceHook(path)
	}
	if now, err := s.regularFile(path); err != nil {
		return err
	} else if now.Size() != w.fi.Size() || !now.ModTime().Equal(w.fi.ModTime()) {
		return errChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	abort := func() {}
	if commit != nil {
		abort = commit()
	}
	if err := os.Rename(tmp, path); err != nil {
		abort()
		return err
	}
	ok = true
	if st, err := os.Stat(path); err == nil {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE tracks SET size = $2, mtime_us = $3 WHERE path = $1`, path, st.Size(), st.ModTime().UnixMicro())
	}
	return nil
}

// editTags writes tags into the file and checks what was written: the tags, one
// tag container, the same length.
func editTags(path string, tags map[string][]string) error {
	props, perr := taglib.ReadProperties(path)
	if err := importer.WriteTags(path, tags); err != nil {
		return err
	}
	got, err := taglib.ReadTags(path)
	if err != nil {
		return err
	}
	for k, want := range tags {
		if !slices.Equal(valuesOf(got, k), want) {
			return fmt.Errorf("%w (%s)", errVerify, k)
		}
	}
	if rep, err := importer.InspectTagsOf(path, got); err != nil || !rep.Clean() {
		return fmt.Errorf("%w (tag containers)", errVerify)
	}
	if p2, err := taglib.ReadProperties(path); perr == nil && (err != nil || p2.Length != props.Length) {
		return fmt.Errorf("%w (length)", errVerify)
	}
	return nil
}

// copyBlocks copies src to a new file dst (which must not exist) in large
// blocks and returns the size. It stops when ctx is cancelled. A failure leaves
// no dst behind.
func copyBlocks(ctx context.Context, src, dst string, perm os.FileMode, sync bool) (n int64, err error) {
	in, _, err := importer.OpenRegular(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) //nolint:gosec // library files keep their mode
	if err != nil {
		return 0, writeError{err}
	}
	defer func() {
		if cerr := out.Close(); err == nil && cerr != nil {
			err = writeError{cerr}
		}
		if err != nil {
			_ = os.Remove(dst)
		}
	}()
	// io.Copy would hand the work to the files, which fall back to blocks of
	// 32 KB on many mounts.
	buf := make([]byte, copyBlock)
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		got, rerr := io.ReadFull(in, buf)
		if got > 0 {
			if _, err := out.Write(buf[:got]); err != nil {
				return n, writeError{err}
			}
			n += int64(got)
		}
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			break
		}
		if rerr != nil {
			return n, rerr
		}
	}
	if sync {
		if err := out.Sync(); err != nil {
			return n, writeError{err}
		}
	}
	return n, nil
}
