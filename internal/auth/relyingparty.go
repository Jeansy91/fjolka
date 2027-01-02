package auth

import (
	"net"
	"net/url"
	"strings"
)

// RelyingParty is the address a passkey belongs to. Fjolka has no setting for
// its own address; it is whatever the browser says it is on.
type RelyingParty struct {
	// ID is the hostname.
	ID string
	// Origin is scheme://host[:port] as the browser writes it.
	Origin string
}

// ParseRelyingParty takes the Origin header of a request and its Host. The two
// must name the same host and port. Browsers only offer passkeys on https (or
// localhost) and on names, not IP addresses.
//
// The scheme comes from the Origin, not from X-Forwarded-Proto: the browser
// signs the origin it is really on, so a wrong one only makes the check fail.
//
// A passkey is bound to the whole origin, not just the hostname (rp ID). The
// authenticator signs for any port of that host, so another service on the same
// machine could pass an answer it got on to Fjolka, with Origin and Host set to
// its own address. Comparing with the origin stored at registration stops that.
func ParseRelyingParty(origin, host string) (RelyingParty, error) {
	o, err := url.Parse(origin)
	if err != nil || o.Host == "" || o.User != nil || o.Path != "" || o.RawQuery != "" || o.Fragment != "" {
		return RelyingParty{}, ErrPasskeysUnavailable
	}
	defaultPort, known := defaultPorts[o.Scheme]
	if !known {
		return RelyingParty{}, ErrPasskeysUnavailable
	}
	h, err := url.Parse("//" + host)
	if err != nil || h.User != nil {
		return RelyingParty{}, ErrPasskeysUnavailable
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return defaultPort
	}
	name := strings.ToLower(o.Hostname())
	if name == "" || net.ParseIP(name) != nil || name != HostName(host) || port(o) != port(h) {
		return RelyingParty{}, ErrPasskeysUnavailable
	}
	if o.Scheme == "http" && name != "localhost" {
		return RelyingParty{}, ErrPasskeysUnavailable
	}
	return RelyingParty{ID: name, Origin: canonicalOrigin(o.Scheme, name, port(o))}, nil
}

var defaultPorts = map[string]string{"https": "443", "http": "80"}

// canonicalOrigin is an origin as browsers write it: without the default port.
func canonicalOrigin(scheme, name, port string) string {
	if port == "" || port == defaultPorts[scheme] {
		return scheme + "://" + name
	}
	return scheme + "://" + name + ":" + port
}

// originsForHost are the origins a browser can be on when it sends this Host,
// for requests without an Origin header: https, and on localhost http too.
func originsForHost(host string) []string {
	u, err := url.Parse("//" + host)
	if err != nil || u.Hostname() == "" {
		return []string{}
	}
	name := strings.ToLower(u.Hostname())
	out := []string{canonicalOrigin("https", name, u.Port())}
	if name == "localhost" {
		out = append(out, canonicalOrigin("http", name, u.Port()))
	}
	return out
}

// HostName is the lower case hostname of a Host header, without the port.
func HostName(host string) string {
	u, err := url.Parse("//" + host)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
