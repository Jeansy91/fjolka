package artwork

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// webp800x600 is a flat red lossless WebP.
var webp800x600, _ = base64.StdEncoding.DecodeString("UklGRjYAAABXRUJQVlA4TCkAAAAvH8OVAAcQ9Y/+BwQkSf//kxH9z/jPf/7zn//85z//+c9//vOf//yfTQA=")

// silentMP3 is a tenth of a second of silence.
var silentMP3, _ = base64.StdEncoding.DecodeString("SUQzBAAAAAAAI1RTU0UAAAAPAAADTGF2ZjYwLjE2LjEwMAAAAAAAAAAAAAAA/+M4wAAAAAAAAAAAAEluZm8AAAAPAAAABAAAAfgAkpKSkpKSkpKSkpKSkpKSkpKSkpKSkpKStra2tra2tra2tra2tra2tra2tra2tra2ttvb29vb29vb29vb29vb29vb29vb29vb29v/////////////////////////////////AAAAAExhdmM2MC4zMQAAAAAAAAAAAAAAACQDoAAAAAAAAAH4QRrVIQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA/+MYxAAAAANIAAAAAExBTUUzLjEwMFVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVV/+MYxDsAAANIAAAAAFVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVV/+MYxHYAAANIAAAAAFVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVV/+MYxLEAAANIAAAAAFVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVV")

// bigHeaderJPEG puts n bytes of metadata before the size marker.
func bigHeaderJPEG(w, h, n int) []byte {
	b := testJPEG(w, h)
	out := append([]byte{}, b[:2]...)
	for n > 0 {
		c := min(n, 60000)
		out = append(out, 0xFF, 0xE2)
		out = binary.BigEndian.AppendUint16(out, uint16(c+2))
		out = append(out, make([]byte, c)...)
		n -= c
	}
	return append(out, b[2:]...)
}

func quiet() *Service { return New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}) }

func TestProbeLargeHeader(t *testing.T) {
	img := bigHeaderJPEG(321, 123, 200<<10)
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		http.ServeContent(w, r, "a.jpg", time.Time{}, bytes.NewReader(img))
	}))
	defer srv.Close()
	// Redirects (Cover Art Archive to archive.org) keep the Range header.
	redir := httptest.NewServer(http.RedirectHandler(srv.URL, http.StatusTemporaryRedirect))
	defer redir.Close()
	if w, h := quiet().probeSize(context.Background(), redir.URL); w != 321 || h != 123 {
		t.Errorf("size %dx%d", w, h)
	}
	if want := []string{"bytes=0-65535", "bytes=0-524287"}; strings.Join(ranges, " ") != strings.Join(want, " ") {
		t.Errorf("ranges %q", ranges)
	}
}

func TestProbeSizesIsCapped(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fast" {
			_, _ = w.Write(testJPEG(10, 20))
			return
		}
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(stop)
	s := quiet()
	s.probeCap = 300 * time.Millisecond
	cands := []Candidate{{URL: srv.URL + "/fast"}}
	for i := 0; i < 20; i++ {
		cands = append(cands, Candidate{URL: srv.URL + "/slow"})
	}
	start := time.Now()
	s.probeSizes(context.Background(), cands)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s", took)
	}
	if cands[0].Width != 10 || cands[0].Height != 20 || cands[1].Width != 0 {
		t.Errorf("%+v", cands[:2])
	}
}

func TestLocalSizes(t *testing.T) {
	dir := t.TempDir()
	webp := filepath.Join(dir, "cover.webp")
	if err := os.WriteFile(webp, webp800x600, 0o600); err != nil {
		t.Fatal(err)
	}
	if w, h := imageSize(webp); w != 800 || h != 600 {
		t.Errorf("webp %dx%d", w, h)
	}
	audio := filepath.Join(dir, "01.mp3")
	if err := os.WriteFile(audio, silentMP3, 0o600); err != nil {
		t.Fatal(err)
	}
	if w, _ := imageSize(audio); w != 0 {
		t.Errorf("no picture yet: %d", w)
	}
	if err := taglib.WriteImage(audio, testJPEG(70, 50)); err != nil {
		t.Fatal(err)
	}
	if w, h := imageSize(audio); w != 70 || h != 50 {
		t.Errorf("embedded %dx%d", w, h)
	}
}

func TestFitSize(t *testing.T) {
	for _, c := range [][5]int{
		{3000, 3000, 600, 600, 600}, {1200, 803, 500, 500, 335}, {803, 1200, 600, 402, 600},
		{500, 400, 600, 500, 400}, {900, 900, 0, 900, 900},
	} {
		if w, h := fitSize(c[0], c[1], c[2]); w != c[3] || h != c[4] {
			t.Errorf("fitSize(%d, %d, %d) = %d, %d", c[0], c[1], c[2], w, h)
		}
	}
}

var appleSizeInPath = regexp.MustCompile(`/(\d+)x(\d+)bb\.jpg$`)

// sizedCovers serves Apple and Cover Art Archive pictures of an original of
// ow×oh pixels: thumbnails and "NxNbb" versions fit into their box and are
// never scaled up. Apple rounds the short edge down, as a source may.
func sizedCovers(t *testing.T, ow, oh int) string {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fit := func(box int, down bool) []byte {
			width, height := ow, oh
			if ow > box || oh > box {
				width, height = fitSize(ow, oh, box)
				if down && ow > oh {
					height = oh * box / ow
				}
			}
			return testJPEG(width, height)
		}
		m := appleSizeInPath.FindStringSubmatch(r.URL.Path)
		switch {
		case r.URL.Path == "/search":
			if r.URL.Query().Get("entity") != "album" {
				_, _ = w.Write([]byte(`{"results":[]}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"results":[%s]}`, appleItem(1, "A", "Artist A", srv.URL+"/apple/100x100bb.jpg", ""))
		case m != nil:
			box, _ := strconv.Atoi(m[1])
			_, _ = w.Write(fit(box, true))
		case r.URL.Path == "/ws/2/release":
			_, _ = fmt.Fprintf(w, `{"release-count":1,"releases":[{"id":%q,"status":"Official","cover-art-archive":{"front":true}}]}`, relOnly)
		case r.URL.Path == "/release/"+relOnly:
			_, _ = fmt.Fprintf(w, `{"images":[{"front":true,"id":1,"image":"%[1]s/full.jpg","thumbnails":{"500":"%[1]s/t500.jpg","1200":"%[1]s/t1200.jpg"}}]}`, srv.URL)
		case r.URL.Path == "/t500.jpg":
			_, _ = w.Write(fit(500, true))
		case r.URL.Path == "/t1200.jpg":
			_, _ = w.Write(fit(1200, false))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// The stored file has exactly the size the picker shows.
func TestStoredSizeIsTheShownOne(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name          string
		ow, oh, limit int
		// shown is what the picker says: the source's size and the saved one.
		caa, apple [4]int
	}{
		{"square, no limit", 900, 900, 0, [4]int{900, 900, 0, 0}, [4]int{900, 900, 0, 0}},
		{"square, 600", 900, 900, 600, [4]int{900, 900, 600, 600}, [4]int{900, 900, 600, 600}},
		{"square, 500", 900, 900, 500, [4]int{900, 900, 500, 500}, [4]int{900, 900, 500, 500}},
		{"small, not square", 420, 371, 0, [4]int{420, 371, 0, 0}, [4]int{420, 371, 0, 0}},
		{"small, not square, 600", 420, 371, 600, [4]int{420, 371, 0, 0}, [4]int{420, 371, 0, 0}},
		{"not square, 500", 1600, 1003, 500, [4]int{1200, 752, 500, 313}, [4]int{1600, 1003, 500, 313}},
		{"not square, no limit", 700, 611, 0, [4]int{700, 611, 0, 0}, [4]int{700, 611, 0, 0}},
		{"not square, 600", 700, 611, 600, [4]int{700, 611, 600, 524}, [4]int{700, 611, 600, 524}},
	} {
		t.Run(c.name, func(t *testing.T) {
			url := sizedCovers(t, c.ow, c.oh)
			e := newEnv(t, "")
			e.svc.finder = &Finder{
				MB:  musicbrainz.New(musicbrainz.Options{BaseURL: url}),
				CAA: NewCAA(url, "test"), Apple: NewApple(url, "us", "test"),
			}
			if err := e.svc.SetMaxSize(ctx, c.limit); err != nil {
				t.Fatal(err)
			}
			id := e.album(t, "A", rgOnlyPlain, "", "")
			for source, want := range map[string][4]int{SourceCAA: c.caa, SourceApple: c.apple} {
				l, err := e.svc.SourceCandidates(ctx, id, source)
				if err != nil || len(l.Candidates) != 1 {
					t.Fatalf("%s: %+v %v", source, l, err)
				}
				got := l.Candidates[0]
				if shown := [4]int{got.Width, got.Height, got.SavedWidth, got.SavedHeight}; shown != want {
					t.Errorf("%s shown %v, want %v", source, shown, want)
				}
				if err := e.svc.Choose(ctx, id, got.ID); err != nil {
					t.Fatalf("%s: %v", source, err)
				}
				b, err := os.ReadFile(e.svc.File(*e.art(t, id).Path))
				if err != nil {
					t.Fatal(err)
				}
				w, h, _ := sizeOf(t, b)
				sw, sh := got.Width, got.Height
				if got.SavedWidth > 0 {
					sw, sh = got.SavedWidth, got.SavedHeight
				}
				if w != sw || h != sh {
					t.Errorf("%s stored %dx%d, shown %dx%d", source, w, h, sw, sh)
				}
			}
		})
	}
}

// A size that couldn't be read is not shown, and the listing tries again.
func TestUnknownSizeIsRetried(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	broken := true
	var lists int
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			lists++
			_, _ = fmt.Fprintf(w, `{"results":[%s]}`, appleItem(1, "A", "Artist A", srv.URL+"/apple/100x100bb.jpg", ""))
		default:
			if broken {
				http.Error(w, "slow", http.StatusBadGateway)
				return
			}
			_, _ = w.Write(testJPEG(30, 30))
		}
	}))
	defer srv.Close()
	e.svc.finder.Apple = NewApple(srv.URL, "us", "test")
	id := e.album(t, "A", "", "", "")
	list := func() Candidate {
		l, err := e.svc.SourceCandidates(ctx, id, SourceApple)
		if err != nil || len(l.Candidates) != 1 {
			t.Fatalf("%+v %v", l, err)
		}
		return l.Candidates[0]
	}
	if c := list(); c.Width != 0 || c.Height != 0 {
		t.Errorf("unknown size: %+v", c)
	}
	broken = false
	if c := list(); c.Width != 0 || lists != 1 {
		t.Errorf("cached for a moment: %+v %d", c, lists)
	}
	e.svc.mu.Lock()
	k := cacheKey{id, SourceApple}
	v := e.svc.cache[k]
	v.at = time.Now().Add(-incompleteTTL - time.Second)
	e.svc.cache[k] = v
	e.svc.mu.Unlock()
	if c := list(); c.Width != 30 || lists != 2 {
		t.Errorf("asked again: %+v %d", c, lists)
	}
}
