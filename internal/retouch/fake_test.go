package retouch

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeService plays the retouch service: it "finds" a logo in the bottom
// right corner of images that are not entirely white, and "paints" the box white.
type fakeService struct {
	srv *httptest.Server

	mu        sync.Mutex
	ready     bool
	noLogo    bool
	failDetec bool
	shift     int // moves the logo to the left
	detector  int // 0 leaves the field out of /health, like older services
	detects   atomic.Int32
	inpaints  atomic.Int32
	lastBox   Box
}

func newFake(t *testing.T) *fakeService {
	t.Helper()
	f := &fakeService{ready: true}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		h := map[string]any{"ok": true, "ready": f.ready, "model": "fake"}
		if f.detector != 0 {
			h["detector"] = f.detector
		}
		_ = json.NewEncoder(w).Encode(h)
	})
	mux.HandleFunc("POST /detect", func(w http.ResponseWriter, r *http.Request) {
		f.detects.Add(1)
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		noLogo, fail, shift := f.noLogo, f.failDetec, f.shift
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"not an image"}`))
			return
		}
		img, _, err := image.Decode(bytes.NewReader(b))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"not an image"}`))
			return
		}
		sz := img.Bounds().Size()
		boxes := []Box{}
		if !noLogo {
			boxes = append(boxes, Box{X: sz.X - 20 - shift, Y: sz.Y - 12, W: 18, H: 10, Score: 0.9}, Box{X: 0, Y: 0, W: 5, H: 5, Score: 0.5})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"width": sz.X, "height": sz.Y, "boxes": boxes})
	})
	mux.HandleFunc("POST /inpaint", func(w http.ResponseWriter, r *http.Request) {
		f.inpaints.Add(1)
		b, _ := io.ReadAll(r.Body)
		q := r.URL.Query()
		x, _ := strconv.Atoi(q.Get("x"))
		y, _ := strconv.Atoi(q.Get("y"))
		bw, _ := strconv.Atoi(q.Get("w"))
		bh, _ := strconv.Atoi(q.Get("h"))
		f.mu.Lock()
		f.lastBox = Box{X: x, Y: y, W: bw, H: bh}
		f.mu.Unlock()
		img, _, err := image.Decode(bytes.NewReader(b))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"not an image"}`))
			return
		}
		if bw <= 0 || x+bw > img.Bounds().Dx() || y+bh > img.Bounds().Dy() {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"box outside the image"}`))
			return
		}
		out := image.NewNRGBA(img.Bounds())
		draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
		draw.Draw(out, image.Rect(x, y, x+bw, y+bh), image.NewUniform(color.White), image.Point{}, draw.Src)
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, out)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeService) setReady(v bool)   { f.mu.Lock(); f.ready = v; f.mu.Unlock() }
func (f *fakeService) setDetector(v int) { f.mu.Lock(); f.detector = v; f.mu.Unlock() }
func (f *fakeService) setShift(v int)    { f.mu.Lock(); f.shift = v; f.mu.Unlock() }
func (f *fakeService) setFail(v bool)    { f.mu.Lock(); f.failDetec = v; f.mu.Unlock() }
func (f *fakeService) setNoLogo(v bool)  { f.mu.Lock(); f.noLogo = v; f.mu.Unlock() }

// testImage returns a dark 100x80 image as JPEG or PNG.
func testImage(t *testing.T, asPNG bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 100, 80))
	for x := 0; x < 100; x++ {
		for y := 0; y < 80; y++ {
			img.Set(x, y, color.RGBA{uint8(40 + x), uint8(30 + y), 90, 255})
		}
	}
	var b bytes.Buffer
	var err error
	if asPNG {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
