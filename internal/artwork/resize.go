package artwork

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decoder for probing and shrinking
)

const (
	maxSizeKey = "artwork.max_size"
	// jpegQuality is the quality of downscaled covers.
	jpegQuality = 90
	// probeBytes is how much of an image is read to learn its size.
	probeBytes = 64 << 10
	// probeMaxBytes is read on a second try, when large metadata blocks push
	// the size beyond probeBytes.
	probeMaxBytes = 512 << 10
	// probeTimeout caps one size probe.
	probeTimeout = 8 * time.Second
	// probeTotal caps all size probes of one source, so that a slow server
	// doesn't hang the listing.
	probeTotal = 10 * time.Second
	// probeParallel bounds the concurrent size probes.
	probeParallel = 6
)

// MaxSizes are the allowed values of the maximum cover size (longest edge in
// pixels); 0 means no limit.
var MaxSizes = []int{0, 500, 600, 800, 1000, 1200, 1400}

// ValidMaxSize reports whether px is an allowed maximum cover size.
func ValidMaxSize(px int) bool { return slices.Contains(MaxSizes, px) }

// MaxSize returns the longest edge in pixels downloaded covers are limited
// to, 0 for no limit.
func (s *Service) MaxSize(ctx context.Context) (int, error) {
	v, err := s.set.Get(ctx, maxSizeKey, "0")
	if err != nil {
		return 0, err
	}
	if n, err := strconv.Atoi(v); err == nil && ValidMaxSize(n) {
		return n, nil
	}
	return 0, nil
}

// SetMaxSize stores the maximum cover size. It affects later downloads only;
// ShrinkExisting handles covers that are stored already.
func (s *Service) SetMaxSize(ctx context.Context, px int) error {
	if !ValidMaxSize(px) {
		return ErrBadMaxSize
	}
	return s.set.Set(ctx, maxSizeKey, strconv.Itoa(px))
}

// downloadURL picks the URL to download for a candidate when covers are
// limited to limit pixels (0 = no limit): a smaller version where the source
// offers one. A picture known not to be square is downloaded as it is and
// scaled here, because the source may round the short edge differently and the
// stored file must have the size shown (see setSaved).
func downloadURL(c Candidate, limit int) string {
	if limit <= 0 || c.Width != c.Height {
		return c.URL
	}
	switch c.Source {
	case SourceApple:
		// Apple serves at most the size of the source image.
		return appleImage(c.URL, limit)
	case SourceCAA:
		if limit <= 500 && c.smallURL != "" {
			return c.smallURL
		}
	}
	return c.URL
}

// fitSize is the size of a w×h image after shrink: unchanged when it fits in
// limit (0 = no limit), else the longer edge at limit and the aspect kept.
func fitSize(w, h, limit int) (int, int) {
	switch {
	case limit <= 0 || w <= limit && h <= limit:
		return w, h
	case w >= h:
		return limit, max(1, (h*limit+w/2)/w)
	}
	return max(1, (w*limit+h/2)/h), limit
}

// setSaved fills in SavedWidth and SavedHeight of the candidates the maximum
// cover size will scale down.
func setSaved(cands []Candidate, limit int) {
	for i := range cands {
		c := &cands[i]
		if c.Source == SourceLocal || c.Source == SourceUpload || c.Width <= 0 || c.Height <= 0 {
			continue
		}
		if w, h := fitSize(c.Width, c.Height, limit); w != c.Width || h != c.Height {
			c.SavedWidth, c.SavedHeight = w, h
		}
	}
}

// shrink downscales an image whose longest edge exceeds limit. It returns the
// new bytes and true, or b and false when nothing changed: no limit, small
// enough, or a format that can't be decoded. The aspect ratio is kept and
// nothing is upscaled. The result is a JPEG (quality 90), or a PNG when the
// image has transparency.
func shrink(b []byte, limit int) ([]byte, bool) {
	if limit <= 0 {
		return b, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width <= limit && cfg.Height <= limit || cfg.Width <= 0 || cfg.Height <= 0 {
		return b, false
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return b, false
	}
	w, h := fitSize(cfg.Width, cfg.Height, limit)
	keepAlpha := format != "jpeg" && !isOpaque(src)
	var out bytes.Buffer
	if keepAlpha {
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)
		err = png.Encode(&out, dst)
	} else {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: jpegQuality})
	}
	if err != nil {
		return b, false
	}
	return out.Bytes(), true
}

// isOpaque reports whether an image has no transparent pixel.
func isOpaque(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	r := img.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// probeSize asks for the first bytes of an image and reads its pixel size,
// with a second, larger request when the size comes later in the file (big
// EXIF, ICC or XMP blocks). It returns 0, 0 on any failure.
func (s *Service) probeSize(ctx context.Context, url string) (int, int) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	w, h, more := s.probeRange(ctx, url, probeBytes)
	if more {
		w, h, _ = s.probeRange(ctx, url, probeMaxBytes)
	}
	return w, h
}

// probeRange reads up to n bytes of an image and its size; more says that the
// bytes ran out before the size. A server that ignores the Range header sends
// the whole image; only the first n bytes are read then.
func (s *Service) probeRange(ctx context.Context, url string, n int) (width, height int, more bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, false
	}
	req.Header.Set("User-Agent", s.ua)
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(n-1))
	res, err := s.http.Do(req)
	if err != nil {
		return 0, 0, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		return 0, 0, false
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, int64(n)))
	if err != nil && len(b) == 0 {
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0, len(b) == n && (errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF))
	}
	return cfg.Width, cfg.Height, false
}

// probeSizes fills in Width and Height of candidates whose size is unknown,
// by probing their URLs concurrently (at most probeParallel at a time, all
// together at most probeTotal). A failed or unfinished probe leaves the size
// at 0.
func (s *Service) probeSizes(ctx context.Context, cands []Candidate) {
	ctx, cancel := context.WithTimeout(ctx, s.probeCap)
	defer cancel()
	var wg sync.WaitGroup
	sem := make(chan struct{}, probeParallel)
	for i := range cands {
		if cands[i].Width > 0 || cands[i].URL == "" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			cands[i].Width, cands[i].Height = s.probeSize(ctx, cands[i].URL)
		}()
	}
	wg.Wait()
}
