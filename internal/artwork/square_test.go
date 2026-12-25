package artwork

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// stripes is a PNG with a red, a green and a blue third from left to right.
func stripes(t *testing.T, w, h int, alpha uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{255, 0, 0, alpha}
			switch {
			case x >= 2*w/3:
				c = color.NRGBA{0, 0, 255, alpha}
			case x >= w/3:
				c = color.NRGBA{0, 255, 0, alpha}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// colourAt names the colour at a point of a picture, allowing JPEG noise.
func colourAt(img image.Image, x, y int) string {
	r, g, b, _ := img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y).RGBA()
	switch {
	case r > 0x8000 && g < 0x4000 && b < 0x4000:
		return "red"
	case g > 0x8000 && r < 0x4000 && b < 0x4000:
		return "green"
	case b > 0x8000 && r < 0x4000 && g < 0x4000:
		return "blue"
	}
	return "other"
}

func squared(t *testing.T, b []byte, q SquareRequest, limit int) (image.Image, string) {
	t.Helper()
	out, err := squarePicture(b, q, limit)
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	return img, format
}

func TestSquarePicture(t *testing.T) {
	in := stripes(t, 90, 30, 255)
	crop := func(x, y, size int) SquareRequest {
		return SquareRequest{Mode: SquareCrop, X: x, Y: y, Size: size}
	}
	for x, want := range map[int]string{0: "red", 30: "green", 60: "blue"} { // both edges and the middle
		img, format := squared(t, in, crop(x, 0, 30), 0)
		if img.Bounds().Dx() != 30 || img.Bounds().Dy() != 30 || format != "jpeg" ||
			colourAt(img, 3, 3) != want || colourAt(img, 26, 26) != want {
			t.Errorf("crop at %d: %v %s %s", x, img.Bounds(), format, colourAt(img, 3, 3))
		}
	}
	// The maximum size scales a section down, a small one is never scaled up.
	if img, _ := squared(t, in, crop(30, 0, 30), 10); img.Bounds().Dx() != 10 || img.Bounds().Dy() != 10 || colourAt(img, 5, 5) != "green" {
		t.Errorf("limited crop: %v %s", img.Bounds(), colourAt(img, 5, 5))
	}
	if img, _ := squared(t, in, crop(0, 0, 5), 500); img.Bounds().Dx() != 5 {
		t.Errorf("small crop: %v", img.Bounds())
	}
	for _, q := range []SquareRequest{
		crop(0, 0, 0), crop(0, 0, -1), crop(-1, 0, 10), crop(0, -1, 10), crop(61, 0, 30), crop(0, 1, 30), crop(0, 0, 31),
		crop(math.MaxInt, 0, 10), crop(0, 0, math.MaxInt),
	} {
		if _, err := squarePicture(in, q, 0); !errors.Is(err, ErrBadCrop) {
			t.Errorf("%+v: %v", q, err)
		}
	}

	stretch := SquareRequest{Mode: SquareStretch}
	img, _ := squared(t, in, stretch, 0)
	if img.Bounds().Dx() != 90 || img.Bounds().Dy() != 90 || colourAt(img, 10, 80) != "red" || colourAt(img, 45, 45) != "green" || colourAt(img, 80, 5) != "blue" {
		t.Errorf("stretch: %v", img.Bounds())
	}
	if img, _ := squared(t, in, stretch, 60); img.Bounds().Dx() != 60 || img.Bounds().Dy() != 60 {
		t.Errorf("limited stretch: %v", img.Bounds())
	}

	// Transparency keeps the picture a PNG, with and without scaling.
	seeThrough := stripes(t, 90, 30, 128)
	for _, limit := range []int{0, 10} {
		img, format := squared(t, seeThrough, crop(30, 0, 30), limit)
		if c := color.NRGBAModel.Convert(img.At(img.Bounds().Min.X+5, 5)).(color.NRGBA); format != "png" || c.A != 128 || c.G != 255 {
			t.Errorf("transparent (limit %d): %s %+v", limit, format, c)
		}
	}
}

// The square is meant for the picture as it is shown, not as it is stored.
func TestSquareTurnedJPEG(t *testing.T) {
	in := turnedJPEG(t, 40, 20, 6, binary.BigEndian) // shown 20×40, red on top
	for y, red := range map[int]bool{0: true, 20: false} {
		img, _ := squared(t, in, SquareRequest{Mode: SquareCrop, Y: y, Size: 20}, 0)
		if img.Bounds().Dx() != 20 || isRed(img.At(img.Bounds().Min.X+10, img.Bounds().Min.Y+10)) != red {
			t.Errorf("y %d: %v", y, img.Bounds())
		}
	}
	if _, err := squarePicture(in, SquareRequest{Mode: SquareCrop, X: 20, Size: 20}, 0); !errors.Is(err, ErrBadCrop) {
		t.Errorf("stored coordinates: %v", err)
	}
}

func TestSquare(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	e.svc.online = false
	original := stripes(t, 90, 30, 255)
	local := filepath.Join(e.music, "cover.png")
	if err := os.WriteFile(local, original, 0o600); err != nil {
		t.Fatal(err)
	}
	id := e.album(t, "A", "", "", local)
	middle := SquareRequest{Mode: SquareCrop, X: 30, Size: 30}

	if err := e.svc.Square(ctx, id, SquareRequest{Mode: "round"}); !errors.Is(err, ErrBadMode) {
		t.Errorf("mode: %v", err)
	}
	if err := e.svc.Square(ctx, 999999, middle); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("unknown album: %v", err)
	}
	stale := middle
	stale.Rev = 7
	if err := e.svc.Square(ctx, id, stale); !errors.Is(err, ErrChanged) {
		t.Errorf("stale: %v", err)
	}
	if a := e.art(t, id); a.Path != nil || a.Rev != 0 || a.Manual {
		t.Fatalf("changed by refused requests: %+v", a)
	}

	// From the music folder: an upload is made, the file stays.
	if err := e.svc.Square(ctx, id, middle); err != nil {
		t.Fatal(err)
	}
	a := e.art(t, id)
	if a.source() != SourceUpload || !a.Manual || a.Path == nil || a.URL != nil || a.Release != nil || a.Clean != nil || a.Rev != 1 || !a.HasLocal {
		t.Fatalf("stored: %+v", a)
	}
	b, err := os.ReadFile(e.svc.File(*a.Path))
	if err != nil {
		t.Fatal(err)
	}
	if w, h, f := sizeOf(t, b); w != 30 || h != 30 || f != "jpeg" {
		t.Errorf("result: %dx%d %s", w, h, f)
	}
	if got, err := os.ReadFile(local); err != nil || !bytes.Equal(got, original) {
		t.Errorf("local file changed: %v", err)
	}
	if err := e.svc.Square(ctx, id, middle); !errors.Is(err, ErrChanged) {
		t.Errorf("same request again: %v", err)
	}

	// "No logo" survives, "has a logo" becomes unknown.
	for _, c := range []struct{ before, kept bool }{{true, true}, {false, false}} {
		if err := e.svc.Upload(ctx, id, stripes(t, 90, 30, 255)); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `UPDATE albums SET art_clean = $2 WHERE id = $1`, id, c.before); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.Square(ctx, id, SquareRequest{Mode: SquareStretch, Rev: e.art(t, id).Rev}); err != nil {
			t.Fatal(err)
		}
		got := e.art(t, id).Clean
		if c.kept && (got == nil || !*got) || !c.kept && got != nil {
			t.Errorf("clean %v became %v", c.before, got)
		}
	}

	none := e.album(t, "B", "", "", "")
	if err := e.svc.Square(ctx, none, middle); err == nil {
		t.Error("no cover accepted")
	}
}
