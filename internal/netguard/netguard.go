// Package netguard tells public internet addresses from the server's own
// network. Requests izci makes to addresses its users enter (webhooks, Jira,
// uptime checks) go through it when dialing, after DNS resolution, so that
// nobody can make izci call internal services.
package netguard

import "net/netip"

// special are ranges that are neither private nor routable on the internet.
var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),      // "this network", localhost on some systems
	netip.MustParsePrefix("100.64.0.0/10"),  // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),   // protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),  // benchmarks
	netip.MustParsePrefix("240.0.0.0/4"),    // reserved, broadcast
	netip.MustParsePrefix("64:ff9b:1::/48"), // local NAT64
	netip.MustParsePrefix("100::/64"),       // discard
	netip.MustParsePrefix("fec0::/10"),      // former site-local
}

var (
	nat64  = netip.MustParsePrefix("64:ff9b::/96")
	sixTo4 = netip.MustParsePrefix("2002::/16")
)

// plain returns the IPv4 address an IPv6 address stands for (mapped, NAT64,
// 6to4), or the address itself.
func plain(ip netip.Addr) netip.Addr {
	ip = ip.Unmap()
	if !ip.Is6() {
		return ip
	}
	b := ip.As16()
	switch {
	case nat64.Contains(ip):
		return netip.AddrFrom4([4]byte(b[12:16]))
	case sixTo4.Contains(ip):
		return netip.AddrFrom4([4]byte(b[2:6]))
	}
	return ip
}

// Public reports whether ip is a public unicast address.
func Public(ip netip.Addr) bool {
	ip = plain(ip)
	if Forbidden(ip) || ip.IsLoopback() || ip.IsPrivate() {
		return false
	}
	for _, p := range special {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// Forbidden reports whether ip must never be called, not even when an
// administrator allows private networks: link-local addresses (cloud
// metadata services answer there), multicast and unspecified ones.
func Forbidden(ip netip.Addr) bool {
	ip = plain(ip)
	return !ip.IsValid() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		ip.IsInterfaceLocalMulticast()
}

// Allowed reports whether ip may be called: public, or inside one of the
// networks an administrator allowed.
func Allowed(ip netip.Addr, networks []netip.Prefix) bool {
	if Public(ip) {
		return true
	}
	ip = plain(ip)
	if Forbidden(ip) {
		return false
	}
	for _, p := range networks {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
