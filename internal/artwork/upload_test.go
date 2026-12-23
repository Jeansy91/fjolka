package artwork

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"
)

// turnedJPEG is a w×h JPEG, red in the left half and blue in the right one,
// with the EXIF orientation o.
func turnedJPEG(t *testing.T, w, h, o int, bo binary.ByteOrder) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{255, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	app := binary.BigEndian
	tiff := []byte("II")
	if bo == binary.BigEndian {
		tiff = []byte("MM")
	}
	put16 := func(v uint16) { var x [2]byte; bo.PutUint16(x[:], v); tiff = append(tiff, x[:]...) }
	put32 := func(v uint32) { var x [4]byte; bo.PutUint32(x[:], v); tiff = append(tiff, x[:]...) }
	put16(42)
	put32(8)
	put16(1)      // one entry
	put16(0x0112) // orientation
	put16(3)      // SHORT
	put32(1)
	put16(uint16(o))
	put16(0)
	put32(0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1}
	out = app.AppendUint16(out, uint16(len(seg)+2))
	out = append(out, seg...)
	return append(out, b.Bytes()[2:]...)
}

func isRed(c color.Color) bool { r, _, b, _ := c.RGBA(); return r > 0xc000 && b < 0x4000 }

func TestPrepareUploadOrientation(t *testing.T) {
	// Where the red (left) half ends up, as a point of the upright picture
	// given as fractions of its size.
	for o, want := range map[int]struct {
		w, h   int
		rx, ry float64
	}{
		2: {40, 20, 0.75, 0.5}, 3: {40, 20, 0.75, 0.5}, 4: {40, 20, 0.25, 0.5}, 5: {20, 40, 0.5, 0.25},
		6: {20, 40, 0.5, 0.25}, 7: {20, 40, 0.5, 0.75}, 8: {20, 40, 0.5, 0.75},
	} {
		for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			in := turnedJPEG(t, 40, 20, o, bo)
			if got := exifOrientation(in); got != o {
				t.Fatalf("orientation %d read as %d", o, got)
			}
			out, err := prepareUpload(in)
			if err != nil {
				t.Fatal(err)
			}
			img, _, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			w, h := img.Bounds().Dx(), img.Bounds().Dy()
			if w != want.w || h != want.h || !isRed(img.At(int(want.rx*float64(w)), int(want.ry*float64(h)))) || exifOrientation(out) != 1 {
				t.Errorf("orientation %d: %dx%d", o, w, h)
			}
		}
	}
}

func TestPrepareUpload(t *testing.T) {
	// Upright pictures keep their bytes.
	for name, b := range map[string][]byte{
		"jpeg": testJPEG(40, 30), "png": testPNG(40, 30, 128), "webp": webp800x600,
		"orientation 1": turnedJPEG(t, 40, 20, 1, binary.BigEndian),
	} {
		if out, err := prepareUpload(b); err != nil || !bytes.Equal(out, b) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A PNG header claiming 8000×8000 is refused before decoding.
	huge := testPNG(1, 1, 255)
	binary.BigEndian.PutUint32(huge[16:], 8000)
	binary.BigEndian.PutUint32(huge[20:], 8000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	cut := testJPEG(200, 200)
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"text":      {[]byte("hello"), ErrUnsupportedImage},
		"gif":       {[]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), ErrUnsupportedImage},
		"truncated": {cut[:len(cut)/2], ErrUnsupportedImage},
		"empty":     {nil, ErrUnsupportedImage},
		"pixels":    {huge, ErrImageTooLarge},
		"bytes":     {make([]byte, MaxUpload+1), ErrImageTooLarge},
	} {
		if _, err := prepareUpload(c.b); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Broken metadata counts as upright.
	for _, b := range [][]byte{nil, {0xFF, 0xD8}, {0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, []byte("\xFF\xD8\xFF\xE1\x00\x10Exif\x00\x00II*\x00\xff\xff\xff\xff")} {
		if o := exifOrientation(b); o != 1 {
			t.Errorf("%x: %d", b, o)
		}
	}
}

func TestUpload(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	e.svc.online = false // needs neither lookups nor a release group
	id := e.album(t, "A", "", "", "")

	if l, err := e.svc.SourceCandidates(ctx, id, SourceUpload); err != nil || !l.Available || len(l.Candidates) != 0 {
		t.Fatalf("before: %+v %v", l, err)
	}
	if err := e.svc.Choose(ctx, id, SourceUpload); !errors.Is(err, ErrNoCandidate) {
		t.Errorf("choose without upload: %v", err)
	}
	if err := e.svc.SetMaxSize(ctx, 600); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Upload(ctx, id, webp800x600); err != nil {
		t.Fatal(err)
	}
	a := e.art(t, id)
	if a.source() != SourceUpload || !a.Manual || a.Path == nil || a.URL != nil || a.Release != nil || a.Clean != nil || a.Rev != 1 {
		t.Fatalf("stored: %+v", a)
	}
	b, err := os.ReadFile(e.svc.File(*a.Path))
	if err != nil {
		t.Fatal(err)
	}
	if w, h, f := sizeOf(t, b); w != 600 || h != 450 || f != "jpeg" {
		t.Errorf("shrunk webp: %dx%d %s", w, h, f)
	}
	l, err := e.svc.Candidates(ctx, id)
	if err != nil || l.Mode != ModeManual || len(l.Candidates) != 1 {
		t.Fatalf("list: %+v %v", l, err)
	}
	if c := l.Candidates[0]; c.ID != SourceUpload || c.Source != SourceUpload || !c.Current || c.Width != 600 || c.Height != 450 || c.Rev != 1 || c.SavedWidth != 0 {
		t.Errorf("candidate: %+v", c)
	}
	if err := e.svc.Choose(ctx, id, SourceUpload); err != nil || e.art(t, id).Rev != 1 {
		t.Errorf("choosing it again is a no-op: %v", err)
	}
	// The sweep keeps it.
	old := timeHourAgo()
	if err := os.Chtimes(e.svc.File(*a.Path), old, old); err != nil {
		t.Fatal(err)
	}
	e.svc.sweep(ctx)
	if !fileExists(e.svc.File(*a.Path)) {
		t.Error("swept")
	}
	// The database accepts it as the base of a retouch.
	if _, err := e.pool.Exec(ctx, `INSERT INTO cover_retouch (album_id, status, base_source, base_path, base_rev) VALUES ($1, 'none', 'upload', $2, 1)`, id, *a.Path); err != nil {
		t.Error(err)
	}
	// Back to automatic drops it.
	if err := e.svc.Auto(ctx, id); err != nil {
		t.Fatal(err)
	}
	if b := e.art(t, id); b.Manual || b.Path != nil || b.source() != "" {
		t.Errorf("auto: %+v", b)
	}
	if err := e.svc.Upload(ctx, 999999, testJPEG(4, 4)); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("unknown album: %v", err)
	}
	if err := e.svc.Upload(ctx, id, []byte("nope")); !errors.Is(err, ErrUnsupportedImage) {
		t.Errorf("not a picture: %v", err)
	}
}
