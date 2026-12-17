package importer

import (
	"path"
	"regexp"
	"strings"
)

var reDrive = regexp.MustCompile(`^[A-Za-z]:`)

// normalize turns a path of a client into a clean path with "/" and no trailing slash.
func normalize(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

// MapPath turns a path as a download client sees it into the path Fjolka
// sees: the part below remote is moved below local. Paths outside remote, and
// an empty mapping, leave the path as it is; the second result says whether
// the mapping applied.
func MapPath(remote, local, p string) (string, bool) {
	r, l := normalize(remote), normalize(local)
	if r == "" || l == "" {
		return p, false
	}
	q := normalize(p)
	if r == "/" {
		return path.Join(l, q), true
	}
	rest, ok := strings.CutPrefix(q, r)
	if !ok && reDrive.MatchString(r) && len(q) >= len(r) && strings.EqualFold(q[:len(r)], r) {
		rest, ok = q[len(r):], true
	}
	if !ok || (rest != "" && rest[0] != '/') {
		return p, false
	}
	return path.Join(l, rest), true
}
