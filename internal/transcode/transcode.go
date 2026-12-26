// Package transcode converts audio files with ffmpeg on the fly.
//
// A transcode is streamed to the listener while ffmpeg is still running, so
// playback starts after a fraction of a second. At the same time the output
// is written to a disk cache; the next request for the same file, format and
// bitrate is served from there with full Range support. The cache is kept
// under a size limit by deleting the least recently used files.
package transcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Format describes one output format.
type Format struct {
	Name        string
	ContentType string
	ext         string
	args        []string
	// DefaultBitrate is used when the client asks for none (kbit/s).
	DefaultBitrate int
}

var formats = map[string]Format{
	"opus": {Name: "opus", ContentType: "audio/ogg", ext: ".opus", args: []string{"-c:a", "libopus", "-vbr", "on", "-f", "ogg"}, DefaultBitrate: 128},
	"aac":  {Name: "aac", ContentType: "audio/aac", ext: ".aac", args: []string{"-c:a", "aac", "-f", "adts"}, DefaultBitrate: 192},
	"mp3":  {Name: "mp3", ContentType: "audio/mpeg", ext: ".mp3", args: []string{"-c:a", "libmp3lame", "-f", "mp3"}, DefaultBitrate: 192},
}

// Bitrates are the allowed values in kbit/s. Requests are rounded down to
// one of them, which keeps the number of cache variants small.
var Bitrates = []int{64, 96, 128, 160, 192, 256, 320}

// Lookup returns a format by name.
func Lookup(name string) (Format, bool) {
	f, ok := formats[name]
	return f, ok
}

// NormalizeBitrate maps a requested bitrate to an allowed one.
func NormalizeBitrate(f Format, kbps int) int {
	if kbps <= 0 {
		return f.DefaultBitrate
	}
	out := Bitrates[0]
	for _, b := range Bitrates {
		if b <= kbps {
			out = b
		}
	}
	return out
}

// Options configure a Service.
type Options struct {
	// FFmpeg is the ffmpeg binary, looked up in PATH if not absolute.
	FFmpeg string
	// CacheDir holds finished transcodes. Empty disables the cache.
	CacheDir string
	// CacheSize is the cache limit in bytes.
	CacheSize int64
	// Workers limits concurrent ffmpeg processes.
	Workers int
	Log     *slog.Logger
}

type Service struct {
	ffmpeg    string
	cacheDir  string
	cacheSize int64
	slots     chan struct{}
	// background caps the slots that background requests may hold, so that
	// one stays free for playback. With a single worker none can be kept.
	background     chan struct{}
	backgroundWait time.Duration // for both slots together
	// stallTimeout is how long one write to a background client may block.
	stallTimeout time.Duration
	createTemp   func(dir, pattern string) (*os.File, error)
	log          *slog.Logger

	mu       sync.Mutex
	evicting bool
}

// ErrUnavailable means ffmpeg was not found.
var ErrUnavailable = errors.New("transcoding unavailable: ffmpeg not found")

// ErrNoOutput means ffmpeg failed before producing any audio; nothing has
// been written to the client yet.
var ErrNoOutput = errors.New("transcoding produced no output")

// ErrBusy means a background request found no free slot in time; nothing has
// been written to the client.
var ErrBusy = errors.New("transcoding busy")

// New checks for ffmpeg and prepares the cache directory. A Service without
// ffmpeg is still returned; Available reports false and Serve fails.
func New(o Options) *Service {
	s := &Service{
		cacheDir: o.CacheDir, cacheSize: o.CacheSize, log: o.Log,
		slots:          make(chan struct{}, max(o.Workers, 1)),
		background:     make(chan struct{}, max(o.Workers-1, 1)),
		backgroundWait: 10 * time.Second,
		stallTimeout:   time.Minute,
		createTemp:     os.CreateTemp,
	}
	if path, err := exec.LookPath(o.FFmpeg); err == nil {
		s.ffmpeg = path
	} else {
		s.log.Warn("ffmpeg not found, transcoding disabled", "ffmpeg", o.FFmpeg, "err", err)
	}
	if s.cacheDir != "" {
		if err := os.MkdirAll(filepath.Join(s.cacheDir, "tmp"), 0o750); err != nil {
			s.log.Warn("transcode cache disabled", "dir", s.cacheDir, "err", err)
			s.cacheDir = ""
		} else {
			// Leftovers from an interrupted run.
			_ = os.RemoveAll(filepath.Join(s.cacheDir, "tmp"))
			_ = os.MkdirAll(filepath.Join(s.cacheDir, "tmp"), 0o750)
		}
	}
	return s
}

// Available reports whether ffmpeg was found.
func (s *Service) Available() bool { return s != nil && s.ffmpeg != "" }

// Request is one transcode.
type Request struct {
	Source  string // absolute path of the original file
	ModTime time.Time
	Size    int64
	Format  Format
	Bitrate int     // kbit/s, already normalized
	Start   float64 // seconds to skip; transcodes that start later aren't cached
	// Background marks work nobody is waiting to hear, such as a download. It
	// yields to playback and may fail with ErrBusy.
	Background bool
}

func (s *Service) cachePath(q Request) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%d\x00%d\x00%s\x00%d", q.Source, q.ModTime.UnixNano(), q.Size, q.Format.Name, q.Bitrate)
	sum := hex.EncodeToString(h.Sum(nil))
	return filepath.Join(s.cacheDir, sum[:2], sum[2:]+q.Format.ext)
}

// Serve writes the transcoded audio to w.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, q Request) error {
	if !s.Available() {
		return ErrUnavailable
	}
	cached := ""
	if s.cacheDir != "" && q.Start <= 0 {
		cached = s.cachePath(q)
		if f, err := os.Open(cached); err == nil { //nolint:gosec // path is derived from a hash inside the cache dir
			defer f.Close()
			now := time.Now()
			_ = os.Chtimes(cached, now, now) // marks it as recently used
			fi, err := f.Stat()
			if err != nil {
				return err
			}
			w.Header().Set("Content-Type", q.Format.ContentType)
			w.Header().Set("X-Transcode", "cache")
			http.ServeContent(w, r, "", fi.ModTime(), f)
			return nil
		}
	}

	release, err := s.acquire(r.Context(), q.Background)
	if err != nil {
		return err
	}
	defer release()
	return s.run(r.Context(), w, q, cached)
}

// acquire waits for a slot to run ffmpeg in and returns the function that
// frees it. Background work needs a background slot first, and gives up with
// ErrBusy after backgroundWait.
func (s *Service) acquire(ctx context.Context, background bool) (func(), error) {
	var timeout <-chan time.Time // nil: playback waits as long as it takes
	if background {
		timer := time.NewTimer(s.backgroundWait)
		defer timer.Stop()
		timeout = timer.C
		select {
		case s.background <- struct{}{}:
		case <-timeout:
			return nil, ErrBusy
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	releaseBackground := func() {
		if background {
			<-s.background
		}
	}
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots; releaseBackground() }, nil
	case <-timeout:
		releaseBackground()
		return nil, ErrBusy
	case <-ctx.Done():
		releaseBackground()
		return nil, ctx.Err()
	}
}

func (s *Service) run(ctx context.Context, w http.ResponseWriter, q Request, cached string) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if q.Start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(q.Start, 'f', 3, 64))
	}
	// Only local files and pipes: no network protocols, whatever a file says.
	args = append(args, "-protocol_whitelist", "file,pipe", "-i", q.Source, "-map", "0:a:0", "-vn", "-map_metadata", "-1", "-ac", "2", "-b:a", strconv.Itoa(q.Bitrate)+"k")
	args = append(args, q.Format.args...)
	args = append(args, "pipe:1")

	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, s.ffmpeg, args...) //nolint:gosec // fixed binary, arguments are not shell-interpreted
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	tmp := &cacheWriter{log: s.log}
	if cached != "" {
		if tmp.f, err = s.createTemp(filepath.Join(s.cacheDir, "tmp"), "t-*"); err != nil {
			s.log.Warn("transcode cache write failed", "err", err)
			tmp.f = nil
		}
	}
	defer tmp.drop()

	w.Header().Set("Content-Type", q.Format.ContentType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Transcode", "live")

	client := &flushWriter{w: w, rc: http.NewResponseController(w)}
	// Playback gets no write deadline: a paused player legitimately stops
	// reading. A stalled download must not keep its slot.
	if q.Background {
		client.timeout = s.stallTimeout
		// A kept-alive connection must not inherit the deadline.
		defer func() { _ = client.rc.SetWriteDeadline(time.Time{}) }()
	}
	var dst io.Writer = client
	if tmp.f != nil {
		dst = io.MultiWriter(client, tmp)
	}
	n, copyErr := io.Copy(dst, stdout)
	if copyErr != nil {
		cancel() // nobody drains the pipe anymore, ffmpeg would block on it
	}
	waitErr := cmd.Wait()
	if n == 0 && copyErr == nil && waitErr != nil && ctx.Err() == nil {
		s.log.Warn("transcode failed", "src", q.Source, "err", waitErr, "ffmpeg", stderr.String())
		return ErrNoOutput
	}
	if copyErr != nil || waitErr != nil {
		if copyErr == nil && ctx.Err() == nil {
			s.log.Warn("transcode failed", "src", q.Source, "err", waitErr, "ffmpeg", stderr.String())
		}
		return errors.Join(copyErr, waitErr)
	}
	if tmp.f != nil {
		if err := tmp.f.Close(); err != nil {
			s.log.Warn("transcode cache write failed", "err", err)
		} else if err := os.MkdirAll(filepath.Dir(cached), 0o750); err == nil && os.Rename(tmp.f.Name(), cached) == nil {
			go s.evict()
		}
		tmp.drop() // removes nothing after a successful rename
	}
	return nil
}

// cacheWriter writes the copy for the cache. It never fails, so that a full
// disk doesn't cut off the client: it drops the file instead.
type cacheWriter struct {
	f   *os.File // nil: nothing gets cached
	log *slog.Logger
}

func (c *cacheWriter) Write(p []byte) (int, error) {
	if c.f != nil {
		if _, err := c.f.Write(p); err != nil {
			c.log.Warn("transcode cache write failed", "err", err)
			c.drop()
		}
	}
	return len(p), nil
}

func (c *cacheWriter) drop() {
	if c.f != nil {
		_ = c.f.Close()
		_ = os.Remove(c.f.Name())
		c.f = nil
	}
}

// evict deletes the least recently used files until the cache is below
// 90 % of its limit. Only one eviction runs at a time.
func (s *Service) evict() {
	s.mu.Lock()
	if s.evicting {
		s.mu.Unlock()
		return
	}
	s.evicting = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.evicting = false
		s.mu.Unlock()
	}()

	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	var files []entry
	var total int64
	tmpDir := filepath.Join(s.cacheDir, "tmp")
	_ = filepath.WalkDir(s.cacheDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries
		}
		if d.IsDir() {
			if p == tmpDir {
				return filepath.SkipDir
			}
			return nil
		}
		if fi, err := d.Info(); err == nil {
			files = append(files, entry{p, fi.Size(), fi.ModTime()})
			total += fi.Size()
		}
		return nil
	})
	if total <= s.cacheSize {
		return
	}
	slices.SortFunc(files, func(a, b entry) int { return a.mod.Compare(b.mod) })
	target := s.cacheSize / 10 * 9
	removed := 0
	for _, f := range files {
		if total <= target {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
			removed++
		}
	}
	s.log.Info("transcode cache trimmed", "removed", removed, "bytes", total)
}

// flushWriter pushes each chunk to the client right away, so playback can
// start before ffmpeg is done.
type flushWriter struct {
	w       io.Writer
	rc      *http.ResponseController
	timeout time.Duration // per chunk, 0: none
}

func (f *flushWriter) Write(p []byte) (int, error) {
	if f.timeout > 0 {
		// Not every ResponseWriter supports deadlines.
		_ = f.rc.SetWriteDeadline(time.Now().Add(f.timeout))
	}
	n, err := f.w.Write(p)
	if err == nil {
		if ferr := f.rc.Flush(); !errors.Is(ferr, http.ErrNotSupported) {
			err = ferr
		}
	}
	return n, err
}

// limitedBuffer keeps the first 2 KiB of ffmpeg's error output for logs.
type limitedBuffer struct{ b []byte }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := 2048 - len(l.b); room > 0 {
		l.b = append(l.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string { return string(l.b) }
