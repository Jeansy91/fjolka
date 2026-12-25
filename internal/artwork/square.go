package artwork

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"

	"github.com/jackc/pgx/v5"
	xdraw "golang.org/x/image/draw"

	"github.com/jeansy91/fjolka/internal/coverfile"
)

// The ways to make a cover square.
const (
	// SquareCrop keeps a square section of the picture.
	SquareCrop = "crop"
	// SquareStretch distorts the whole picture to a square.
	SquareStretch = "stretch"
)

var (
	// ErrChanged means the album's cover isn't the one the request was made for.
	ErrChanged = errors.New("the cover changed meanwhile")
	// ErrBadCrop means the square doesn't lie inside the picture.
	ErrBadCrop = errors.New("the square does not lie inside the picture")
	// ErrBadMode means the mode is neither SquareCrop nor SquareStretch.
	ErrBadMode = errors.New(`mode must be "crop" or "stretch"`)
)

// maxSquareSide keeps a stretched cover within maxUploadPixels.
var maxSquareSide = int(math.Sqrt(maxUploadPixels))

// SquareRequest says how to make a cover square.
type SquareRequest struct {
	// Mode is SquareCrop or SquareStretch.
	Mode string
	// X, Y and Size are the square to keep, in pixels of the upright picture
	// (as browsers show it). Only for SquareCrop.
	X, Y, Size int
	// Rev is the cover revision the square was chosen on.
	Rev int
}

// Square replaces the album's cover with a square version of it, scaled down
// to the maximum cover size. The result counts as an upload chosen by an
// admin. Files in the music folder are only read.
func (s *Service) Square(ctx context.Context, albumID int64, q SquareRequest) error {
	if q.Mode != SquareCrop && q.Mode != SquareStretch {
		return ErrBadMode
	}
	var artPath, localPath string
	var rev int
	err := s.pool.QueryRow(ctx, `SELECT coalesce(art_path, ''), coalesce(cover_path, ''), art_rev FROM albums WHERE id = $1`,
		albumID).Scan(&artPath, &localPath, &rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoAlbum
	}
	if err != nil {
		return err
	}
	if s.dir == "" {
		return ErrNoCache
	}
	if q.Rev != rev {
		return ErrChanged
	}
	b, err := s.covers.Load(artPath, localPath)
	if errors.Is(err, coverfile.ErrTooLarge) {
		return ErrImageTooLarge
	}
	if err != nil {
		return err
	}
	limit, err := s.MaxSize(ctx)
	if err != nil {
		return err
	}
	out, err := squarePicture(b, q, limit)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return err
	}
	name, err := s.writeFile(out)
	if err != nil {
		return err
	}
	// Like store for an upload, but only while the cover is still the one that
	// was cut. "No logo" stays true after cutting; a logo may have been cut away.
	tag, err := s.pool.Exec(ctx, `
		UPDATE albums SET art_rev = art_rev + (art_path IS DISTINCT FROM $3)::int,
		       art_source = $2, art_path = $3, art_url = NULL, art_release_mbid = NULL,
		       art_clean = CASE WHEN art_clean THEN true END, art_checked_at = now(), art_manual = true
		 WHERE id = $1 AND art_rev = $4`, albumID, SourceUpload, name, rev)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrChanged // an unused file is left to the sweep
	}
	return nil
}

// squarePicture cuts or stretches the picture b as q asks and scales it to at
// most limit pixels (0 = no limit) in one step. The result is a JPEG, or a PNG
// when it has transparency.
func squarePicture(b []byte, q SquareRequest, limit int) ([]byte, error) {
	img, format, _, err := decodeUpload(b)
	if err != nil {
		return nil, err
	}
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	var from image.Rectangle
	var side int
	if q.Mode == SquareCrop {
		// Compared this way round, huge numbers can't overflow.
		if q.Size < 1 || q.X < 0 || q.Y < 0 || q.Size > w || q.Size > h || q.X > w-q.Size || q.Y > h-q.Size {
			return nil, ErrBadCrop
		}
		from = image.Rect(q.X, q.Y, q.X+q.Size, q.Y+q.Size).Add(r.Min)
		side = q.Size
	} else {
		from = r
		side = min(max(w, h), maxSquareSide)
	}
	if limit > 0 {
		side = min(side, limit)
	}

	var res image.Image
	sub, canSub := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	switch {
	case canSub && from.Dx() == side && from.Dy() == side:
		res = sub.SubImage(from) // the very pixels, no scaling
	default:
		var dst xdraw.Image = image.NewRGBA(image.Rect(0, 0, side, side))
		if format != "jpeg" && !isOpaque(img) {
			dst = image.NewNRGBA(dst.Bounds())
		}
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, from, xdraw.Src, nil)
		res = dst
	}

	var out bytes.Buffer
	if format != "jpeg" && !isOpaque(res) {
		err = png.Encode(&out, res)
	} else {
		err = jpeg.Encode(&out, res, &jpeg.Options{Quality: uploadQuality})
	}
	if err != nil {
		return nil, err
	}
	if out.Len() > coverfile.MaxRead {
		return nil, ErrImageTooLarge
	}
	return out.Bytes(), nil
}
