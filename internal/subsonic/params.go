package subsonic

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// params are the request parameters of a GET query or a form-encoded POST
// body (the OpenSubsonic formPost extension).
type params url.Values

// parseParams reads the parameters. Bodies are limited to 1 MiB.
func parseParams(w http.ResponseWriter, r *http.Request) (params, error) {
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		return cleanClient(params(r.Form)), nil
	}
	return cleanClient(params(r.URL.Query())), nil
}

// maxClientRunes caps the client name ("c"), which is stored and shown.
const maxClientRunes = 64

// cleanClient strips control characters from the client name and cuts it to
// maxClientRunes, so every later use of p.str("c") is safe.
func cleanClient(p params) params {
	vals := url.Values(p)
	if !vals.Has("c") {
		return p
	}
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, vals.Get("c"))
	if r := []rune(name); len(r) > maxClientRunes {
		name = string(r[:maxClientRunes])
	}
	vals.Set("c", name)
	return p
}

func (p params) str(name string) string { return url.Values(p).Get(name) }

func (p params) has(name string) bool { return url.Values(p).Has(name) }

// int returns the number in name, or def when it is missing or not a number.
func (p params) int(name string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(p.str(name)))
	if err != nil {
		return def
	}
	return n
}

// clamp keeps n within [lo, hi].
func clamp(n, lo, hi int) int { return min(max(n, lo), hi) }
