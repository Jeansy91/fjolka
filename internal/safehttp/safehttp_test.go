package safehttp

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestBlockedIP(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "10.1.2.3", "192.168.1.1", "172.16.0.1", "169.254.169.254", "fe80::1",
		"fd00::1", "100.64.0.1", "0.0.0.0", "::", "224.0.0.1", "::ffff:127.0.0.1", "::ffff:10.0.0.1"} {
		if !BlockedIP(netip.MustParseAddr(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "93.184.216.34", "2606:4700::1111"} {
		if BlockedIP(netip.MustParseAddr(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}
}

func TestLoopbackBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, err := New(5*time.Second, nil).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("want blocked, got %v", err)
	}
	AllowLoopback = true
	defer func() { AllowLoopback = false }()
	res, err := New(5*time.Second, nil).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}

func TestRedirects(t *testing.T) {
	AllowLoopback = true
	defer func() { AllowLoopback = false }()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/ftp":
			http.Redirect(w, r, "ftp://example.com/x", http.StatusFound)
		case "/veto":
			http.Redirect(w, r, "/ok", http.StatusFound)
		}
	}))
	defer srv.Close()
	for _, p := range []string{"/loop", "/ftp"} {
		if res, err := New(5*time.Second, nil).Get(srv.URL + p); err == nil {
			res.Body.Close()
			t.Errorf("%s: want error", p)
		}
	}
	veto := New(5*time.Second, func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse })
	res, err := veto.Get(srv.URL + "/veto")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Errorf("status %d", res.StatusCode)
	}
}

func TestProxyAddressIsAllowed(t *testing.T) {
	// The proxy and the target are both on loopback, which is blocked.
	var viaProxy bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		viaProxy = true
		_, _ = w.Write([]byte("proxied"))
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	c := newClient(5*time.Second, nil, func(*http.Request) (*url.URL, error) { return pu, nil })
	res, err := c.Get("http://example.invalid/img")
	if err != nil {
		t.Fatalf("request through the proxy: %v", err)
	}
	res.Body.Close()
	if !viaProxy {
		t.Error("request did not go through the proxy")
	}

	// Without a proxy the same loopback address stays blocked.
	direct := newClient(5*time.Second, nil, func(*http.Request) (*url.URL, error) { return nil, nil })
	if res, err := direct.Get(proxy.URL); err == nil {
		res.Body.Close()
		t.Error("direct loopback request should be blocked")
	}
}
