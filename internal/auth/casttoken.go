package auth

import (
	"errors"
	"time"
)

// CastTokenTTL is how long a Cast token stays valid. The web app asks for a
// new one well before that.
const CastTokenTTL = 12 * time.Hour

// ErrInvalidCastToken means a Cast token is malformed, forged or expired.
var ErrInvalidCastToken = errors.New("invalid cast token")

// A Cast token lets a Chromecast, which has no session cookie, fetch songs
// and covers of one person, see signedtoken.go.

// NewCastToken signs a token for a person, valid until expires.
func (k *Keys) NewCastToken(userID int64, expires time.Time) string {
	return k.newToken("fjolka cast token v1", userID, expires)
}

// ParseCastToken checks the signature and expiry and returns the person's id.
func (k *Keys) ParseCastToken(token string, now time.Time) (int64, error) {
	id, ok := k.parseToken("fjolka cast token v1", token, now)
	if !ok {
		return 0, ErrInvalidCastToken
	}
	return id, nil
}
