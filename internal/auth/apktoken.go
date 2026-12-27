package auth

import "time"

// APKTokenTTL is how long a link to the Android app works: long enough for a
// download that is interrupted to be taken up again.
const APKTokenTTL = 10 * time.Minute

// NewAPKToken signs a token for a person, valid until expires. It lets the
// phone's browser, which usually isn't signed in, download the Android app,
// and nothing else; see signedtoken.go.
func (k *Keys) NewAPKToken(userID int64, expires time.Time) string {
	return k.newToken("fjolka app download token v1", userID, expires)
}

// ParseAPKToken checks an APK token and returns the person's id.
func (k *Keys) ParseAPKToken(token string, now time.Time) (int64, bool) {
	return k.parseToken("fjolka app download token v1", token, now)
}
