package auth

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 with SHA-1 is what authenticator apps support
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"time"
)

// The TOTP parameters (RFC 6238) that every authenticator app understands.
const (
	totpSecretLength = 20
	totpDigits       = 6
	totpPeriod       = 30 // seconds
	// totpSkew is how many steps a phone's clock may be off in either direction.
	totpSkew = 1
)

// hotp is the code of one counter value (RFC 4226).
func hotp(secret []byte, counter uint64, digits int) string {
	mac := hmac.New(sha1.New, secret)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, value%mod)
}

// matchTOTP returns the time step around now whose code this is. All steps are
// compared, so the time taken doesn't tell which one matched.
func matchTOTP(secret []byte, code string, now time.Time) (step int64, ok bool) {
	current := now.Unix() / totpPeriod
	for s := current - totpSkew; s <= current+totpSkew; s++ {
		want := hotp(secret, uint64(s), totpDigits) //nolint:gosec // the time since 1970 is positive
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			step, ok = s, true
		}
	}
	return step, ok
}
