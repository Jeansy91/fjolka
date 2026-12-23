package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"testing"

	"github.com/jeansy91/fjolka/internal/auth"
)

func putImage(t *testing.T, c *http.Client, url string, data []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("PUT", url, bytes.NewReader(data))
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func decodeUser(t *testing.T, res *http.Response) auth.User {
	t.Helper()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	var u auth.User
	if err := json.NewDecoder(res.Body).Decode(&u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAvatar(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	mine := srv.URL + "/api/me/avatar"

	var p, j bytes.Buffer
	if err := png.Encode(&p, image.NewNRGBA(image.Rect(0, 0, 128, 128))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, 256, 256)), nil); err != nil {
		t.Fatal(err)
	}
	// An EXIF segment right after the start of the JPEG.
	exif := []byte("Exif\x00\x00GPS-SECRET-PLACE")
	withExif := []byte{0xff, 0xd8, 0xff, 0xe1}
	withExif = binary.BigEndian.AppendUint16(withExif, uint16(len(exif)+2))
	withExif = append(append(withExif, exif...), j.Bytes()[2:]...)

	me := decodeUser(t, get(t, srv.URL+"/api/me", nil))
	if me.AvatarRev != 0 {
		t.Fatalf("rev = %d", me.AvatarRev)
	}
	theirs := fmt.Sprintf("%s/api/users/%d/avatar", srv.URL, me.ID)
	if res := get(t, theirs, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("no avatar: %d", res.StatusCode)
	}

	first := decodeUser(t, putImage(t, client, mine, p.Bytes()))
	second := decodeUser(t, putImage(t, client, mine, withExif))
	if first.AvatarRev == 0 || second.AvatarRev == 0 || first.AvatarRev == second.AvatarRev {
		t.Fatalf("revs = %d, %d", first.AvatarRev, second.AvatarRev)
	}
	if got := decodeUser(t, get(t, srv.URL+"/api/me", nil)); got.AvatarRev != second.AvatarRev {
		t.Fatalf("session rev = %d, want %d", got.AvatarRev, second.AvatarRev)
	}

	res := get(t, theirs, nil)
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	etag := res.Header.Get("ETag")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || etag == "" ||
		res.Header.Get("Cache-Control") != "private, no-cache" || res.Header.Get("Content-Encoding") != "" {
		t.Fatalf("get: %d %v", res.StatusCode, res.Header)
	}
	if bytes.Contains(body, []byte("Exif")) || bytes.Contains(body, []byte("GPS-SECRET")) {
		t.Error("EXIF survived")
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(body)); err != nil || cfg.Width != 256 {
		t.Fatalf("stored image: %+v, %v", cfg, err)
	}
	versioned := fmt.Sprintf("%s?v=%d", theirs, second.AvatarRev)
	if res := get(t, versioned, nil); res.Header.Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Errorf("versioned: %s", res.Header.Get("Cache-Control"))
	}
	if res := get(t, theirs, map[string]string{"If-None-Match": etag}); res.StatusCode != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", res.StatusCode)
	}

	// Rejected uploads leave the picture alone.
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewNRGBA(image.Rect(0, 0, 200, 100))); err != nil {
		t.Fatal(err)
	}
	// The header of a small PNG, changed to claim 65536 x 65536 pixels.
	bomb := bytes.Clone(p.Bytes()[:33])
	binary.BigEndian.PutUint32(bomb[16:], 65536)
	binary.BigEndian.PutUint32(bomb[20:], 65536)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))
	for name, tc := range map[string]struct {
		data []byte
		want int
	}{
		"too large":  {make([]byte, auth.MaxAvatarBytes+1), http.StatusRequestEntityTooLarge},
		"non-square": {wide.Bytes(), http.StatusBadRequest},
		"garbage":    {[]byte("hello"), http.StatusUnsupportedMediaType},
		"bomb":       {bomb, http.StatusBadRequest},
	} {
		if res := putImage(t, client, mine, tc.data); res.StatusCode != tc.want {
			t.Errorf("%s: %d, want %d", name, res.StatusCode, tc.want)
		}
	}
	if got := decodeUser(t, get(t, srv.URL+"/api/me", nil)); got.AvatarRev != second.AvatarRev {
		t.Errorf("rev changed to %d", got.AvatarRev)
	}

	anon := newClient(t)
	for _, c := range [][2]string{{"PUT", mine}, {"DELETE", mine}, {"GET", theirs}} {
		if res := send(t, anon, c[0], c[1], nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c[0], c[1], res.StatusCode)
		}
	}

	// Another, non-admin person may look, has their own picture, and can be deleted.
	anna := decodeUser(t, send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "another password"}))
	annaClient := newClient(t)
	if res := send(t, annaClient, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "another password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	if res := send(t, annaClient, "GET", theirs, nil); res.StatusCode != 200 {
		t.Errorf("anna views jens: %d", res.StatusCode)
	}
	if u := decodeUser(t, putImage(t, annaClient, mine, p.Bytes())); u.ID != anna.ID || u.AvatarRev == 0 {
		t.Fatalf("anna upload = %+v", u)
	}
	if res := send(t, client, "DELETE", fmt.Sprintf("%s/api/users/%d", srv.URL, anna.ID), nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete user: %d", res.StatusCode)
	}
	if res := get(t, fmt.Sprintf("%s/api/users/%d/avatar", srv.URL, anna.ID), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleted user's avatar: %d", res.StatusCode)
	}

	for range 2 {
		if u := decodeUser(t, send(t, client, "DELETE", mine, nil)); u.AvatarRev != 0 {
			t.Errorf("after delete: %d", u.AvatarRev)
		}
	}
	if res := get(t, versioned, nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("removed avatar: %d", res.StatusCode)
	}
}
