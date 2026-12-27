package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// A signed token lets a client without the session cookie make some requests
// for one person. It is "<payload>.<mac>", both base64url: the payload holds
// the user id and the expiry, the mac is HMAC-SHA256 over the payload with a
// key derived from the server's secret key (so it needs no storage and changes
// together with the secret key). The key also depends on the purpose, so a
// token is worth nothing anywhere else. Whether the person still exists is
// checked by the caller on every use.

func (k *Keys) tokenMAC(purpose string, payload []byte) []byte {
	key := hmac.New(sha256.New, k.current.raw)
	key.Write([]byte(purpose))
	m := hmac.New(sha256.New, key.Sum(nil))
	m.Write(payload)
	return m.Sum(nil)
}

func (k *Keys) newToken(purpose string, userID int64, expires time.Time) string {
	payload := []byte(strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(expires.Unix(), 10))
	enc := base64.RawURLEncoding.Strict()
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(k.tokenMAC(purpose, payload))
}

// parseToken checks signature, purpose and expiry and returns the person's id.
func (k *Keys) parseToken(purpose, token string, now time.Time) (int64, bool) {
	p, m, ok := strings.Cut(token, ".")
	if !ok || len(token) > 128 {
		return 0, false
	}
	enc := base64.RawURLEncoding.Strict()
	payload, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(m)
	if err1 != nil || err2 != nil || len(payload) == 0 {
		return 0, false
	}
	if !hmac.Equal(mac, k.tokenMAC(purpose, payload)) {
		return 0, false
	}
	user, exp, ok := strings.Cut(string(payload), ":")
	if !ok {
		return 0, false
	}
	id, err1 := strconv.ParseInt(user, 10, 64)
	unix, err2 := strconv.ParseInt(exp, 10, 64)
	if err1 != nil || err2 != nil || !now.Before(time.Unix(unix, 0)) {
		return 0, false
	}
	return id, true
}
