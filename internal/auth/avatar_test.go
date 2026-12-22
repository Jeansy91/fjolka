package auth

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/jeansy91/fjolka/internal/testdb"
)

func pngImage(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// hugePNG is a tiny file whose header claims an enormous picture.
func hugePNG() []byte {
	ihdr := []byte("IHDR")
	ihdr = binary.BigEndian.AppendUint32(ihdr, 60000)
	ihdr = binary.BigEndian.AppendUint32(ihdr, 60000)
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	out := []byte("\x89PNG\r\n\x1a\n")
	out = binary.BigEndian.AppendUint32(out, 13)
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

func TestEncodeAvatar(t *testing.T) {
	// A fully transparent PNG becomes a white JPEG; appended data is dropped.
	out, err := encodeAvatar(append(pngImage(t, 64, 64), "SECRET-APPENDED"...))
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if c := color.RGBAModel.Convert(img.At(10, 10)).(color.RGBA); c.R < 250 || c.G < 250 || c.B < 250 {
		t.Errorf("transparent pixel = %v", c)
	}
	if bytes.Contains(out, []byte("SECRET")) {
		t.Error("appended data survived")
	}
	if _, err := encodeAvatar(pngImage(t, 1024, 1024)); err != nil {
		t.Errorf("1024: %v", err)
	}

	var g bytes.Buffer
	if err := gif.Encode(&g, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	full := pngImage(t, 64, 64)
	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"empty":      {nil, ErrAvatarType},
		"garbage":    {[]byte("not a picture"), ErrAvatarType},
		"gif":        {g.Bytes(), ErrAvatarType},
		"truncated":  {full[:len(full)-20], ErrAvatarType},
		"too small":  {pngImage(t, 63, 63), ErrAvatarSize},
		"too wide":   {pngImage(t, 1025, 1025), ErrAvatarSize},
		"non-square": {pngImage(t, 100, 101), ErrAvatarSize},
		"bomb":       {hugePNG(), ErrAvatarSize},
		"too big":    {make([]byte, MaxAvatarBytes+1), ErrAvatarTooBig},
	} {
		if _, err := encodeAvatar(tc.data); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

func TestAvatar(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	s := New(pool)
	u, err := s.CreateUser(ctx, "jens", "", "correct horse", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if u.AvatarRev != 0 {
		t.Fatalf("new user rev = %d", u.AvatarRev)
	}
	if _, _, err := s.Avatar(ctx, u.ID); !errors.Is(err, ErrAvatarMissing) {
		t.Fatalf("no avatar: %v", err)
	}
	token, _, err := s.Login(ctx, "jens", "correct horse", "127.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(ctx, token); err != nil { // fills the cache
		t.Fatal(err)
	}

	var prev int64
	for range 3 {
		got, err := s.SetAvatar(ctx, u.ID, pngImage(t, 64, 64))
		if err != nil {
			t.Fatal(err)
		}
		if got.AvatarRev <= prev {
			t.Fatalf("rev %d after %d", got.AvatarRev, prev)
		}
		prev = got.AvatarRev
		cached, _, err := s.Authenticate(ctx, token)
		if err != nil || cached.AvatarRev != prev {
			t.Fatalf("session rev = %d, %v", cached.AvatarRev, err)
		}
	}
	if _, rev, err := s.Avatar(ctx, u.ID); err != nil || rev != prev {
		t.Fatalf("Avatar: %d, %v", rev, err)
	}

	for range 2 {
		got, err := s.RemoveAvatar(ctx, u.ID)
		if err != nil || got.AvatarRev != 0 {
			t.Fatalf("remove: %+v, %v", got, err)
		}
	}
	if cached, _, err := s.Authenticate(ctx, token); err != nil || cached.AvatarRev != 0 {
		t.Fatalf("session after remove = %d, %v", cached.AvatarRev, err)
	}
	if _, err := s.SetAvatar(ctx, u.ID+99, pngImage(t, 64, 64)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}
