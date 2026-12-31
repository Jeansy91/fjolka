package covercheck

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	xdraw "golang.org/x/image/draw"
)

// Regression tests for false alarms seen on real covers: designed frames with
// a title in the margin and minimalist artwork.

// disc draws a filled circle the way a vector tool exports it: drawn at four
// times the size and scaled down with a sharpening filter, which leaves faint
// ringing around the edge.
func disc(img *image.NRGBA, cx, cy, r float64, c color.NRGBA) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	big := image.NewNRGBA(image.Rect(0, 0, 4*w, 4*h))
	bg := img.NRGBAAt(0, 0)
	for y := range 4 * h {
		for x := range 4 * w {
			if math.Hypot(float64(x)/4-cx, float64(y)/4-cy) <= r {
				big.SetNRGBA(x, y, c)
			} else {
				big.SetNRGBA(x, y, bg)
			}
		}
	}
	xdraw.CatmullRom.Scale(img, img.Bounds(), big, big.Bounds(), xdraw.Src, nil)
}

func TestMinimalistCoverIsNotBlocky(t *testing.T) {
	for _, size := range []int{600, 1000} {
		for _, bg := range []color.NRGBA{{255, 255, 255, 255}, {20, 20, 20, 255}} {
			img := image.NewNRGBA(image.Rect(0, 0, size, size))
			fill(img, bg)
			disc(img, float64(size)/2, float64(size)/2, float64(size)/10, color.NRGBA{220, 30, 30, 255})
			wantNone(t, analyze(t, encodePNG(t, img)), CodeBlocky, CodeBorder, CodeUpscaled)
		}
	}
}

// A white frame with a title line in the top margin (as on many sleeves) is
// design; the same frame without the title is a border.
func TestDesignedFrameWithTitle(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	framed := bordered(artwork(900, 900, 21), white, 90, 60, 60, 60)
	plain := analyze(t, encodePNG(t, framed))
	if find(plain, CodeBorder) == nil {
		t.Fatalf("frame without title should be a border: %+v", plain.Issues)
	}
	titled := bordered(artwork(900, 900, 21), white, 90, 60, 60, 60)
	// Title: dark letter-like blocks in the upper part of the top margin,
	// white gap below, then the picture.
	for x := 70; x < titled.Bounds().Dx()-70; x += 24 {
		for y := 22; y < 52; y++ {
			for xx := x; xx < x+14; xx++ {
				titled.SetNRGBA(xx, y, color.NRGBA{20, 20, 20, 255})
			}
		}
	}
	wantNone(t, analyze(t, encodePNG(t, titled)), CodeBorder, CodeSkewed)
}

// busy is artwork with a strong fine pattern, so that no side of it looks like
// a plain ground, as needed where only some sides get a margin.
func busy(w, h int, seed uint64) *image.NRGBA {
	img := artwork(w, h, seed)
	rng := rand.New(rand.NewPCG(seed, 11))
	const cell = 8
	for y := 0; y < h; y += cell {
		for x := 0; x < w; x += cell {
			d := rng.IntN(161) - 80
			for yy := y; yy < min(y+cell, h); yy++ {
				for xx := x; xx < min(x+cell, w); xx++ {
					o := img.PixOffset(xx, yy)
					for c := range 3 {
						img.Pix[o+c] = uint8(min(max(int(img.Pix[o+c])+d, 20), 170))
					}
				}
			}
		}
	}
	return img
}

// Each rule that takes a plain ground for part of the artwork, next to the
// same picture without the sign, which is reported.
func TestDesignIsNotABorder(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	margins := func(c color.NRGBA, top, right, bottom, left int) *image.NRGBA {
		return bordered(artwork(900, 900, 31), c, top, right, bottom, left)
	}
	unequal := func() *image.NRGBA { return margins(white, 50, 70, 40, 60) }

	// A figure that reaches from the picture into the top margin.
	figure := unequal()
	for y := 8; y < 50; y++ {
		half := (y - 8) * 4
		for x := 500 - half; x < 500+half; x++ {
			figure.SetNRGBA(x, y, color.NRGBA{30, 30, 30, 255})
		}
	}
	// White top and bottom, and a right side that fades into white.
	fading := func() *image.NRGBA { return bordered(busy(1000, 880, 32), white, 50, 0, 70, 0) }
	open := fading()
	for y := 50; y < 930; y++ {
		for x := 860; x < 1000; x++ {
			a := min(float64(x-860)/100, 1)
			o := open.PixOffset(x, y)
			for c := range 3 {
				open.Pix[o+c] = uint8(float64(open.Pix[o+c])*(1-a) + 255*a)
			}
		}
	}
	// A top edge that is slightly wavy: too little to be rough, not a cut.
	wavy := unequal()
	for x := 60; x < 960; x++ {
		for y := 50; y < 57+int(math.Round(7*math.Sin(float64(x)/23))); y++ {
			wavy.SetNRGBA(x, y, white)
		}
	}

	for name, c := range map[string]struct{ design, control *image.NRGBA }{
		"equal frame":      {margins(white, 50, 50, 50, 50), unequal()},
		"figure in ground": {figure, unequal()},
		"ground on a side": {open, fading()},
		"wavy edge":        {wavy, unequal()},
		"saturated margin": {margins(color.NRGBA{200, 30, 30, 255}, 50, 70, 40, 60), margins(color.NRGBA{200, 200, 200, 255}, 50, 70, 40, 60)},
	} {
		t.Run(name, func(t *testing.T) {
			wantNone(t, analyze(t, encodePNG(t, c.design)), CodeBorder, CodeSkewed)
			if res := analyze(t, encodePNG(t, c.control)); find(res, CodeBorder) == nil {
				t.Errorf("control: %+v", res.Issues)
			}
		})
	}
}

func TestScanMargins(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{12, 12, 12, 255}
	for name, c := range map[string]struct {
		img   *image.NRGBA
		sides []string
		skew  float64
	}{
		"unequal white":   {bordered(artwork(900, 900, 33), white, 50, 70, 40, 60), []string{"top", "right", "bottom", "left"}, 0},
		"top and bottom":  {bordered(busy(1000, 872, 34), white, 64, 0, 64, 0), []string{"top", "bottom"}, 0},
		"thin, two sides": {bordered(busy(980, 978, 35), white, 0, 20, 22, 0), []string{"right", "bottom"}, 0},
		"dark":            {bordered(artwork(900, 900, 36), dark, 40, 30, 55, 45), []string{"top", "right", "bottom", "left"}, 0},
		"skewed":          {rotated(artwork(850, 850, 37), 1000, 1.5), []string{"top", "right", "bottom", "left"}, 1.5},
	} {
		t.Run(name, func(t *testing.T) {
			res := analyze(t, encodePNG(t, c.img))
			if b := find(res, CodeBorder); b == nil || !slices.Equal(b.Sides, c.sides) {
				t.Errorf("border: %+v", res.Issues)
			}
			sk := find(res, CodeSkewed)
			if (c.skew == 0) != (sk == nil) || (sk != nil && math.Abs(sk.Value-c.skew) > 0.5) {
				t.Errorf("skew: %+v", res.Issues)
			}
		})
	}
}
