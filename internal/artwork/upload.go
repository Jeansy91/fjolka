package artwork

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"net/http"
	"os"
)

const (
	// MaxUpload is the largest picture that can be uploaded as a cover.
	MaxUpload = 20 << 20
	// maxUploadPixels bounds the memory needed to decode an upload.
	maxUploadPixels = 50_000_000
	// uploadQuality is the quality of uploads that have to be turned upright.
	uploadQuality = 92
)

var (
	// ErrUnsupportedImage means an upload isn't a readable JPEG, PNG or WebP.
	ErrUnsupportedImage = errors.New("the file is not a JPEG, PNG or WebP picture")
	// ErrImageTooLarge means an upload has too many bytes or pixels.
	ErrImageTooLarge = errors.New("the picture is larger than 20 MB or 50 megapixels")
)

// Upload makes a picture an admin sent the album's cover for good. It needs
// neither online lookups nor a MusicBrainz match. The maximum cover size
// applies like for downloads.
func (s *Service) Upload(ctx context.Context, albumID int64, b []byte) error {
	if _, _, err := s.album(ctx, albumID); err != nil {
		return err
	}
	if s.dir == "" {
		return ErrNoCache
	}
	b, err := prepareUpload(b)
	if err != nil {
		return err
	}
	limit, err := s.MaxSize(ctx)
	if err != nil {
		return err
	}
	if small, ok := shrink(b, limit); ok {
		b = small
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return err
	}
	name, err := s.writeFile(b)
	if err != nil {
		return err
	}
	return s.store(ctx, albumID, artState{source: SourceUpload, path: name}, true)
}

// prepareUpload checks that b is a complete picture of an accepted type, judged
// by its content, and returns the bytes to store: b itself, or an upright JPEG
// when the EXIF orientation says the picture is turned (phones do that, and
// scaling drops the tag).
func prepareUpload(b []byte) ([]byte, error) {
	img, _, turned, err := decodeUpload(b)
	if err != nil {
		return nil, err
	}
	if !turned {
		return b, nil
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: uploadQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// decodeUpload checks b as prepareUpload does and returns the picture as it
// is shown (upright), its format, and whether the EXIF orientation turned it.
func decodeUpload(b []byte) (img image.Image, format string, turned bool, err error) {
	if len(b) > MaxUpload {
		return nil, "", false, ErrImageTooLarge
	}
	switch http.DetectContentType(b) {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return nil, "", false, ErrUnsupportedImage
	}
	// The dimensions first: decoding allocates for every pixel.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || format != "jpeg" && format != "png" && format != "webp" {
		return nil, "", false, ErrUnsupportedImage
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxUploadPixels {
		return nil, "", false, ErrImageTooLarge
	}
	img, _, err = image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", false, ErrUnsupportedImage
	}
	if format == "jpeg" {
		if o := exifOrientation(b); o >= 2 && o <= 8 {
			return orient(img, o), format, true, nil
		}
	}
	return img, format, false, nil
}

// orient turns and mirrors a picture as EXIF orientation o (2 to 8) asks.
func orient(img image.Image, o int) *image.RGBA {
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, r.Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			sx, sy := x, y
			switch o {
			case 2: // mirrored
				sx = w - 1 - x
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6: // turn clockwise
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8: // turn counterclockwise
				sx, sy = w-1-y, x
			}
			copy(dst.Pix[dst.PixOffset(x, y):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return dst
}

// exifOrientation reads the orientation tag of a JPEG; 1 (upright) when there
// is none or the metadata is broken.
func exifOrientation(b []byte) int {
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		marker := b[i+1]
		switch {
		case marker == 0xFF: // fill byte
			i++
			continue
		case marker == 0x01 || marker >= 0xD0 && marker <= 0xD7: // no length
			i += 2
			continue
		case marker == 0xDA || marker == 0xD9: // the image data begins
			return 1
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return 1
		}
		if seg := b[i+4 : i+2+n]; marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation finds tag 0x0112 in the first directory of TIFF data.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	off := int64(bo.Uint32(t[4:]))
	if off+2 > int64(len(t)) {
		return 1
	}
	count := int(bo.Uint16(t[off:]))
	for i := 0; i < count; i++ {
		e := int(off) + 2 + 12*i
		if e+12 > len(t) {
			break
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}
