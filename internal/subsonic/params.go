package subsonic

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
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
		return params(r.Form), nil
	}
	return params(r.URL.Query()), nil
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
