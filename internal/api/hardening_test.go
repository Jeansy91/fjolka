package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityHeaders(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, path := range []string{"/api/health", "/api/artists", "/rest/ping.view", "/"} {
		res := get(t, srv.URL+path, nil)
		h := res.Header
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s: headers = %v", path, h)
		}
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "script-src 'self' https://www.gstatic.com", "frame-ancestors 'none'", "object-src 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "script-src 'self' 'unsafe") {
			t.Errorf("%s: scripts must not allow unsafe sources", path)
		}
	}
}

func TestSafeImageType(t *testing.T) {
	for ct, want := range map[string]bool{
		"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true,
		"image/svg+xml": false, "text/html; charset=utf-8": false, "application/octet-stream": false, "image/bmp": false,
	} {
		if safeImageType(ct) != want {
			t.Errorf("safeImageType(%q) = %v", ct, !want)
		}
	}
}

func TestProxyTrust(t *testing.T) {
	req := func(remote, xff, proto string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		if proto != "" {
			r.Header.Set("X-Forwarded-Proto", proto)
		}
		return r
	}
	for _, tc := range []struct {
		name, setting, remote string
		wantIP                string
		wantHTTPS             bool
	}{
		{"default trusts private", "", "192.168.1.5:1234", "1.2.3.4", true},
		{"default trusts loopback", "", "127.0.0.1:1234", "1.2.3.4", true},
		{"default ignores public", "", "8.8.8.8:1234", "8.8.8.8", false},
		{"none", "none", "127.0.0.1:1234", "127.0.0.1", false},
		{"listed ip", "10.0.0.2", "10.0.0.2:80", "1.2.3.4", true},
		{"unlisted private", "10.0.0.2", "10.0.0.3:80", "10.0.0.3", false},
		{"cidr", "172.20.0.0/16, 10.0.0.2", "172.20.5.5:80", "1.2.3.4", true},
		{"public proxy by cidr", "203.0.113.0/24", "203.0.113.9:80", "1.2.3.4", true},
	} {
		trust, err := ParseProxyTrust(tc.setting)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		s := &Server{proxies: trust}
		r := req(tc.remote, "1.2.3.4", "https")
		if got := s.clientIP(r); got != tc.wantIP {
			t.Errorf("%s: clientIP = %s, want %s", tc.name, got, tc.wantIP)
		}
		if got := s.isHTTPS(r); got != tc.wantHTTPS {
			t.Errorf("%s: isHTTPS = %v, want %v", tc.name, got, tc.wantHTTPS)
		}
	}
	if _, err := ParseProxyTrust("10.0.0.0/8, banana"); err == nil {
		t.Error("expected an error for an invalid entry")
	}
}

func TestSecureCookies(t *testing.T) {
	for _, forced := range []bool{false, true} {
		s := &Server{secureCookies: forced}
		w := httptest.NewRecorder()
		s.setCookie(w, httptest.NewRequest("GET", "/", nil), "tok")
		if got := w.Result().Cookies()[0].Secure; got != forced {
			t.Errorf("forced=%v: Secure = %v", forced, got)
		}
	}
	// Auto: HTTPS via a trusted proxy sets it.
	s := &Server{}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:1"
	r.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	s.setCookie(w, r, "tok")
	if !w.Result().Cookies()[0].Secure {
		t.Error("auto mode should set Secure behind an HTTPS proxy")
	}
}

func TestChangePasswordRateLimited(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for i := 0; i < 10; i++ {
		if res := send(t, client, "POST", srv.URL+"/api/me/password", map[string]string{"current": "wrong", "new": "another password"}); res.StatusCode != http.StatusForbidden {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
	if res := send(t, client, "POST", srv.URL+"/api/me/password", map[string]string{"current": "correct horse", "new": "another password"}); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("after the limit: %d", res.StatusCode)
	}
}

func TestExtraSecurityHeaders(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, path := range []string{"/api/health", "/rest/ping.view", "/"} {
		h := get(t, srv.URL+path, nil).Header
		pp := h.Get("Permissions-Policy")
		for _, want := range []string{"camera=()", "microphone=()", "geolocation=()", "payment=()", "usb=()"} {
			if !strings.Contains(pp, want) {
				t.Errorf("%s: Permissions-Policy %q lacks %q", path, pp, want)
			}
		}
		for _, bad := range []string{"autoplay", "fullscreen"} {
			if strings.Contains(pp, bad) {
				t.Errorf("%s: Permissions-Policy restricts %s", path, bad)
			}
		}
		if h.Get("Cross-Origin-Opener-Policy") != "same-origin" {
			t.Errorf("%s: COOP = %q", path, h.Get("Cross-Origin-Opener-Policy"))
		}
		corp := h.Get("Cross-Origin-Resource-Policy")
		if strings.HasPrefix(path, "/rest/") != (corp == "") || (corp != "" && corp != "same-origin") {
			t.Errorf("%s: CORP = %q", path, corp)
		}
		if h.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS over plain HTTP", path)
		}
	}
	// HSTS only for HTTPS requests (here: from a trusted proxy that says so).
	res := get(t, srv.URL+"/api/health", map[string]string{"X-Forwarded-Proto": "https"})
	if res.Header.Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Errorf("HSTS over HTTPS = %q", res.Header.Get("Strict-Transport-Security"))
	}
}

func TestLimiterAddrGroupsIPv6(t *testing.T) {
	s := &Server{}
	for remote, want := range map[string]string{
		"[2001:db8:1:2:aaaa::1]:80": "2001:db8:1:2::/64",
		"[2001:db8:1:2:bbbb::9]:80": "2001:db8:1:2::/64",
		"[::ffff:192.0.2.7]:80":     "192.0.2.7",
		"192.0.2.8:80":              "192.0.2.8",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if got := s.clientIP(r); got != want {
			t.Errorf("clientIP(%s) = %s, want %s", remote, got, want)
		}
	}
}
