package covercheck

import "math"

// upscaledFrom reports the estimated real shorter side (in pixels) of an image
// that looks enlarged by 2 or 4 times, or 0.
//
// The crop is halved (box filter) and enlarged again (bilinear). What is lost,
// the energy of the top octave, is small in an image that was enlarged: its
// finest details are interpolated, not real. The same is measured one and two
// octaves further down, which says how many octaves are empty.
func (sc *scratch) upscaledFrom(c *grayCrop, short int) int {
	n := c.w * c.h
	// Buffers: levels 0 to 3 and a line buffer.
	sc.f32 = grow(sc.f32, n+n/4+n/16+n/64+n/2, false)
	l0 := sc.f32[:n]
	l1 := sc.f32[n : n+n/4]
	l2 := sc.f32[n+n/4 : n+n/4+n/16]
	l3 := sc.f32[n+n/4+n/16 : n+n/4+n/16+n/64]
	tmp := sc.f32[n+n/4+n/16+n/64:]
	var sum, sq float64
	for i, v := range c.pix {
		l0[i] = float32(v)
		sum += float64(v)
		sq += float64(v) * float64(v)
	}
	mean := sum / float64(n)
	if math.Sqrt(sq/float64(n)-mean*mean) < flatStdMax {
		return 0
	}
	b1 := octaveEnergy(l0, l1, tmp, c.w, c.h)
	b2 := octaveEnergy(l1, l2, tmp, c.w/2, c.h/2)
	b3 := octaveEnergy(l2, l3, tmp, c.w/4, c.h/4)

	switch {
	case b3 >= upscaleMinDetail && b2 < upscale4Ratio*b3 && b1 < upscale4Top*b3:
		return short / 4
	case b2 >= upscaleMinDetail && b1 < upscaleRatio*b2 && b1*b3 < upscaleKnee*b2*b2:
		return short / 2
	}
	return 0
}

// octaveEnergy halves src (w by h) into dst and returns the mean squared
// difference between src and dst enlarged again. tmp must hold w*h/2 values.
func octaveEnergy(src, dst, tmp []float32, w, h int) float64 {
	hw, hh := w/2, h/2
	for y := range hh {
		for x := range hw {
			a, b := src[2*y*w+2*x], src[2*y*w+2*x+1]
			c, d := src[(2*y+1)*w+2*x], src[(2*y+1)*w+2*x+1]
			dst[y*hw+x] = (a + b + c + d) / 4
		}
	}
	// Enlarge horizontally into tmp (w by hh) ...
	for y := range hh {
		row, out := dst[y*hw:(y+1)*hw], tmp[y*w:(y+1)*w]
		for x, v := range row {
			l, r := row[max(x-1, 0)], row[min(x+1, hw-1)]
			out[2*x] = 0.75*v + 0.25*l
			out[2*x+1] = 0.75*v + 0.25*r
		}
	}
	// ... and vertically, comparing with the source on the way.
	var sum float64
	for y := range hh {
		cur := tmp[y*w : (y+1)*w]
		prev, next := tmp[max(y-1, 0)*w:], tmp[min(y+1, hh-1)*w:]
		for i, v := range cur {
			u0 := 0.75*v + 0.25*prev[i]
			u1 := 0.75*v + 0.25*next[i]
			d0, d1 := float64(src[2*y*w+i]-u0), float64(src[(2*y+1)*w+i]-u1)
			sum += d0*d0 + d1*d1
		}
	}
	return sum / float64(w*h)
}

// blockiness is the ratio of the mean brightness step across 8x8 block
// boundaries to the mean step inside the blocks, over the whole crop. About 1
// for an image without blocks, clearly more for strongly compressed JPEGs.
func blockiness(c *grayCrop) (float64, bool) {
	var edge, inner [8]float64 // by column (or row) modulo 8
	for y := range c.h {
		row := c.pix[y*c.w : (y+1)*c.w]
		for x := 1; x < c.w; x++ {
			edge[x&7] += math.Abs(float64(row[x]) - float64(row[x-1]))
		}
	}
	for y := 1; y < c.h; y++ {
		row, prev := c.pix[y*c.w:(y+1)*c.w], c.pix[(y-1)*c.w:y*c.w]
		for x, v := range row {
			inner[y&7] += math.Abs(float64(v) - float64(prev[x]))
		}
	}
	// edge[k] holds horizontal steps by column, inner[k] vertical steps by row;
	// class 0 is the block boundary in both.
	// Column 0 has no step to its left, so it has one boundary less than the others.
	b := (edge[0]/float64(c.h*(c.w/8-1)) + inner[0]/float64((c.h/8-1)*c.w)) / 2
	var in float64
	for k := 1; k < 8; k++ {
		in += edge[k]/float64(c.h*(c.w/8)) + inner[k]/float64((c.h/8)*c.w)
	}
	in /= 14
	if in < blockyMinStep {
		return 0, false
	}
	return b / in, true
}
