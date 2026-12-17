package subsonic

import (
	"strconv"
	"strings"
)

// IDs are prefixed so that one endpoint can take artists, albums and songs.
const (
	prefixArtist = "ar"
	prefixAlbum  = "al"
	prefixTrack  = "tr"
)

func formatID(prefix string, id int64) string { return prefix + "-" + strconv.FormatInt(id, 10) }

func artistID(id int64) string { return formatID(prefixArtist, id) }
func albumID(id int64) string  { return formatID(prefixAlbum, id) }
func trackID(id int64) string  { return formatID(prefixTrack, id) }

// coverID is the cover art id of an album or artist. A revision above 0
// (cover or photo replaced) is appended, so clients that cache by id fetch
// the new image. parseID ignores the revision.
func coverID(prefix string, id int64, rev int) string {
	s := formatID(prefix, id)
	if rev > 0 {
		s += "_" + strconv.Itoa(rev)
	}
	return s
}

// parseID splits "al-12" or "al-12_3" into its prefix and number.
func parseID(s string) (prefix string, id int64, ok bool) {
	prefix, rest, found := strings.Cut(s, "-")
	if !found || prefix == "" {
		return "", 0, false
	}
	rest, _, _ = strings.Cut(rest, "_")
	n, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return prefix, n, true
}

// parseKind parses an id that must have the given prefix.
func parseKind(s, prefix string) (int64, bool) {
	p, id, ok := parseID(s)
	return id, ok && p == prefix
}
