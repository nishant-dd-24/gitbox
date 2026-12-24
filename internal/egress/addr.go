//go:build !windows

// Package egress is the host side of the sandbox's only network exit
// (SRS §6.4, DESIGN §8, D-010): an HTTP CONNECT proxy served on a unix
// socket in the session runtime directory. The sandbox has no network
// interface except loopback, so this proxy is the only path out; it
// enforces the allowlist and vets every address it dials itself.
package egress

import (
	"net"
	"net/netip"
)

// forbiddenPrefixes are never dialled, whatever a hostname resolves to:
// host and LAN services, special-purpose and non-unicast ranges.
var forbiddenPrefixes = mustPrefixes(
	// IPv4
	"0.0.0.0/8",       // "this network"
	"10.0.0.0/8",      // RFC 1918
	"100.64.0.0/10",   // carrier-grade NAT
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local (incl. cloud metadata 169.254.169.254)
	"172.16.0.0/12",   // RFC 1918
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // 6to4 relay anycast
	"192.168.0.0/16",  // RFC 1918
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, incl. broadcast
	// IPv6
	"::/128",         // unspecified
	"::1/128",        // loopback
	"64:ff9b:1::/48", // local-use NAT64
	"100::/64",       // discard
	"2001::/23",      // IETF protocol assignments (incl. Teredo 2001::/32)
	"2001:db8::/32",  // documentation
	"2002::/16",      // 6to4 (embeds an IPv4 address)
	"fc00::/7",       // unique local
	"fe80::/10",      // link-local
	"fec0::/10",      // deprecated site-local
	"ff00::/8",       // multicast
)

func mustPrefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// nat64 is the well-known NAT64 prefix; its last 32 bits are an IPv4
// address, which is checked like any other.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// Forbidden reports whether addr must never be dialled. IPv4-mapped and
// NAT64 addresses are judged by the IPv4 address they carry. Zoned
// addresses are always forbidden.
func Forbidden(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return true
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.Is6() && nat64.Contains(addr) {
		b := addr.As16()
		addr = netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	}
	for _, p := range forbiddenPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return !addr.IsGlobalUnicast()
}

// LocalAddrs returns the addresses of this host's interfaces. A public
// address assigned to the host is still the host and must not be reached
// from the sandbox.
func LocalAddrs() (map[netip.Addr]bool, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	m := map[netip.Addr]bool{}
	for _, a := range addrs {
		if pn, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(pn.IP); ok {
				m[ip.Unmap()] = true
			}
		}
	}
	return m, nil
}
