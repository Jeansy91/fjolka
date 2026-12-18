package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// CastTokenTTL is how long a Cast token stays valid. The web app asks for a
// new one well before that.
const CastTokenTTL = 12 * time.Hour

// ErrInvalidCastToken means a Cast token is malformed, forged or expired.
var ErrInvalidCastToken = errors.New("invalid cast token")

// A Cast token lets a Chromecast, which has no session cookie, fetch songs
// and covers of one person. It is "<payload>.<mac>", both base64url: the
// payload holds the user id and the expiry, the mac is HMAC-SHA256 over the
// payload with a key derived from the server's secret key (so it needs no
// storage and changes together with the secret key). Whether the person still
// exists is checked by the caller on every use.

func (k *Keys) castKey() []byte {
	m := hmac.New(sha256.New, k.current.raw)
	m.Write([]byte("fjolka cast token v1"))
	return m.Sum(nil)
}

func (k *Keys) castMAC(payload []byte) []byte {
	m := hmac.New(sha256.New, k.castKey())
	m.Write(payload)
	return m.Sum(nil)
}

// NewCastToken signs a token for a person, valid until expires.
func (k *Keys) NewCastToken(userID int64, expires time.Time) string {
	payload := []byte(strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(expires.Unix(), 10))
	enc := base64.RawURLEncoding.Strict()
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(k.castMAC(payload))
}

// ParseCastToken checks the signature and expiry and returns the person's id.
func (k *Keys) ParseCastToken(token string, now time.Time) (int64, error) {
	p, m, ok := strings.Cut(token, ".")
	if !ok || len(token) > 128 {
		return 0, ErrInvalidCastToken
	}
	enc := base64.RawURLEncoding.Strict()
	payload, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(m)
	if err1 != nil || err2 != nil || len(payload) == 0 {
		return 0, ErrInvalidCastToken
	}
	if !hmac.Equal(mac, k.castMAC(payload)) {
		return 0, ErrInvalidCastToken
	}
	user, exp, ok := strings.Cut(string(payload), ":")
	if !ok {
		return 0, ErrInvalidCastToken
	}
	id, err1 := strconv.ParseInt(user, 10, 64)
	unix, err2 := strconv.ParseInt(exp, 10, 64)
	if err1 != nil || err2 != nil || !now.Before(time.Unix(unix, 0)) {
		return 0, ErrInvalidCastToken
	}
	return id, nil
}
