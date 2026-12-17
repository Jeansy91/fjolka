// Package logsafe cleans user-controlled text before it is written to a log,
// so a request can't forge or split log lines.
package logsafe

import "strings"

// Clean replaces line breaks and the other control characters with a space.
func Clean(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
}

// Err returns the message of err, cleaned. A nil error gives "".
func Err(err error) string {
	if err == nil {
		return ""
	}
	return Clean(err.Error())
}
