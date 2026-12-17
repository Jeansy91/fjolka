package covercheck

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"testing"

	xdraw "golang.org/x/image/draw"
)

// artwork makes a picture with colour, structure at many scales and fine
// noise, like a real cover; the same seed gives the same picture. Values stay
// between 20 and 170, so light and white backgrounds contrast with it.
func artwork(w, h int, seed uint64) *image.NRGBA {
	rng := rand.New(rand.NewPCG(seed, 7))
	planes := [3][]float32{}
	for c := range planes {
		planes[c] = make([]float32, w*h)
		for i := range planes[c] {
			planes[c][i] = 95
		}
		for cell := 256; cell >= 3; cell /= 2 {
			gw, gh := w/cell+2, h/cell+2
			grid := make([]float32, gw*gh)
			amp := float32(60 * math.Pow(float64(cell)/256, 0.6))
			for i := range grid {
				grid[i] = (rng.Float32()*2 - 1) * amp
			}
			for y := range h {
				fy := float32(y) / float32(cell)
				y0 := int(fy)
				ty := fy - float32(y0)
				for x := range w {
					fx := float32(x) / float32(cell)
					x0 := int(fx)
					tx := fx - float32(x0)
					a := grid[y0*gw+x0]*(1-tx) + grid[y0*gw+x0+1]*tx
					b := grid[(y0+1)*gw+x0]*(1-tx) + grid[(y0+1)*gw+x0+1]*tx
					planes[c][y*w+x] += a*(1-ty) + b*ty
				}
			}
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		var px [3]uint8
		for c := range px {
			v := planes[c][i] + float32(rng.NormFloat64())*8
			px[c] = uint8(min(max(v, 20), 170))
		}
		img.Pix[4*i], img.Pix[4*i+1], img.Pix[4*i+2], img.Pix[4*i+3] = px[0], px[1], px[2], 255
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image, q int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func analyze(t *testing.T, data []byte) Result {
	t.Helper()
	res, err := Analyze(data, 500)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func find(res Result, code string) *Issue {
	for i := range res.Issues {
		if res.Issues[i].Code == code {
			return &res.Issues[i]
		}
	}
	return nil
}

func wantNone(t *testing.T, res Result, codes ...string) {
	t.Helper()
	for _, c := range codes {
		if i := find(res, c); i != nil {
			t.Errorf("unexpected %s: %+v", c, *i)
		}
	}
}

func fill(img *image.NRGBA, c color.NRGBA) {
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
}

// bordered puts the picture on a canvas with margins (top, right, bottom, left).
func bordered(art *image.NRGBA, c color.NRGBA, top, right, bottom, left int) *image.NRGBA {
	b := art.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx()+left+right, b.Dy()+top+bottom))
	fill(out, c)
	xdraw.Copy(out, image.Pt(left, top), art, b, xdraw.Src, nil)
	return out
}

func TestCleanCover(t *testing.T) {
	art := artwork(1000, 1000, 1)
	for name, data := range map[string][]byte{"png": encodePNG(t, art), "jpeg q95": encodeJPEG(t, art, 95)} {
		res := analyze(t, data)
		if len(res.Issues) != 0 {
			t.Errorf("%s: %+v", name, res.Issues)
		}
		if res.Width != 1000 || res.Height != 1000 {
			t.Errorf("%s: size %dx%d", name, res.Width, res.Height)
		}
	}
	if res := analyze(t, encodeJPEG(t, art, 95)); res.Format != "jpeg" {
		t.Errorf("format %q", res.Format)
	}
}

func TestBorder(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	all := analyze(t, encodePNG(t, bordered(artwork(900, 900, 2), white, 50, 50, 50, 50)))
	b := find(all, CodeBorder)
	if b == nil || len(b.Sides) != 4 || b.Value < 4 || b.Value > 6 || b.Severity != SeverityProblem {
		t.Fatalf("all sides: %+v", all.Issues)
	}
	wantNone(t, all, CodeSkewed, CodeUnevenEdges)

	tb := analyze(t, encodePNG(t, bordered(artwork(1000, 900, 3), white, 50, 0, 50, 0)))
	b = find(tb, CodeBorder)
	if b == nil || len(b.Sides) != 2 || b.Sides[0] != "top" || b.Sides[1] != "bottom" {
		t.Fatalf("top and bottom: %+v", tb.Issues)
	}
	wantNone(t, tb, CodeSkewed, CodeUnevenEdges)

	black := analyze(t, encodePNG(t, bordered(artwork(900, 900, 4), color.NRGBA{0, 0, 0, 255}, 45, 45, 45, 45)))
	if find(black, CodeBorder) == nil {
		t.Errorf("black border: %+v", black.Issues)
	}
	// One strip alone is not reported.
	one := analyze(t, encodePNG(t, bordered(artwork(1000, 950, 5), white, 50, 0, 0, 0)))
	wantNone(t, one, CodeBorder)
	// A border of 1 % is below the limit.
	thin := analyze(t, encodePNG(t, bordered(artwork(980, 980, 6), white, 10, 10, 10, 10)))
	wantNone(t, thin, CodeBorder)
}

// rotated pastes the picture, turned clockwise by deg degrees, on a grey noisy canvas.
func rotated(art *image.NRGBA, size int, deg float64) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	rng := rand.New(rand.NewPCG(9, 9))
	b := art.Bounds()
	sin, cos := math.Sincos(deg * math.Pi / 180)
	cx, cy := float64(size)/2, float64(size)/2
	acx, acy := float64(b.Dx())/2, float64(b.Dy())/2
	for y := range size {
		for x := range size {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			sx, sy := dx*cos+dy*sin+acx, -dx*sin+dy*cos+acy
			o := out.PixOffset(x, y)
			if sx >= 0 && sy >= 0 && sx < float64(b.Dx()-1) && sy < float64(b.Dy()-1) {
				ix, iy := int(sx), int(sy)
				fx, fy := sx-float64(ix), sy-float64(iy)
				for c := range 3 {
					v := float64(art.Pix[art.PixOffset(ix, iy)+c])*(1-fx)*(1-fy) + float64(art.Pix[art.PixOffset(ix+1, iy)+c])*fx*(1-fy) +
						float64(art.Pix[art.PixOffset(ix, iy+1)+c])*(1-fx)*fy + float64(art.Pix[art.PixOffset(ix+1, iy+1)+c])*fx*fy
					out.Pix[o+c] = uint8(v + 0.5)
				}
			} else {
				for c, base := range [3]float64{205, 205, 203} {
					out.Pix[o+c] = uint8(min(max(base+rng.NormFloat64()*2, 0), 255))
				}
			}
			out.Pix[o+3] = 255
		}
	}
	return out
}

func TestSkewed(t *testing.T) {
	art := artwork(800, 800, 7)
	for _, deg := range []float64{3, -3} {
		res := analyze(t, encodePNG(t, rotated(art, 1000, deg)))
		sk := find(res, CodeSkewed)
		if sk == nil || math.Abs(sk.Value-deg) > 0.6 {
			t.Fatalf("rotated by %v: %+v", deg, res.Issues)
		}
		if find(res, CodeBorder) == nil {
			t.Errorf("rotated by %v: no border: %+v", deg, res.Issues)
		}
		wantNone(t, res, CodeUnevenEdges)
	}
	// Straight and level: a border but no skew.
	straight := analyze(t, encodePNG(t, rotated(art, 1000, 0)))
	wantNone(t, straight, CodeSkewed, CodeUnevenEdges)
	if find(straight, CodeBorder) == nil {
		t.Errorf("straight: %+v", straight.Issues)
	}
	// A tiny tilt is within tolerance.
	slight := analyze(t, encodePNG(t, rotated(art, 1000, 0.3)))
	wantNone(t, slight, CodeSkewed)
}

func TestUnevenEdges(t *testing.T) {
	art := artwork(1000, 1000, 8)
	out := image.NewNRGBA(art.Bounds())
	fill(out, color.NRGBA{250, 250, 250, 255})
	for y := range 1000 {
		for x := range 1000 {
			w1 := 28 * math.Sin(float64(x)/23) // wavy top and bottom edges
			w2 := 22 * math.Sin(float64(y)/31+1)
			if float64(y) > 75+w1 && float64(y) < 925-w1 && float64(x) > 75+w2 && float64(x) < 925-w2 {
				o := art.PixOffset(x, y)
				copy(out.Pix[o:o+4], art.Pix[o:o+4])
			}
		}
	}
	res := analyze(t, encodePNG(t, out))
	u := find(res, CodeUnevenEdges)
	if u == nil || len(u.Sides) == 0 || find(res, CodeBorder) == nil {
		t.Fatalf("wavy: %+v", res.Issues)
	}
	wantNone(t, res, CodeSkewed)
}

func TestSizes(t *testing.T) {
	res := analyze(t, encodePNG(t, artwork(300, 300, 10)))
	if i := find(res, CodeLowResolution); i == nil || i.Value != 300 || i.Severity != SeverityProblem {
		t.Errorf("300 px: %+v", res.Issues)
	}
	wantNone(t, res, CodeNotSquare, CodeUpscaled)
	if r, _ := Analyze(encodePNG(t, artwork(300, 300, 10)), 200); find(r, CodeLowResolution) != nil {
		t.Errorf("min size 200: %+v", r.Issues)
	}

	res = analyze(t, encodePNG(t, artwork(1000, 1060, 11)))
	if i := find(res, CodeNotSquare); i == nil || i.Severity != SeverityHint || math.Abs(i.Value-0.94) > 0.005 {
		t.Errorf("1000x1060: %+v", res.Issues)
	}
	res = analyze(t, encodePNG(t, artwork(1000, 1010, 12)))
	wantNone(t, res, CodeNotSquare)
}

func TestUpscaled(t *testing.T) {
	small := artwork(600, 600, 13)
	for _, scaler := range map[string]xdraw.Interpolator{"bilinear": xdraw.BiLinear, "catmull-rom": xdraw.CatmullRom} {
		big := image.NewNRGBA(image.Rect(0, 0, 1200, 1200))
		scaler.Scale(big, big.Bounds(), small, small.Bounds(), xdraw.Src, nil)
		res := analyze(t, encodePNG(t, big))
		if i := find(res, CodeUpscaled); i == nil || i.Severity != SeverityProblem || math.Abs(i.Value-600) > 1 {
			t.Errorf("600 -> 1200: %+v", res.Issues)
		}
	}
	tiny := artwork(300, 300, 14)
	big := image.NewNRGBA(image.Rect(0, 0, 1200, 1200))
	xdraw.BiLinear.Scale(big, big.Bounds(), tiny, tiny.Bounds(), xdraw.Src, nil)
	if i := find(analyze(t, encodePNG(t, big)), CodeUpscaled); i == nil || math.Abs(i.Value-300) > 1 {
		t.Errorf("300 -> 1200: %+v", i)
	}
	// A real 1200 px picture and a 600 px one are not upscaled.
	wantNone(t, analyze(t, encodePNG(t, artwork(1200, 1200, 15))), CodeUpscaled)
	wantNone(t, analyze(t, encodePNG(t, artwork(700, 700, 16))), CodeUpscaled)
}

func TestJPEGQuality(t *testing.T) {
	art := artwork(1000, 1000, 17)
	low := analyze(t, encodeJPEG(t, art, 30))
	q := find(low, CodeJPEGQuality)
	if q == nil || q.Severity != SeverityProblem || math.Abs(q.Value-30) > 1 {
		t.Fatalf("q30: %+v", low.Issues)
	}
	if find(low, CodeBlocky) == nil {
		t.Errorf("q30 is not blocky: %+v", low.Issues)
	}
	mid := find(analyze(t, encodeJPEG(t, art, 70)), CodeJPEGQuality)
	if mid == nil || mid.Severity != SeverityHint || math.Abs(mid.Value-70) > 1 {
		t.Errorf("q70: %+v", mid)
	}
	for _, qq := range []int{75, 85, 95, 100} {
		wantNone(t, analyze(t, encodeJPEG(t, art, qq)), CodeJPEGQuality, CodeBlocky)
	}
	for _, qq := range []int{1, 10, 50, 60, 74, 80, 90} {
		data := encodeJPEG(t, image.NewGray(image.Rect(0, 0, 16, 16)), qq)
		if got, ok := jpegQuality(data); !ok || got != qq {
			t.Errorf("estimate for q%d: %d %v", qq, got, ok)
		}
	}
}

func TestFlatAndMinimal(t *testing.T) {
	flat := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
	fill(flat, color.NRGBA{30, 40, 90, 255})
	res := analyze(t, encodePNG(t, flat))
	if len(res.Issues) != 0 {
		t.Errorf("flat: %+v", res.Issues)
	}

	// A big flat field with a small shape in the middle, on white and on black.
	for _, bg := range []color.NRGBA{{255, 255, 255, 255}, {5, 5, 5, 255}, {200, 30, 30, 255}} {
		img := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
		fill(img, bg)
		for y := 380; y < 620; y++ {
			for x := 380; x < 620; x++ {
				if (x-500)*(x-500)+(y-500)*(y-500) < 120*120 {
					img.SetNRGBA(x, y, color.NRGBA{255 - bg.R, 255 - bg.G, 200, 255})
				}
			}
		}
		res := analyze(t, encodePNG(t, img))
		wantNone(t, res, CodeBorder, CodeSkewed, CodeUnevenEdges)
	}

	// A large shape on a flat field is not a border either.
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
	fill(img, color.NRGBA{240, 240, 240, 255})
	for y := range 1000 {
		for x := range 1000 {
			if (x-500)*(x-500)+(y-500)*(y-500) < 420*420 {
				img.SetNRGBA(x, y, color.NRGBA{40, 60, 160, 255})
			}
		}
	}
	wantNone(t, analyze(t, encodePNG(t, img)), CodeBorder, CodeSkewed, CodeUnevenEdges)
}

// Pictures without borders must stay clean, whatever the seed.
func TestNoFalseAlarms(t *testing.T) {
	for seed := uint64(100); seed < 140; seed++ {
		w := 520 + int(seed%5)*40
		if res := analyze(t, encodePNG(t, artwork(w, w, seed))); len(res.Issues) != 0 {
			t.Errorf("seed %d (%d px): %+v", seed, w, res.Issues)
		}
	}
	// A dark sky over the top fifth of the picture is design, not a border.
	art := artwork(900, 900, 50)
	for y := range 180 {
		for x := range 900 {
			o := art.PixOffset(x, y)
			for c := range 3 {
				art.Pix[o+c] = uint8(3 + y/20 + c)
			}
		}
	}
	wantNone(t, analyze(t, encodePNG(t, art)), CodeBorder, CodeSkewed, CodeUnevenEdges)
}

// Colour bars have plain edges too, but they differ along the side.
func TestBarsAreNotBorders(t *testing.T) {
	bars := []color.NRGBA{{0, 0, 0, 255}, {255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}, {255, 255, 255, 255}}
	img := image.NewNRGBA(image.Rect(0, 0, 600, 600))
	for y := range 600 {
		for x := range 600 {
			c := bars[x*len(bars)/600]
			if y > 100 && y < 500 && x%7 == 0 {
				c = color.NRGBA{200, 200, 40, 255}
			}
			// The first and last bar are black and white at the top and bottom only.
			if (x < 100 || x >= 500) && (y < 150 || y > 450) {
				c = bars[0]
			} else if x < 100 {
				c = bars[5]
			}
			img.SetNRGBA(x, y, c)
		}
	}
	wantNone(t, analyze(t, encodePNG(t, img)), CodeBorder, CodeSkewed, CodeUnevenEdges)
}

func TestWebP(t *testing.T) {
	// A 1x1 lossless WebP.
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Analyze(data, 500)
	if err != nil || res.Format != "webp" || res.Width != 1 || res.Height != 1 || find(res, CodeLowResolution) == nil {
		t.Errorf("webp: %+v %v", res, err)
	}
}

func TestTooLarge(t *testing.T) {
	// A PNG header that claims 10000 x 10000 pixels is refused before decoding.
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	data := encodePNG(t, img)
	binary.BigEndian.PutUint32(data[16:], 10000)
	binary.BigEndian.PutUint32(data[20:], 10000)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29])) // CRC of the IHDR chunk
	res, err := Analyze(data, 500)
	if !errors.Is(err, ErrTooLarge) || res.Width != 10000 {
		t.Errorf("large image: %+v %v", res, err)
	}
}

func TestBrokenInput(t *testing.T) {
	if _, err := Analyze([]byte("not an image"), 500); err == nil {
		t.Error("garbage was accepted")
	}
	data := encodePNG(t, artwork(64, 64, 1))
	if _, err := Analyze(data[:len(data)/2], 500); err == nil {
		t.Error("truncated PNG was accepted")
	}
}

func TestSortIssues(t *testing.T) {
	is := []Issue{{Code: "a", Severity: SeverityHint}, {Code: "b", Severity: SeverityProblem}, {Code: "c", Severity: SeverityHint}, {Code: "d", Severity: SeverityProblem}}
	SortIssues(is)
	got := ""
	for _, i := range is {
		got += i.Code
	}
	if got != "bdac" || Worst(is) != SeverityProblem || Worst(is[2:]) != SeverityHint || Worst(nil) != "" {
		t.Errorf("sorted %q", got)
	}
}

func BenchmarkAnalyze1500JPEG(b *testing.B) {
	art := artwork(1500, 1500, 20)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, art, &jpeg.Options{Quality: 90}); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := Analyze(data, 500); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAnalyze1500PNG(b *testing.B) {
	data := func() []byte {
		var buf bytes.Buffer
		_ = png.Encode(&buf, artwork(1500, 1500, 20))
		return buf.Bytes()
	}()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := Analyze(data, 500); err != nil {
			b.Fatal(err)
		}
	}
}
