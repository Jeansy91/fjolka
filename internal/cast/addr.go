// Package cast lets the server itself find Chromecasts, control them and hold
// the play queue, so music goes on playing with the browser closed (see
// docs/casting.md).
package cast

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"unicode"
)

// ErrAddress means a device address that is not on the home network.
var ErrAddress = errors.New("only private network addresses are allowed")

var metadataAddrs = []netip.Addr{netip.MustParseAddr("169.254.169.254"), netip.MustParseAddr("fd00:ec2::254")}

func isMetadata(ip netip.Addr) bool {
	for _, m := range metadataAddrs {
		if ip == m {
			return true
		}
	}
	return false
}

// discoveredAddr reports whether an address a device announced may be used:
// private or link-local unicast, never loopback or a cloud metadata service.
func discoveredAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return (ip.IsPrivate() || ip.IsLinkLocalUnicast()) && !ip.IsLoopback() && !isMetadata(ip)
}

// manualAddr is the stricter rule for addresses an admin enters: private only.
func manualAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsPrivate() && !isMetadata(ip)
}

// resolve turns a host (IP or name) into the addresses that pass allow.
func resolve(ctx context.Context, host string, allow func(netip.Addr) bool) ([]netip.Addr, error) {
	var all []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		all = []netip.Addr{ip}
	} else {
		var err error
		if all, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
			return nil, ErrUnreachable
		}
	}
	var out []netip.Addr
	for _, ip := range all {
		ip = ip.Unmap()
		if ip.Zone() == "" && allow(ip) {
			out = append(out, ip)
		}
	}
	if len(out) == 0 {
		return nil, ErrAddress
	}
	return out, nil
}

// cleanName makes a name from the network safe to show and to log.
func cleanName(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100])
	}
	return s
}
