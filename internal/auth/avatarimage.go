package auth

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
)

// Limits of an uploaded profile picture.
const (
	// MaxAvatarBytes is the largest accepted upload.
	MaxAvatarBytes = 2 << 20
	// MinAvatarSide and MaxAvatarSide bound the side of the square, in pixels.
	MinAvatarSide = 64
	MaxAvatarSide = 1024
	// avatarQuality is the JPEG quality pictures are stored with.
	avatarQuality = 88
)

var (
	ErrAvatarType    = errors.New("picture must be a JPEG or PNG image")
	ErrAvatarSize    = errors.New("picture must be square, 64 to 1024 pixels a side")
	ErrAvatarTooBig  = errors.New("picture must be at most 2 MB")
	ErrAvatarMissing = errors.New("no profile picture")
)

// encodeAvatar checks an uploaded picture and re-encodes it as JPEG. Only the
// pixels survive: metadata (EXIF, GPS) and anything appended to the file are
// dropped. Transparent areas become white.
func encodeAvatar(data []byte) ([]byte, error) {
	if len(data) > MaxAvatarBytes {
		return nil, ErrAvatarTooBig
	}
	// The header is checked first, so a small file claiming a huge picture
	// never gets decoded.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrAvatarType
	}
	var decode func(io.Reader) (image.Image, error)
	switch format {
	case "jpeg":
		decode = jpeg.Decode
	case "png":
		decode = png.Decode
	default:
		return nil, ErrAvatarType
	}
	if cfg.Width != cfg.Height || cfg.Width < MinAvatarSide || cfg.Width > MaxAvatarSide {
		return nil, ErrAvatarSize
	}
	src, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrAvatarType
	}
	dst := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: avatarQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
