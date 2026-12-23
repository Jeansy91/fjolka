package artwork

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
)

func testJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func testPNG(w, h int, alpha uint8) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 200, alpha})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func sizeOf(t *testing.T, b []byte) (int, int, string) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Width, cfg.Height, format
}

func TestProbeSize(t *testing.T) {
	big := testJPEG(1400, 1400)
	for _, honour := range []bool{true, false} {
		var gotRange string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotRange = r.Header.Get("Range")
			if honour && gotRange != "" {
				n := min(len(big), probeBytes)
				w.Header().Set("Content-Range", "bytes 0-"+strconv.Itoa(n-1)+"/"+strconv.Itoa(len(big)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(big[:n])
				return
			}
			_, _ = w.Write(big)
		}))
		s := New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if w, h := s.probeSize(context.Background(), srv.URL); w != 1400 || h != 1400 {
			t.Errorf("honour=%v: size %dx%d", honour, w, h)
		}
		if gotRange != "bytes=0-65535" {
			t.Errorf("Range header %q", gotRange)
		}
		srv.Close()
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("nope")) }))
	defer bad.Close()
	s := New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if w, h := s.probeSize(context.Background(), bad.URL); w != 0 || h != 0 {
		t.Errorf("not an image: %dx%d", w, h)
	}
	cands := []Candidate{{URL: bad.URL}, {URL: bad.URL, Width: 5, Height: 5}}
	s.probeSizes(context.Background(), cands)
	if cands[0].Width != 0 || cands[1].Width != 5 {
		t.Errorf("probeSizes: %+v", cands)
	}
}

func TestShrink(t *testing.T) {
	out, ok := shrink(testJPEG(1200, 900), 600)
	if w, h, f := sizeOf(t, out); !ok || w != 600 || h != 450 || f != "jpeg" {
		t.Errorf("1200x900 -> %dx%d %s ok=%v", w, h, f, ok)
	}
	out, ok = shrink(testJPEG(900, 1200), 600)
	if w, h, _ := sizeOf(t, out); !ok || w != 450 || h != 600 {
		t.Errorf("portrait -> %dx%d", w, h)
	}
	small := testJPEG(400, 400)
	if out, ok := shrink(small, 600); ok || !bytes.Equal(out, small) {
		t.Error("a small image must stay untouched")
	}
	if out, ok := shrink(small, 0); ok || !bytes.Equal(out, small) {
		t.Error("no limit must leave the image untouched")
	}
	out, ok = shrink(testPNG(800, 800, 128), 600)
	if w, _, f := sizeOf(t, out); !ok || w != 600 || f != "png" {
		t.Errorf("transparent PNG -> %d %s", w, f)
	}
	out, ok = shrink(testPNG(800, 800, 255), 600)
	if w, _, f := sizeOf(t, out); !ok || w != 600 || f != "jpeg" {
		t.Errorf("opaque PNG -> %d %s", w, f)
	}
}

func TestDownloadURL(t *testing.T) {
	apple := Candidate{Source: SourceApple, URL: "https://x.mzstatic.com/a/3000x3000bb.jpg"}
	if got := downloadURL(apple, 600); got != "https://x.mzstatic.com/a/600x600bb.jpg" {
		t.Errorf("apple 600: %s", got)
	}
	if got := downloadURL(apple, 0); got != apple.URL {
		t.Errorf("apple no limit: %s", got)
	}
	caa := Candidate{Source: SourceCAA, URL: "u1200", smallURL: "u500"}
	for limit, want := range map[int]string{0: "u1200", 500: "u500", 600: "u1200", 1400: "u1200"} {
		if got := downloadURL(caa, limit); got != want {
			t.Errorf("caa %d: %s", limit, got)
		}
	}
}

func TestDownloadShrinks(t *testing.T) {
	e := newEnv(t, "")
	big := testJPEG(1200, 1200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(big) }))
	defer srv.Close()
	name, err := e.svc.download(context.Background(), srv.URL, 600)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(mustOpen(t, e.svc.File(name)))
	if err != nil {
		t.Fatal(err)
	}
	if w, _, _ := sizeOf(t, b); w != 600 {
		t.Errorf("stored width %d", w)
	}
}

func mustOpen(t *testing.T, p string) io.Reader {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}

func TestApplePicksGetProbedSizes(t *testing.T) {
	e := newEnv(t, "")
	e.svc.finder.Apple = NewApple(e.URL, "", "test")
	id := e.album(t, "A", "", "", "")
	l, err := e.svc.SourceCandidates(context.Background(), id, SourceApple)
	if err != nil || len(l.Candidates) == 0 {
		t.Fatalf("%+v %v", l, err)
	}
	for _, c := range l.Candidates {
		if c.Width != 8 || c.Height != 8 {
			t.Errorf("size not probed: %+v", c)
		}
	}
}

func TestShrinkExisting(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	if err := e.svc.SetMaxSize(ctx, 777); !errors.Is(err, ErrBadMaxSize) {
		t.Errorf("777 accepted: %v", err)
	}
	if err := e.svc.SetMaxSize(ctx, 600); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.MaxSize(ctx); err != nil || n != 600 {
		t.Fatalf("max size %d %v", n, err)
	}
	bigName, err := e.svc.writeFile(testJPEG(1200, 1200))
	if err != nil {
		t.Fatal(err)
	}
	smallName, err := e.svc.writeFile(testJPEG(300, 300))
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := e.album(t, "A", "", "", ""), e.album(t, "B", "", "", ""), e.album(t, "C", "", "", "")
	for id, name := range map[int64]string{a: bigName, b: bigName, c: smallName} {
		if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_path = $2, art_source = 'caa' WHERE id = $1`, id, name); err != nil {
			t.Fatal(err)
		}
	}
	// A review of the current revision moves along, a stale one stays stale.
	for id, rev := range map[int64]int{a: 0, b: 7, c: 0} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO cover_reviews (album_id, art_rev) VALUES ($1, $2)`, id, rev); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.shrinkAll(ctx, 600); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]int{a: 1, b: 7, c: 0} {
		var got int
		if err := e.pool.QueryRow(ctx, `SELECT art_rev FROM cover_reviews WHERE album_id = $1`, id).Scan(&got); err != nil || got != want {
			t.Errorf("review of album %d: rev %d, want %d (%v)", id, got, want, err)
		}
	}
	var pa, pc string
	var rev int
	if err := e.pool.QueryRow(ctx, `SELECT art_path, art_rev FROM albums WHERE id = $1`, a).Scan(&pa, &rev); err != nil || pa == bigName || rev != 1 {
		t.Errorf("album A: %q rev %d %v", pa, rev, err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT art_path, art_rev FROM albums WHERE id = $1`, c).Scan(&pc, &rev); err != nil || pc != smallName || rev != 0 {
		t.Errorf("album C: %q rev %d %v", pc, rev, err)
	}
	if st := e.svc.shrinkSt; st.Shrunk != 1 || st.Albums != 2 || st.Total != 2 || st.SavedBytes <= 0 {
		t.Errorf("status %+v", st)
	}
	buf, err := os.ReadFile(e.svc.File(pa))
	if err != nil {
		t.Fatal(err)
	}
	if w, _, _ := sizeOf(t, buf); w != 600 {
		t.Errorf("width %d", w)
	}
}
