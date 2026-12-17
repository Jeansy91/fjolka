package importer

import (
	"errors"
	"io"
	"os"
	"unicode/utf8"
)

// Limits for the small files that come with a download.
const (
	// MaxLyricsBytes is the largest .lrc file the importer takes over.
	MaxLyricsBytes = 1 << 20
	// maxImageBytes is the largest cover image of a download.
	maxImageBytes = 20 << 20
)

// ErrNotRegular means a path is a link, pipe, device or folder where a plain
// file is expected.
var ErrNotRegular = errors.New("not a regular file")

// OpenRegular opens a regular file. Links, pipes, devices and folders are
// refused, also when they change between the check and the open.
func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, ErrNotRegular
	}
	f, err := os.Open(path) //nolint:gosec // checked above and below
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		_ = f.Close()
		return nil, nil, ErrNotRegular
	}
	return f, st, nil
}

// readLyrics reads a .lrc file: a regular file, at most MaxLyricsBytes, valid UTF-8.
func readLyrics(path string) ([]byte, error) {
	f, st, err := OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.Size() > MaxLyricsBytes {
		return nil, errors.New("lyrics file too large")
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxLyricsBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxLyricsBytes {
		return nil, errors.New("lyrics file too large")
	}
	if !utf8.Valid(b) {
		return nil, errors.New("lyrics file is not UTF-8")
	}
	return b, nil
}
