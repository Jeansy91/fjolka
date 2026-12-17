// Package imaging makes small square WebP versions of cover art with ffmpeg
// and keeps them on disk. A full-size cover can be several megabytes; the
// lists in the web app only need a thumbnail of a few kilobytes.
package imaging

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sizes are the edge lengths, in pixels, that can be requested.
var Sizes = []int{64, 128, 256, 512}

// ValidSize reports whether px is one of Sizes.
func ValidSize(px int) bool { return slices.Contains(Sizes, px) }

var errFailedRecently = errors.New("scaling failed recently")

// ErrUnavailable means ffmpeg or the cache directory is missing.
var ErrUnavailable = errors.New("image scaling unavailable")

type Service struct {
	ffmpeg string
	dir    string
	slots  chan struct{}
	log    *slog.Logger

	mu      sync.Mutex
	pending map[string]*call
	// failed remembers broken sources for a while, so a list full of them
	// doesn't start ffmpeg on every page load.
	failed map[string]time.Time
}

type call struct {
	done chan struct{}
	err  error
}

// New prepares the cache directory. Without ffmpeg or a directory the
// service reports itself unavailable and callers serve the original image.
func New(ffmpeg, dir string, workers int, log *slog.Logger) *Service {
	s := &Service{dir: dir, slots: make(chan struct{}, max(workers, 1)), log: log, pending: map[string]*call{}, failed: map[string]time.Time{}}
	if path, err := exec.LookPath(ffmpeg); err == nil {
		s.ffmpeg = path
	}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			log.Warn("cover cache disabled", "dir", dir, "err", err)
			s.dir = ""
		}
	}
	return s
}

// Available reports whether scaled images can be made.
func (s *Service) Available() bool { return s != nil && s.ffmpeg != "" && s.dir != "" }

// Source identifies an image: an image file, or an audio file with
// embedded art. Size and ModTime make sure a changed file gets new thumbnails.
type Source struct {
	Path    string
	ModTime time.Time
	Size    int64
}

func (s *Service) path(src Source, px int) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%d\x00%d", src.Path, src.ModTime.UnixNano(), src.Size)
	sum := hex.EncodeToString(h.Sum(nil))[:32]
	return filepath.Join(s.dir, sum[:2], sum[2:]+"-"+strconv.Itoa(px)+".webp")
}

// Scaled returns the path of a px×px WebP of src, creating it if needed.
// Concurrent requests for the same image wait for one ffmpeg run.
func (s *Service) Scaled(ctx context.Context, src Source, px int) (string, error) {
	if !s.Available() || !ValidSize(px) {
		return "", ErrUnavailable
	}
	out := s.path(src, px)
	if _, err := os.Stat(out); err == nil {
		return out, nil
	}

	s.mu.Lock()
	if t, ok := s.failed[out]; ok && time.Since(t) < 10*time.Minute {
		s.mu.Unlock()
		return "", errFailedRecently
	}
	if c, ok := s.pending[out]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return out, c.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	c := &call{done: make(chan struct{})}
	s.pending[out] = c
	s.mu.Unlock()

	c.err = s.make(ctx, src.Path, out, px)
	s.mu.Lock()
	delete(s.pending, out)
	if c.err != nil {
		s.failed[out] = time.Now()
	}
	s.mu.Unlock()
	close(c.done)
	return out, c.err
}

func (s *Service) make(reqCtx context.Context, src, out string, px int) error {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-reqCtx.Done():
		return reqCtx.Err()
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
		return err
	}
	tmp := out + ".tmp"
	size := strconv.Itoa(px)
	// Scale so the shorter side fits, then crop the middle to a square.
	filter := "scale=" + size + ":" + size + ":force_original_aspect_ratio=increase:flags=lanczos,crop=" + size + ":" + size
	// Not tied to the request: a finished thumbnail helps the next visitor.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-protocol_whitelist", "file,pipe",
		"-max_pixels", "50000000"} // decoder pixel limit against decompression bombs
	// The image2 demuxer reads "%d" in a name as a sequence pattern. The option
	// only exists for that demuxer (ffmpeg rejects it for audio files), so set
	// it just for image files whose name contains a '%'.
	switch strings.ToLower(filepath.Ext(src)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		if strings.Contains(src, "%") {
			args = append(args, "-pattern_type", "none")
		}
	}
	args = append(args, "-i", src, "-map", "0:v:0", "-frames:v", "1", "-vf", filter,
		"-c:v", "libwebp", "-quality", "82", "-f", "webp", tmp)
	cmd := exec.CommandContext(ctx, s.ffmpeg, args...) //nolint:gosec // fixed binary, no shell
	if b, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		s.log.Warn("cover scaling failed", "src", src, "err", err, "ffmpeg", string(b[:min(len(b), 512)]))
		return err
	}
	return os.Rename(tmp, out)
}

// JPEG converts an image to a baseline JPEG whose longer edge is at most
// maxPx (0 keeps the size). The image is passed to ffmpeg on its input, so
// nothing but the bytes is read. It serves covers that are written to files,
// where WebP thumbnails don't fit. Without ffmpeg it returns ErrUnavailable.
func (s *Service) JPEG(ctx context.Context, img []byte, maxPx int) ([]byte, error) {
	if s == nil || s.ffmpeg == "" {
		return nil, ErrUnavailable
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	filter := "format=yuvj420p"
	if maxPx > 0 {
		m := strconv.Itoa(maxPx)
		filter = "scale='min(" + m + ",iw)':'min(" + m + ",ih)':force_original_aspect_ratio=decrease:flags=lanczos," + filter
	}
	cmd := exec.CommandContext(ctx, s.ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-y", //nolint:gosec // fixed binary, no shell
		"-protocol_whitelist", "pipe", "-max_pixels", "50000000", "-i", "pipe:0", "-frames:v", "1", "-vf", filter,
		"-c:v", "mjpeg", "-q:v", "3", "-f", "image2pipe", "pipe:1")
	cmd.Stdin = bytes.NewReader(img)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(errb.String()[:min(errb.Len(), 256)]))
	}
	if out.Len() == 0 {
		return nil, errors.New("ffmpeg made no image")
	}
	return out.Bytes(), nil
}

// SniffType detects the image type from the first 512 bytes and reports
// whether it is one of the formats we handle: jpeg, png or webp.
func SniffType(b []byte) (string, bool) {
	t := http.DetectContentType(b[:min(len(b), 512)])
	switch t {
	case "image/jpeg", "image/png", "image/webp":
		return t, true
	}
	return "", false
}
