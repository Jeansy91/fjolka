// Package safehttp provides an HTTP client for fetching URLs that come from
// untrusted data (upstream API answers). It refuses to connect to internal
// addresses, also after redirects and DNS resolution.
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// AllowLoopback lets the client connect to loopback addresses. It exists for
// tests that serve fixtures from httptest servers; production code must not
// set it.
var AllowLoopback bool

// MaxRedirects is the number of redirect hops a request may follow.
const MaxRedirects = 5

// ErrBlocked is returned when the target address is not allowed.
var ErrBlocked = errors.New("address not allowed")

var blocked = mustPrefixes("100.64.0.0/10", "fc00::/7", "169.254.0.0/16", "fe80::/10", "0.0.0.0/8")

func mustPrefixes(s ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range s {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

// BlockedIP reports whether ip is loopback, private, link-local, unique
// local, CGNAT, unspecified or multicast. Loopback is allowed when
// AllowLoopback is set.
func BlockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() {
		return !AllowLoopback
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Control is a net.Dialer Control function that rejects blocked addresses.
func Control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, host)
	}
	if BlockedIP(ip) {
		return fmt.Errorf("%w: %s", ErrBlocked, host)
	}
	return nil
}

// New returns a client with the given timeout. Redirects are limited to
// MaxRedirects hops and to http and https. check, if not nil, is called for
// every redirect hop and may veto it.
//
// A proxy from the environment (HTTP_PROXY, HTTPS_PROXY, NO_PROXY) is
// honoured. The proxy's own address is exempt from the address check, since
// proxies are often on a private network. While a request goes through a
// proxy, the proxy makes the connection to the target, so the target address
// check can't apply; the scheme, host and hop limits of the redirect checks
// still do. Direct connections are always checked.
func New(timeout time.Duration, check func(req *http.Request, via []*http.Request) error) *http.Client {
	return newClient(timeout, check, http.ProxyFromEnvironment)
}

func newClient(timeout time.Duration, check func(req *http.Request, via []*http.Request) error,
	proxy func(*http.Request) (*url.URL, error)) *http.Client {
	var proxies sync.Map // host:port of proxies returned by proxy
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = func(r *http.Request) (*url.URL, error) {
		u, err := proxy(r)
		if u != nil && err == nil {
			proxies.Store(canonicalAddr(u), true)
		}
		return u, err
	}
	checked := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: Control}
	plain := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if _, ok := proxies.Load(strings.ToLower(addr)); ok {
			return plain.DialContext(ctx, network, addr)
		}
		return checked.DialContext(ctx, network, addr)
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: base,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to a non-http address")
			}
			if len(via) >= MaxRedirects {
				return errors.New("too many redirects")
			}
			if check != nil {
				return check(req, via)
			}
			return nil
		},
	}
}

// canonicalAddr returns the host:port the transport dials for a proxy URL.
func canonicalAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return strings.ToLower(net.JoinHostPort(u.Hostname(), port))
}
