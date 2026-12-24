package api

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// contentSecurityPolicy fits the built web app: everything comes from the
// same origin, except pictures: the preview of a playlist import shows the
// cover of the other service (https only). Svelte sets inline style attributes, hence 'unsafe-inline'
// for styles (but not for scripts). The Google Cast sender (loaded only when
// the person turns Chromecast on) comes from gstatic.com and from Chrome's own
// Cast extension; nothing else is allowed to run scripts.
const contentSecurityPolicy = "default-src 'self'; script-src 'self' https://www.gstatic.com chrome-extension://pkedcjkdefgpdelpbcmbmeomcjbeemfm; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob: https:; media-src 'self' blob:; connect-src 'self'; font-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// permissionsPolicy switches off browser features the app never uses.
// Autoplay, fullscreen and media stay allowed.
const permissionsPolicy = "camera=(), microphone=(), geolocation=(), payment=(), usb=()"

// securityHeaders adds browser hardening headers to every response. Handlers
// further down may still override them.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("Permissions-Policy", permissionsPolicy)
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// Subsonic web clients on other origins load covers and streams.
		if !strings.HasPrefix(r.URL.Path, "/rest/") {
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
		}
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// optional is the handler of a route that needs an optional service: without it
// the route answers 404. New sets the services and nothing changes them later,
// so this is decided when the route is registered. It goes inside authed or
// admin, so that the session is checked first.
func optional(available bool, next http.HandlerFunc) http.HandlerFunc {
	if available {
		return next
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	}
}

type ctxKey struct{}

// timing records the request start so responses can report Server-Timing,
// and logs slow requests.
func (s *Server) timing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, start)))
		if d := time.Since(start); d > 250*time.Millisecond && !longRunning(r.URL.Path) {
			s.log.Warn("slow request", "method", r.Method, "path", logPath(r), "took", d.Round(time.Millisecond))
		}
	})
}

// longRunning is true for paths that send audio, which takes as long as the
// song plays or the transcode runs, for the download of the Android app and
// for the playback event stream.
func longRunning(p string) bool {
	// Listing Cast devices waits for the network to answer.
	return p == playbackEvents || p == androidAPKPath || p == "/api/cast/devices" || strings.HasSuffix(p, "/stream") || strings.HasPrefix(p, "/rest/stream") || strings.HasPrefix(p, "/rest/download")
}
