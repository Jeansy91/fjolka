package covercheck

import (
	"image"
	"image/color"
)

// rgbImage is a small RGB copy of the cover, 3 bytes per pixel.
type rgbImage struct {
	w, h int
	pix  []uint8
}

// grayCrop is a full-resolution greyscale part of the cover. Its origin lies on
// the 8x8 block grid of the image.
type grayCrop struct {
	w, h int
	pix  []uint8
}

// crop copies the greyscale of a w by h area at (x0, y0) (relative to the
// image bounds).
func (sc *scratch) crop(img image.Image, x0, y0, w, h int) *grayCrop {
	sc.gray = grow(sc.gray, w*h, false)
	out := sc.gray
	b := img.Bounds()
	x0, y0 = b.Min.X+x0, b.Min.Y+y0
	switch m := img.(type) {
	case *image.YCbCr:
		for y := range h {
			o := m.YOffset(x0, y0+y)
			copy(out[y*w:(y+1)*w], m.Y[o:o+w])
		}
	case *image.Gray:
		for y := range h {
			o := m.PixOffset(x0, y0+y)
			copy(out[y*w:(y+1)*w], m.Pix[o:o+w])
		}
	case *image.NRGBA:
		for y := range h {
			o := m.PixOffset(x0, y0+y)
			for x := range w {
				p := m.Pix[o+4*x : o+4*x+4 : o+4*x+4]
				out[y*w+x] = luma(over(p[0], p[3]), over(p[1], p[3]), over(p[2], p[3]))
			}
		}
	case *image.RGBA:
		for y := range h {
			o := m.PixOffset(x0, y0+y)
			for x := range w {
				p := m.Pix[o+4*x : o+4*x+4 : o+4*x+4]
				out[y*w+x] = luma(p[0]+(255-p[3]), p[1]+(255-p[3]), p[2]+(255-p[3]))
			}
		}
	default:
		for y := range h {
			for x := range w {
				r, g, bl := rgb8(img.At(x0+x, y0+y))
				out[y*w+x] = luma(r, g, bl)
			}
		}
	}
	return &grayCrop{w: w, h: h, pix: out}
}

// over composes a non-premultiplied channel on white.
func over(c, a uint8) uint8 {
	if a == 255 {
		return c
	}
	return uint8((uint32(c)*uint32(a) + 255*uint32(255-a)) / 255) //nolint:gosec // at most 255
}

func luma(r, g, b uint8) uint8 {
	return uint8((299*uint32(r) + 587*uint32(g) + 114*uint32(b) + 500) / 1000) //nolint:gosec // at most 255
}

// rgb8 converts any colour to 8 bit RGB on a white background.
func rgb8(c color.Color) (r, g, b uint8) {
	r16, g16, b16, a16 := c.RGBA()
	white := 0xffff - a16
	return uint8((r16 + white) >> 8), uint8((g16 + white) >> 8), uint8((b16 + white) >> 8) //nolint:gosec // at most 255
}

// workingCopy averages the image down to at most workSize pixels on the longer
// side (by boxes of source pixels) and stores it in sc.work.
func (sc *scratch) workingCopy(img image.Image) rgbImage {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if m := max(sw, sh); m > workSize {
		dw, dh = max(1, sw*workSize/m), max(1, sh*workSize/m)
	}
	sc.sums = grow(sc.sums, dw*dh*3, true)
	sc.counts = grow(sc.counts, dw+dh, true)
	cx, cy := sc.counts[:dw], sc.counts[dw:]
	sc.xmap = grow(sc.xmap, sw, false)
	for x := range sw {
		d := x * dw / sw
		sc.xmap[x] = d
		cx[d]++
	}
	for y := range sh {
		cy[y*dh/sh]++
	}
	sums, xmap := sc.sums, sc.xmap
	ycc := false
	switch m := img.(type) {
	case *image.YCbCr:
		ycc = true
		for y := range sh {
			row := sums[(y*dh/sh)*dw*3:]
			yo := m.YOffset(b.Min.X, b.Min.Y+y)
			for x := range sw {
				c := m.COffset(b.Min.X+x, b.Min.Y+y)
				o := xmap[x] * 3
				row[o] += uint32(m.Y[yo+x])
				row[o+1] += uint32(m.Cb[c])
				row[o+2] += uint32(m.Cr[c])
			}
		}
	case *image.NRGBA:
		for y := range sh {
			row := sums[(y*dh/sh)*dw*3:]
			po := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := range sw {
				p := m.Pix[po+4*x : po+4*x+4 : po+4*x+4]
				o := xmap[x] * 3
				row[o] += uint32(over(p[0], p[3]))
				row[o+1] += uint32(over(p[1], p[3]))
				row[o+2] += uint32(over(p[2], p[3]))
			}
		}
	case *image.RGBA:
		for y := range sh {
			row := sums[(y*dh/sh)*dw*3:]
			po := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := range sw {
				p := m.Pix[po+4*x : po+4*x+4 : po+4*x+4]
				o := xmap[x] * 3
				w := 255 - p[3]
				row[o] += uint32(min(255, uint16(p[0])+uint16(w)))
				row[o+1] += uint32(min(255, uint16(p[1])+uint16(w)))
				row[o+2] += uint32(min(255, uint16(p[2])+uint16(w)))
			}
		}
	case *image.Gray:
		for y := range sh {
			row := sums[(y*dh/sh)*dw*3:]
			po := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := range sw {
				v := uint32(m.Pix[po+x])
				o := xmap[x] * 3
				row[o] += v
				row[o+1] += v
				row[o+2] += v
			}
		}
	default:
		for y := range sh {
			row := sums[(y*dh/sh)*dw*3:]
			for x := range sw {
				r, g, bl := rgb8(img.At(b.Min.X+x, b.Min.Y+y))
				o := xmap[x] * 3
				row[o] += uint32(r)
				row[o+1] += uint32(g)
				row[o+2] += uint32(bl)
			}
		}
	}
	sc.work = grow(sc.work, dw*dh*3, false)
	for y := range dh {
		for x := range dw {
			n := cx[x] * cy[y]
			o := (y*dw + x) * 3
			a, bb, c := sums[o]/n, sums[o+1]/n, sums[o+2]/n
			if ycc {
				a, bb, c = rgbFromYCbCr(a, bb, c)
			}
			sc.work[o], sc.work[o+1], sc.work[o+2] = uint8(a), uint8(bb), uint8(c) //nolint:gosec // averages of 8 bit values
		}
	}
	return rgbImage{w: dw, h: dh, pix: sc.work}
}

func rgbFromYCbCr(y, cb, cr uint32) (r, g, b uint32) {
	rr, gg, bb := color.YCbCrToRGB(uint8(y), uint8(cb), uint8(cr)) //nolint:gosec // averages of 8 bit values
	return uint32(rr), uint32(gg), uint32(bb)
}
