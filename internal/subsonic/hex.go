package subsonic

import "encoding/hex"

// decodeHex decodes the hex part of an "enc:" password.
func decodeHex(s string) (string, error) {
	b, err := hex.DecodeString(s)
	return string(b), err
}
