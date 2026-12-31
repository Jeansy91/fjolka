package covercheck

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registers the JPEG decoder
	_ "image/png"  // registers the PNG decoder
	"math"
	"slices"
	"sync"

	_ "golang.org/x/image/webp" // registers the WebP decoder
)

// Issue codes. The web app knows them by name.
const (
	CodeLowResolution    = "low_resolution"
	CodeUpscaled         = "upscaled"
	CodeJPEGQuality      = "jpeg_quality"
	CodeBlocky           = "blocky"
	CodeNotSquare        = "not_square"
	CodeBorder           = "border"
	CodeSkewed           = "skewed"
	CodeParentalAdvisory = "parental_advisory"
)

// Severities of an issue.
const (
	SeverityProblem = "problem"
	SeverityHint    = "hint"
)

// Issue is one thing wrong with a cover.
type Issue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	// Value is a number that says more, see docs/covercheck.md; 0 means none.
	Value float64 `json:"value,omitempty"`
	// Sides lists the sides of the image the issue is about.
	Sides []string `json:"sides,omitempty"`
}

// Result is what Analyze finds out about an image.
type Result struct {
	Width, Height int
	// Format is "jpeg", "png" or "webp".
	Format string
	Issues []Issue
}

var (
	// ErrTooLarge means the image has more than MaxPixels pixels.
	ErrTooLarge = errors.New("image has more than 50 megapixels")
	// ErrUnsupported means the data is no JPEG, PNG or WebP image we can decode.
	ErrUnsupported = errors.New("not a decodable JPEG, PNG or WebP image")
)

// Thresholds. They are meant to be conservative: a false alarm costs an admin
// more than a miss.
const (
	// MaxPixels is the largest image (width times height) that is decoded.
	MaxPixels = 50_000_000
	// workSize is the longer side of the downscaled copy used for geometry.
	workSize = 512
	// cropSize is the largest side of the full-resolution centre crop.
	cropSize = 512
	// minCrop is the smallest crop (a multiple of 8) the pixel-level checks accept.
	minCrop = 64

	// squareTolerance is how far width/height may be from 1 before the cover
	// counts as not square.
	squareTolerance = 0.02

	// upscaleMinSide is the shorter side from which upscaling is looked for;
	// smaller images are reported as low resolution anyway.
	upscaleMinSide = 600
	// upscaleRatio: when an image was enlarged 2x, its top octave (what is lost
	// by halving and enlarging it again) holds less than this share of the
	// energy of the octave below. Sharp photographs measure about 0.7, soft ones
	// 0.2 to 0.4, enlarged ones 0.15 to 0.3.
	upscaleRatio = 0.3
	// upscaleKnee: the drop from the second to the top octave has to be this
	// much steeper than the one from the third to the second; a soft picture
	// drops evenly, an enlarged one has a knee.
	upscaleKnee = 0.45
	// upscale4Ratio and upscale4Top: enlarged 4x, the second octave holds less
	// than upscale4Ratio of the third and the top one less than upscale4Top.
	upscale4Ratio, upscale4Top = 0.3, 0.12
	// upscaleMinDetail is the smallest energy (mean squared grey levels) of the
	// reference octave. Below it the crop is too smooth to tell anything.
	upscaleMinDetail = 4.0

	// jpegProblemQuality and jpegHintQuality are the estimated quality below
	// which a JPEG is a problem or a hint.
	jpegProblemQuality = 60
	jpegHintQuality    = 75
	// jpegFitTolerance is the mean relative deviation of a quantisation table
	// from the closest IJG table up to which we trust the quality estimate.
	// Tables of other encoders are skipped.
	jpegFitTolerance = 0.08

	// blockyRatio is the ratio of the mean pixel step across 8x8 block
	// boundaries to the mean step inside blocks from which an image is blocky.
	blockyRatio = 1.5
	// Blockiness is only reported for JPEGs that don't have a quality of
	// jpegHintQuality or better, and for images of unknown history.
	// blockyMinStep is the smallest in-block step (grey levels) the ratio is
	// computed for; flat images have none.
	blockyMinStep = 0.1
	// blockyRatioLossless is the same for PNG and WebP, where blocks can only
	// come from an earlier JPEG. A minimalist cover (one shape on a flat
	// ground) reaches 1.7 by chance, because its few edges bunch up at certain
	// columns; real JPEG blocks at low quality measure 2.5 and more.
	blockyRatioLossless = 2.2

	// flatStdMax: below this standard deviation of the luminance the whole
	// image is flat colour and has no border to speak of.
	flatStdMax = 6.0
	// maxMaskShare: if background reaches this share of the image the cover is
	// a minimal design, not a bordered picture.
	maxMaskShare = 0.55
	// borderMin is the median depth, as a share of the image side, from which
	// a side has a border.
	borderMin = 0.015
	// borderMax: a "border" deeper than this is part of the design.
	borderMax = 0.20
	// borderMaxDeepShare is the share of lines of a side whose background
	// reaches deeper than borderMax; more than that and it isn't a border.
	borderMaxDeepShare = 0.10
	// borderEdgeShare is the share of lines of a side whose first pixels have to
	// look like the background; the edge of a bordered image is one plain colour.
	borderEdgeShare = 0.85
	// minBorderSides is the number of sides that need a border before any is
	// reported; one plain strip (a sky) is a design, not a border.
	minBorderSides = 2
	// borderRing is the width in pixels of the edge strip the background colour
	// is estimated from.
	borderRing = 2
	// tolMin and tolMax bound the colour distance (largest channel difference)
	// that still counts as background; it grows with the noise of the edge.
	tolMin, tolMax = 14, 32
	// contrastMin is the colour distance the first content pixels must have from
	// the background, so that the edge is a sharp one.
	contrastMin = 40
	// plainInside is the largest share of the centre of the image that may look
	// like the background; black and white borders use plainInsideBW.
	plainInside, plainInsideBW = 0.5, 0.2
	// bwInteriorDist is the mean colour distance the interior needs from a black or white border.
	bwInteriorDist = 30
	// framedMax is the share of lines of a bordered side behind whose first
	// content the background returns (type in the margin); above it the
	// "border" is a designed frame and nothing is reported.
	framedMax = 0.3
	// framedMaxTol is the largest background tolerance (noise of the margin)
	// the frame test is done for: it needs a plain margin.
	framedMaxTol = 20
	// trimFrac is the share of a side's line dropped at both ends before a line
	// is fitted to its profile (corners).
	trimFrac = 0.12
	// roughRMS is the residual of the line fit, as a share of the shorter
	// side, from which an edge is ragged or wavy, and roughDropped the share of
	// outliers of the fit from which it is. A rough side means a figure or
	// lettering reaches into the plain ground, so no border is reported.
	roughRMS, roughDropped = 0.008, 0.15
	// openGroundDepth: a side without a border of its own whose plain colour
	// still reaches this share of the image (median) has a ground that doesn't
	// end in a straight sharp edge; it belongs to the artwork.
	openGroundDepth = 0.02
	// A scan is rarely exact: four straight borders (at most frameMaxAngle
	// degrees) whose depths differ by no more than frameSpread of the side, or
	// frameSpreadShare of the deepest, are a designed frame.
	frameMaxAngle                 = 0.3
	frameSpread, frameSpreadShare = 0.006, 0.12
	// cutMaxRMS is the most the edge of a border may deviate from a line (as
	// roughRMS): the edge of cut paper is straight.
	cutMaxRMS = 0.0026
	// marginMaxChroma is the largest difference between the channels of a
	// border colour. Paper, a scanner lid or a table are white, grey, black or
	// beige; a red or yellow margin is a design.
	marginMaxChroma = 60
	// skewMin is the angle in degrees from which a cover counts as skewed.
	skewMin = 0.7
	// skewSpread is how far in degrees the angles of the sides may differ.
	skewSpread = 0.5
)

// Analyze decodes an image and looks for problems that come from the image
// alone: size, aspect ratio, JPEG quality, upscaling, borders and skew. minSize
// is the smallest acceptable length of the shorter side.
func Analyze(data []byte, minSize int) (Result, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return Result{}, ErrUnsupported
	}
	res := Result{Width: cfg.Width, Height: cfg.Height, Format: format}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return res, ErrTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return res, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	w, h := cfg.Width, cfg.Height
	short := min(w, h)
	var issues []Issue
	if short < minSize {
		issues = append(issues, Issue{Code: CodeLowResolution, Severity: SeverityProblem, Value: float64(short)})
	}
	sc := scratchPool.Get().(*scratch)
	defer scratchPool.Put(sc)

	// Pixel-level checks on a full-resolution crop of the centre.
	var crop *grayCrop
	if cw, ch := min(w, cropSize)&^7, min(h, cropSize)&^7; cw >= minCrop && ch >= minCrop {
		x0, y0 := ((w-cw)/2)&^7, ((h-ch)/2)&^7
		crop = sc.crop(img, x0, y0, cw, ch)
	}
	if short >= upscaleMinSide && crop != nil {
		if from := sc.upscaledFrom(crop, short); from > 0 {
			issues = append(issues, Issue{Code: CodeUpscaled, Severity: SeverityProblem, Value: float64(from)})
		}
	}
	jpegQ, jpegOK := 0, false
	if format == "jpeg" {
		jpegQ, jpegOK = jpegQuality(data)
		if q, ok := jpegQ, jpegOK; ok && q < jpegHintQuality {
			sev := SeverityHint
			if q < jpegProblemQuality {
				sev = SeverityProblem
			}
			issues = append(issues, Issue{Code: CodeJPEGQuality, Severity: sev, Value: float64(q)})
		}
	}
	if crop != nil && (format == "jpeg" || (w%8 == 0 && h%8 == 0)) && (!jpegOK || jpegQ < jpegHintQuality) {
		limit := blockyRatio
		if format != "jpeg" {
			limit = blockyRatioLossless
		}
		if r, ok := blockiness(crop); ok && r > limit {
			issues = append(issues, Issue{Code: CodeBlocky, Severity: SeverityHint, Value: round(r, 2)})
		}
	}
	if ratio := float64(w) / float64(h); math.Abs(ratio-1) > squareTolerance {
		issues = append(issues, Issue{Code: CodeNotSquare, Severity: SeverityHint, Value: round(ratio, 2)})
	}
	issues = append(issues, sc.geometry(img)...)
	res.Issues = issues
	return res, nil
}

// SortIssues puts problems before hints and keeps the order otherwise.
func SortIssues(issues []Issue) {
	slices.SortStableFunc(issues, func(a, b Issue) int { return severityRank(a.Severity) - severityRank(b.Severity) })
}

func severityRank(s string) int {
	if s == SeverityProblem {
		return 0
	}
	return 1
}

// Worst returns the severity of the worst issue, "" if there is none.
func Worst(issues []Issue) string {
	sev := ""
	for _, i := range issues {
		if i.Severity == SeverityProblem {
			return SeverityProblem
		}
		sev = i.Severity
	}
	return sev
}

func round(v float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(v*p) / p
}

// scratch holds the buffers one analysis works in, so a long run doesn't
// allocate them for every cover.
type scratch struct {
	sums     []uint32
	counts   []uint32
	work     []uint8 // downscaled RGB copy
	xmap     []int
	gray     []uint8
	f32      []float32
	profiles [4][]int
	sorted   []int
	mask     []uint8 // background pixels reached from the edges
	ints     []int
}

var scratchPool = sync.Pool{New: func() any { return new(scratch) }}

// grow returns s with length n, zeroed if zero is set.
func grow[T any](s []T, n int, zero bool) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	if zero {
		clear(s)
	}
	return s
}

// jpegQuality estimates the IJG quality (1..100) a JPEG was saved with from its
// luminance quantisation table, like ImageMagick. ok is false for tables that
// don't look like a scaled IJG table or when there is none.
func jpegQuality(data []byte) (int, bool) {
	table, ok := lumaTable(data)
	if !ok {
		return 0, false
	}
	best, bestErr := 0, math.MaxFloat64
	for q := 1; q <= 100; q++ {
		scale := 200 - 2*q
		if q < 50 {
			scale = 5000 / q
		}
		var dev float64
		for i, std := range ijgLuma {
			pred := min(max((std*scale+50)/100, 1), 255)
			dev += math.Abs(float64(table[i]-pred)) / float64(pred)
		}
		if dev < bestErr {
			best, bestErr = q, dev
		}
	}
	if bestErr/64 > jpegFitTolerance {
		return 0, false
	}
	return best, true
}

// ijgLuma is the standard JPEG luminance quantisation table (Annex K) in
// natural (row by row) order.
var ijgLuma = [64]int{
	16, 11, 10, 16, 24, 40, 51, 61,
	12, 12, 14, 19, 26, 58, 60, 55,
	14, 13, 16, 24, 40, 57, 69, 56,
	14, 17, 22, 29, 51, 87, 80, 62,
	18, 22, 37, 56, 68, 109, 103, 77,
	24, 35, 55, 64, 81, 104, 113, 92,
	49, 64, 78, 87, 103, 121, 120, 101,
	72, 92, 95, 98, 112, 100, 103, 99,
}

// zigzag maps the position in a DQT segment to the natural position.
var zigzag = func() (z [64]int) {
	x, y, up := 0, 0, true
	for i := range z {
		z[i] = y*8 + x
		switch {
		case up && x == 7:
			y++
			up = false
		case up && y == 0:
			x++
			up = false
		case up:
			x++
			y--
		case y == 7:
			x++
			up = true
		case x == 0:
			y++
			up = true
		default:
			x--
			y++
		}
	}
	return z
}()

// lumaTable reads the first luminance quantisation table (id 0) from the DQT
// segments of a JPEG, in natural order.
func lumaTable(b []byte) (t [64]int, ok bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return t, false
	}
	pos := 2
	for pos+4 <= len(b) {
		if b[pos] != 0xFF {
			return t, false
		}
		for pos < len(b) && b[pos] == 0xFF { // fill bytes
			pos++
		}
		if pos >= len(b) {
			return t, false
		}
		m := b[pos]
		pos++
		switch {
		case m == 0xD9 || m == 0xDA: // the tables come before the image data
			return t, false
		case m == 0x01 || (m >= 0xD0 && m <= 0xD8):
			continue // no length
		}
		if pos+2 > len(b) {
			return t, false
		}
		n := int(b[pos])<<8 | int(b[pos+1])
		if n < 2 || pos+n > len(b) {
			return t, false
		}
		seg := b[pos+2 : pos+n]
		pos += n
		if m != 0xDB {
			continue
		}
		for len(seg) > 0 {
			pq, id := seg[0]>>4, seg[0]&15
			size := 64 * (int(pq) + 1)
			if pq > 1 || len(seg) < 1+size {
				return t, false
			}
			if id == 0 {
				for i := range 64 {
					if pq == 0 {
						t[zigzag[i]] = int(seg[1+i])
					} else {
						t[zigzag[i]] = int(seg[1+2*i])<<8 | int(seg[2+2*i])
					}
				}
				return t, true
			}
			seg = seg[1+size:]
		}
	}
	return t, false
}
