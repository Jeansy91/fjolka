package covercheck

import (
	"image"
	"image/color"
	"math"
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
	wantNone(t, analyze(t, encodePNG(t, titled)), CodeBorder, CodeSkewed, CodeUnevenEdges)
}
