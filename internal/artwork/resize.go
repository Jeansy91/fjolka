package artwork

import (
	"bytes"
	"context"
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
)

const (
	maxSizeKey = "artwork.max_size"
	// jpegQuality is the quality of downscaled covers.
	jpegQuality = 90
	// probeBytes is how much of an image is read to learn its size.
	probeBytes = 64 << 10
	// probeTimeout caps one size probe.
	probeTimeout = 8 * time.Second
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
// offers one.
func downloadURL(c Candidate, limit int) string {
	if limit <= 0 {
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
	w, h := limit, limit
	if cfg.Width >= cfg.Height {
		h = max(1, (cfg.Height*limit+cfg.Width/2)/cfg.Width)
	} else {
		w = max(1, (cfg.Width*limit+cfg.Height/2)/cfg.Height)
	}
	keepAlpha := format == "png" && !isOpaque(src)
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

// probeSize asks for the first bytes of an image and reads its pixel size.
// A server that ignores the Range header sends the whole image; only the
// first probeBytes are read then. It returns 0, 0 on any failure.
func (s *Service) probeSize(ctx context.Context, url string) (int, int) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0
	}
	req.Header.Set("User-Agent", s.ua)
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(probeBytes-1))
	res, err := s.http.Do(req)
	if err != nil {
		return 0, 0
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		return 0, 0
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, probeBytes))
	if err != nil && len(b) == 0 {
		return 0, 0
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// probeSizes fills in Width and Height of candidates whose size is unknown,
// by probing their URLs concurrently (at most probeParallel at a time). A
// failed probe leaves the size at 0.
func (s *Service) probeSizes(ctx context.Context, cands []Candidate) {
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
