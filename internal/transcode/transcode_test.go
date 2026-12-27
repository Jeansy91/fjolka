package transcode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/testaudio"
)

func newService(t *testing.T, size int64) (*Service, string) {
	t.Helper()
	cache := t.TempDir()
	s := New(Options{FFmpeg: "ffmpeg", CacheDir: cache, CacheSize: size, Workers: 2, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if !s.Available() {
		t.Skip("ffmpeg not installed")
	}
	return s, cache
}

func request(t *testing.T, path, format string, kbps int, start float64) Request {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := Lookup(format)
	if !ok {
		t.Fatalf("unknown format %s", format)
	}
	return Request{Source: path, ModTime: fi.ModTime(), Size: fi.Size(), Format: f, Bitrate: NormalizeBitrate(f, kbps), Start: start}
}

func serve(t *testing.T, s *Service, q Request, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	if err := s.Serve(w, r, q); err != nil {
		t.Fatal(err)
	}
	return w
}

func cacheFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(filepath.Dir(p)) != "tmp" {
			n++
		}
		return nil
	})
	return n
}

func TestServeLiveThenCached(t *testing.T) {
	s, cache := newService(t, 1<<30)
	src := filepath.Join(t.TempDir(), "a.flac")
	testaudio.Write(t, src, map[string]string{"title": "A"})

	q := request(t, src, "opus", 100, 0)
	if q.Bitrate != 96 {
		t.Fatalf("bitrate %d, want 96", q.Bitrate)
	}
	live := serve(t, s, q, nil)
	if live.Header().Get("X-Transcode") != "live" || live.Header().Get("Content-Type") != "audio/ogg" {
		t.Fatalf("headers %v", live.Header())
	}
	if !bytes.HasPrefix(live.Body.Bytes(), []byte("OggS")) {
		t.Fatalf("not an ogg stream: % x", live.Body.Bytes()[:min(8, live.Body.Len())])
	}
	if cacheFiles(t, cache) != 1 {
		t.Fatal("transcode was not cached")
	}

	cached := serve(t, s, q, map[string]string{"Range": "bytes=0-3"})
	if cached.Header().Get("X-Transcode") != "cache" || cached.Code != http.StatusPartialContent || cached.Body.String() != "OggS" {
		t.Fatalf("cached: %d %v %q", cached.Code, cached.Header(), cached.Body.String())
	}
	full := serve(t, s, q, nil)
	if !bytes.Equal(full.Body.Bytes(), live.Body.Bytes()) {
		t.Fatal("cached file differs from the live stream")
	}

	// A transcode that starts later is never cached.
	later := serve(t, s, request(t, src, "mp3", 0, 0.5), nil)
	if later.Header().Get("X-Transcode") != "live" || later.Body.Len() == 0 {
		t.Fatalf("start offset: %v, %d bytes", later.Header(), later.Body.Len())
	}
	if cacheFiles(t, cache) != 1 {
		t.Fatal("offset transcode must not be cached")
	}
}

func TestServeBrokenFile(t *testing.T) {
	s, cache := newService(t, 1<<30)
	src := filepath.Join(t.TempDir(), "broken.mp3")
	if err := os.WriteFile(src, []byte("not audio at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	err := s.Serve(w, httptest.NewRequest(http.MethodGet, "/", nil), request(t, src, "aac", 0, 0))
	if !errors.Is(err, ErrNoOutput) {
		t.Fatalf("err = %v, want ErrNoOutput", err)
	}
	if w.Body.Len() != 0 || cacheFiles(t, cache) != 0 {
		t.Fatal("broken transcode wrote output")
	}
}

func assertFree(t *testing.T, s *Service) {
	t.Helper()
	if len(s.slots) != 0 || len(s.background) != 0 {
		t.Fatalf("slots in use: %d, background: %d", len(s.slots), len(s.background))
	}
}

func TestBackgroundLeavesSlotForPlayback(t *testing.T) {
	s, _ := newService(t, 1<<30)
	s.backgroundWait = 10 * time.Millisecond
	ctx := context.Background()

	download, err := s.acquire(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.acquire(ctx, true); !errors.Is(err, ErrBusy) {
		t.Fatalf("second background: err = %v, want ErrBusy", err)
	}
	playback, err := s.acquire(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	playback()
	download()
	assertFree(t, s)
}

func TestBackgroundBusy(t *testing.T) {
	s, _ := newService(t, 1<<30)
	s.backgroundWait = 10 * time.Millisecond
	src := filepath.Join(t.TempDir(), "a.flac")
	testaudio.Write(t, src, nil)
	q := request(t, src, "opus", 96, 0)
	q.Background = true
	r := httptest.NewRequest(http.MethodGet, "/", nil)

	// Playback holds every slot.
	s.slots <- struct{}{}
	s.slots <- struct{}{}
	w := httptest.NewRecorder()
	if err := s.Serve(w, r, q); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if w.Body.Len() != 0 || len(w.Header()) != 0 {
		t.Fatalf("busy request wrote: %v, %d bytes", w.Header(), w.Body.Len())
	}
	if len(s.background) != 0 {
		t.Fatal("background slot not released")
	}

	// A client that goes away is not reported as busy.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.backgroundWait = time.Hour
	if err := s.Serve(httptest.NewRecorder(), r.WithContext(ctx), q); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	<-s.slots
	<-s.slots
	assertFree(t, s)

	if live := serve(t, s, q, nil); live.Header().Get("X-Transcode") != "live" {
		t.Fatalf("headers %v", live.Header())
	}
	assertFree(t, s)

	// What is cached needs no slot.
	s.background <- struct{}{}
	s.slots <- struct{}{}
	s.slots <- struct{}{}
	s.backgroundWait = 10 * time.Millisecond
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	cached := httptest.NewRecorder()
	if err := s.Serve(cached, r, q); err != nil || cached.Header().Get("X-Transcode") != "cache" {
		t.Fatalf("cached while busy: %v %v", err, cached.Header())
	}
}

func TestEvict(t *testing.T) {
	s, cache := newService(t, 1)
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		src := filepath.Join(dir, name+".wav")
		testaudio.Write(t, src, nil)
		serve(t, s, request(t, src, "mp3", 128, 0), nil)
	}
	// evict returns at once while one started by serve is running, which may
	// not have seen the last file.
	for deadline := time.Now().Add(5 * time.Second); cacheFiles(t, cache) != 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		s.evict()
	}
	if n := cacheFiles(t, cache); n != 0 {
		t.Fatalf("%d files left after eviction", n)
	}
}

// writeNoise creates a file whose transcodes are far larger than a pipe or
// socket buffer.
func writeNoise(t *testing.T, seconds int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "noise.wav")
	src := fmt.Sprintf("anoisesrc=duration=%d:sample_rate=48000", seconds)
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", src, path).CombinedOutput(); err != nil { //nolint:gosec // test input
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return path
}

func TestCacheWriteFailure(t *testing.T) {
	s, cache := newService(t, 1<<30)
	q := request(t, writeNoise(t, 30), "mp3", 320, 0)
	want := serve(t, s, q, nil).Body.Bytes()
	if err := os.Remove(s.cachePath(q)); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	// A read-only file stands in for a full disk: every write fails.
	s.createTemp = func(dir, pattern string) (*os.File, error) {
		f, err := os.CreateTemp(dir, pattern)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
		return os.Open(f.Name())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	err := s.Serve(w, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx), q)
	if err != nil || ctx.Err() != nil {
		t.Fatalf("err = %v, ctx: %v", err, ctx.Err())
	}
	if !bytes.Equal(w.Body.Bytes(), want) {
		t.Fatalf("stream has %d bytes, want %d", w.Body.Len(), len(want))
	}
	if n := strings.Count(logs.String(), "transcode cache write failed"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, logs.String())
	}
	left, err := os.ReadDir(filepath.Join(cache, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if cacheFiles(t, cache) != 0 || len(left) != 0 {
		t.Fatalf("cache files: %d, tmp files: %d", cacheFiles(t, cache), len(left))
	}
	assertFree(t, s)
}

// stall serves q to a client that sends its request and never reads. done is
// closed when Serve returns; hangUp disconnects the client.
func stall(t *testing.T, s *Service, q Request) (done <-chan struct{}, hangUp func()) {
	t.Helper()
	served := make(chan struct{})
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(served)
		_ = s.Serve(w, r, q)
	}))
	// Small socket buffers, so that writes block soon.
	ts.Config.ConnState = func(c net.Conn, state http.ConnState) {
		if tcp, ok := c.(*net.TCPConn); ok && state == http.StateNew {
			_ = tcp.SetWriteBuffer(16 << 10)
		}
	}
	ts.Start()
	t.Cleanup(ts.Close)
	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() }) // runs before ts.Close
	if err := conn.(*net.TCPConn).SetReadBuffer(16 << 10); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	return served, func() { _ = conn.Close() }
}

func TestStalledClient(t *testing.T) {
	src := writeNoise(t, 60)
	for _, background := range []bool{true, false} {
		name := "playback"
		if background {
			name = "background"
		}
		t.Run(name, func(t *testing.T) {
			s, cache := newService(t, 1<<30)
			s.stallTimeout = 200 * time.Millisecond
			q := request(t, src, "opus", 320, 0)
			q.Background = background
			done, hangUp := stall(t, s, q)

			if background {
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("stalled download still holds its slot")
				}
			} else {
				select {
				case <-done:
					t.Fatal("paused playback was cut off")
				case <-time.After(2 * time.Second):
				}
				if len(s.slots) != 1 {
					t.Fatalf("slots in use: %d, want 1", len(s.slots))
				}
				hangUp()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("slot not freed after disconnect")
				}
			}
			assertFree(t, s)
			if cacheFiles(t, cache) != 0 {
				t.Fatal("cut-off transcode was cached")
			}
		})
	}
}

func TestUnavailable(t *testing.T) {
	s := New(Options{FFmpeg: "/nonexistent/ffmpeg", Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if s.Available() {
		t.Fatal("should be unavailable")
	}
	err := s.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), Request{})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}
