package covercheck

import (
	"image"
	"math"
	"slices"
)

// Sides of the image, in the order they are reported.
const (
	sideTop = iota
	sideRight
	sideBottom
	sideLeft
)

var sideNames = [4]string{"top", "right", "bottom", "left"}

// edge describes how far background reaches into the image from one side.
type edge struct {
	bg    [3]int
	tol   int
	depth []int // per line of the side: pixels of background from the edge
	// span is the image size across the side (depth direction).
	span int
	// valid is true when the side has a straight-enough border of its own.
	valid bool
	med   float64 // median depth as a share of span
	slope float64 // depth change per line
	rms   float64 // residual of the line fit, share of the shorter image side
	rough bool    // the edge is ragged or wavy
	// framed is the share of lines where the background resumes behind
	// something that isn't the picture: type or a logo in the margin.
	framed float64
}

// geometry looks for borders and skew on a small copy of the image.
func (sc *scratch) geometry(img image.Image) []Issue {
	wk := sc.workingCopy(img)
	if wk.w < 32 || wk.h < 32 || lumaStd(wk) < flatStdMax {
		return nil
	}
	var edges [4]edge
	sc.mask = grow(sc.mask, wk.w*wk.h, true)
	covered := 0
	for s := range edges {
		e := &edges[s]
		n, span := wk.w, wk.h
		if s == sideLeft || s == sideRight {
			n, span = wk.h, wk.w
		}
		e.span = span
		e.bg, e.tol = wk.background(s)
		sc.profiles[s] = grow(sc.profiles[s], n, false)
		e.depth = sc.profiles[s]
		for i := range n {
			base, step := wk.line(s, i)
			e.depth[i] = wk.walk(base, step, span/2, e)
			for k := range e.depth[i] {
				o := base/3 + k*step/3
				if sc.mask[o] == 0 {
					sc.mask[o] = 1
					covered++
				}
			}
		}
	}
	if float64(covered) > maxMaskShare*float64(wk.w*wk.h) {
		return nil // mostly background: a minimal design
	}

	var border []string
	maxDepth := 0.0
	for s := range edges {
		e := &edges[s]
		if sc.judge(wk, s, e) {
			border = append(border, sideNames[s])
			maxDepth = max(maxDepth, e.med)
		}
	}
	if len(border) < minBorderSides || partOfArtwork(&edges) {
		return nil
	}
	issues := []Issue{{Code: CodeBorder, Severity: SeverityProblem, Value: round(maxDepth*100, 1), Sides: border}}

	// Skew: the straight edges all lean the same way.
	var angles []float64
	for s := range edges {
		e := &edges[s]
		if !e.valid {
			continue
		}
		b := e.slope
		if s == sideBottom || s == sideLeft {
			b = -b
		}
		angles = append(angles, degrees(b))
	}
	if len(angles) >= 2 {
		mean := 0.0
		for _, a := range angles {
			mean += a
		}
		mean /= float64(len(angles))
		agree := true
		for _, a := range angles {
			agree = agree && math.Abs(a-mean) <= skewSpread
		}
		if agree && math.Abs(mean) >= skewMin {
			issues = append(issues, Issue{Code: CodeSkewed, Severity: SeverityProblem, Value: round(mean, 1)})
		}
	}
	return issues
}

// degrees is the angle of an edge with this slope.
func degrees(slope float64) float64 { return math.Atan(slope) * 180 / math.Pi }

// partOfArtwork reports whether the judged sides show that the plain ground
// belongs to the picture (a designed frame or background), so that nothing is
// reported although some sides look like a margin. The thresholds say why.
func partOfArtwork(edges *[4]edge) bool {
	for s := range edges {
		e := &edges[s]
		if !e.valid {
			if e.med > openGroundDepth {
				return true // the ground goes in deep without a straight, sharp end
			}
			continue
		}
		if e.rough || // a figure or lettering reaches into the ground
			e.framed > framedMax || // type or a logo in the margin
			e.rms > cutMaxRMS || // not a cut edge
			max(e.bg[0], e.bg[1], e.bg[2])-min(e.bg[0], e.bg[1], e.bg[2]) > marginMaxChroma {
			return true
		}
	}
	return evenFrame(edges)
}

// evenFrame reports whether all four sides have a straight border of the same
// width: a designed frame.
func evenFrame(edges *[4]edge) bool {
	lo, hi := 1.0, 0.0
	for s := range edges {
		e := &edges[s]
		if !e.valid || math.Abs(degrees(e.slope)) > frameMaxAngle {
			return false
		}
		lo, hi = min(lo, e.med), max(hi, e.med)
	}
	return hi-lo <= max(frameSpread, frameSpreadShare*hi)
}

// lumaStd is the standard deviation of the brightness of the image.
func lumaStd(wk rgbImage) float64 {
	var sum, sq float64
	n := wk.w * wk.h
	for i := 0; i < n; i++ {
		v := float64(int(wk.pix[3*i])+int(wk.pix[3*i+1])+int(wk.pix[3*i+2])) / 3
		sum += v
		sq += v * v
	}
	mean := sum / float64(n)
	return math.Sqrt(max(0, sq/float64(n)-mean*mean))
}

// line returns the offset of the first pixel of line i of a side and the
// offset step towards the inside.
func (wk rgbImage) line(side, i int) (base, step int) {
	switch side {
	case sideTop:
		return i * 3, wk.w * 3
	case sideBottom:
		return ((wk.h-1)*wk.w + i) * 3, -wk.w * 3
	case sideLeft:
		return i * wk.w * 3, 3
	default:
		return (i*wk.w + wk.w - 1) * 3, -3
	}
}

// background estimates the background colour of a side as the median of its
// outer strip, and how much colour difference still counts as the same.
func (wk rgbImage) background(side int) (bg [3]int, tol int) {
	var hist [3][256]int32
	n := wk.w
	if side == sideLeft || side == sideRight {
		n = wk.h
	}
	for i := range n {
		base, step := wk.line(side, i)
		for k := range borderRing {
			o := base + k*step
			hist[0][wk.pix[o]]++
			hist[1][wk.pix[o+1]]++
			hist[2][wk.pix[o+2]]++
		}
	}
	total := int32(n * borderRing) //nolint:gosec // at most a few thousand
	sigma := 0.0
	for c := range 3 {
		med := histQuantile(hist[c][:], total/2)
		bg[c] = med
		var dev [256]int32
		for v, cnt := range hist[c] {
			dev[abs(v-med)] += cnt
		}
		sigma = max(sigma, 1.4826*float64(histQuantile(dev[:], total/2)))
	}
	return bg, min(max(int(4*sigma)+8, tolMin), tolMax)
}

// histQuantile returns the first bin where the running count exceeds rank.
func histQuantile(h []int32, rank int32) int {
	var run int32
	for v, c := range h {
		run += c
		if run > rank {
			return v
		}
	}
	return len(h) - 1
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func dist3(p []uint8, c [3]int) int {
	return max(abs(int(p[0])-c[0]), abs(int(p[1])-c[1]), abs(int(p[2])-c[2]))
}

// walk goes from the edge inwards along one line while the pixels still look
// like the background and returns how far it got. The reference colour follows
// slow gradients; a step above the tolerance (twice in a row, so single noisy
// pixels don't stop it) ends the walk.
func (wk rgbImage) walk(base, step, limit int, e *edge) int {
	ref := [3]int{e.bg[0] << 4, e.bg[1] << 4, e.bg[2] << 4}
	for k := range limit {
		o := base + k*step
		p := wk.pix[o : o+3 : o+3]
		cur := [3]int{ref[0] >> 4, ref[1] >> 4, ref[2] >> 4}
		if dist3(p, cur) > e.tol {
			if dist3(wk.pix[o+step:o+step+3], cur) > e.tol {
				return k
			}
			continue // an isolated outlier
		}
		for c := range 3 {
			ref[c] += (int(p[c])<<4 - ref[c]) >> 3
			if abs(ref[c]>>4-e.bg[c]) > 2*e.tol {
				return k // drifted too far: a ramp, not a background
			}
		}
	}
	return limit
}

// judge decides whether a side has a border and fits a line to its edge. The
// ends of the side are left out: there the perpendicular borders reach in.
// e.med is set for every side long enough to judge, also without a border.
func (sc *scratch) judge(wk rgbImage, side int, e *edge) bool {
	n := len(e.depth)
	lo, hi := int(float64(n)*trimFrac), n-int(float64(n)*trimFrac)
	if hi-lo < 8 {
		return false
	}
	sc.sorted = grow(sc.sorted, hi-lo, false)
	copy(sc.sorted, e.depth[lo:hi])
	slices.Sort(sc.sorted)
	e.med = float64(sc.sorted[len(sc.sorted)/2]) / float64(e.span)
	if e.med < borderMin || e.med > borderMax {
		return false
	}
	deep, edgy := 0, 0
	for _, d := range e.depth {
		if d == 0 {
			edgy++ // the very edge is not background: it isn't one plain colour
		}
	}
	if float64(edgy) > (1-borderEdgeShare)*float64(n) {
		return false
	}
	for _, d := range e.depth[lo:hi] {
		if float64(d) >= borderMax*float64(e.span) {
			deep++
		}
	}
	if float64(deep) > borderMaxDeepShare*float64(hi-lo) {
		return false
	}
	// A real border ends in a sharp edge: the content just behind it differs
	// clearly from the background.
	sc.ints = grow(sc.ints, hi-lo, false)
	for i := lo; i < hi; i++ {
		base, step := wk.line(side, i)
		o := base + min(e.depth[i]+3, e.span-1)*step
		sc.ints[i-lo] = dist3(wk.pix[o:o+3], e.bg)
	}
	slices.Sort(sc.ints)
	if sc.ints[len(sc.ints)/2] < max(contrastMin, 2*e.tol) {
		return false
	}
	if !wk.interiorDiffers(e) {
		return false
	}
	e.framed = wk.framedShare(side, e, lo, hi)
	e.slope, e.rms, e.rough = fitProfile(e.depth, float64(min(wk.w, wk.h)))
	e.valid = true
	return true
}

// framedShare is the share of lines (lo to hi) of a side where, shortly behind
// the first content, the background colour returns for a few pixels. That is
// how a designed frame with a title or logo in the margin looks; a scanner
// border is followed by the picture itself.
func (wk rgbImage) framedShare(side int, e *edge, lo, hi int) float64 {
	if e.tol > framedMaxTol {
		return 0 // a noisy background (a table) comes back by chance
	}
	run := max(4, e.span/100)
	reach := e.span / 4
	framed := 0
	for i := lo; i < hi; i++ {
		base, step := wk.line(side, i)
		start := e.depth[i]
		if start >= e.span/2 {
			continue
		}
		cnt := 0
		for k := start; k < min(start+reach, e.span); k++ {
			o := base + k*step
			if dist3(wk.pix[o:o+3], e.bg) <= e.tol {
				cnt++
				if cnt >= run {
					framed++
					break
				}
			} else {
				cnt = 0
			}
		}
	}
	return float64(framed) / float64(hi-lo)
}

// interiorDiffers checks that the middle of the image isn't mostly the
// background colour; for black and white borders it has to differ clearly.
func (wk rgbImage) interiorDiffers(e *edge) bool {
	var same, n, sum int
	for y := wk.h / 4; y < wk.h*3/4; y += 2 {
		for x := wk.w / 4; x < wk.w*3/4; x += 2 {
			o := (y*wk.w + x) * 3
			d := dist3(wk.pix[o:o+3], e.bg)
			if d <= 2*e.tol {
				same++
			}
			sum += d
			n++
		}
	}
	if n == 0 {
		return false
	}
	bw := max(e.bg[0], e.bg[1], e.bg[2]) < 30 || min(e.bg[0], e.bg[1], e.bg[2]) > 225
	if bw {
		return float64(same)/float64(n) <= plainInsideBW && sum/n >= bwInteriorDist
	}
	return float64(same)/float64(n) <= plainInside
}

// fitProfile fits a line to the middle of a depth profile, ignoring outliers.
// It returns the slope, the residual relative to side, and whether the edge is
// too uneven to be a line.
func fitProfile(depth []int, side float64) (slope, rms float64, rough bool) {
	trim := int(float64(len(depth)) * trimFrac)
	lo, hi := trim, len(depth)-trim
	if hi-lo < 8 {
		return 0, 0, false
	}
	// fit is a least squares line over the lines keep accepts (nil: all).
	fit := func(keep func(int) bool) (a, b float64) {
		var n, sx, sy, sxx, sxy float64
		for i := lo; i < hi; i++ {
			if keep != nil && !keep(i) {
				continue
			}
			x, y := float64(i), float64(depth[i])
			n++
			sx += x
			sy += y
			sxx += x * x
			sxy += x * y
		}
		den := n*sxx - sx*sx
		if n < 2 || den == 0 {
			return sy / max(n, 1), 0
		}
		b = (n*sxy - sx*sy) / den
		return (sy - b*sx) / n, b
	}
	a, b := fit(nil)
	// Drop outliers (a noisy pixel that stopped the walk early) and fit again.
	res := make([]float64, 0, hi-lo)
	for i := lo; i < hi; i++ {
		res = append(res, math.Abs(float64(depth[i])-(a+b*float64(i))))
	}
	sorted := slices.Clone(res)
	slices.Sort(sorted)
	limit := 4 * max(1.4826*sorted[len(sorted)/2], 0.75)
	dropped := 0
	for _, r := range res {
		if r > limit {
			dropped++
		}
	}
	a0, b0 := a, b
	keep := func(i int) bool { return math.Abs(float64(depth[i])-(a0+b0*float64(i))) <= limit }
	a, b = fit(keep)
	var sq, n float64
	for i := lo; i < hi; i++ {
		if keep(i) {
			r := float64(depth[i]) - (a + b*float64(i))
			sq += r * r
			n++
		}
	}
	rms = math.Sqrt(sq/max(n, 1)) / side
	rough = rms > roughRMS || float64(dropped) > roughDropped*float64(hi-lo)
	return b, rms, rough
}
