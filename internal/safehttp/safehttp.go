// Package safehttp provides an HTTP client for fetching URLs that come from
// untrusted data (upstream API answers). It refuses to connect to internal
// addresses, also after redirects and DNS resolution.
package safehttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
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
func New(timeout time.Duration, check func(req *http.Request, via []*http.Request) error) *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	// No proxy: a proxy would do the connecting and defeat the address check.
	base.Proxy = nil
	base.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: Control}).DialContext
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
