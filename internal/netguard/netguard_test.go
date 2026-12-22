package netguard

import (
	"net/netip"
	"testing"
)

func TestAddresses(t *testing.T) {
	networks := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16"), netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fd00:1::/32")}
	for _, tc := range []struct {
		ip              string
		public, allowed bool
	}{
		{"93.184.215.14", true, true},
		{"2606:2800:21f:cb07:6820:80da:af6b:8b2c", true, true},
		{"::ffff:93.184.215.14", true, true},
		{"127.0.0.1", false, false},
		{"::1", false, false},
		{"10.0.0.5", false, false},
		{"10.20.3.4", false, true},
		{"::ffff:10.20.3.4", false, true},
		{"192.168.1.1", false, false},
		{"100.64.1.1", false, false},
		{"fd00:1::5", false, true},
		{"fd00:2::5", false, false},
		// Metadata services, even when somebody lists the network.
		{"169.254.169.254", false, false},
		{"fe80::1", false, false},
		{"0.0.0.0", false, false},
		{"0.1.2.3", false, false},
		{"224.0.0.1", false, false},
		{"255.255.255.255", false, false},
		// IPv6 addresses that stand for internal IPv4 ones.
		{"64:ff9b::7f00:1", false, false},
		{"64:ff9b::a9fe:a9fe", false, false},
		{"64:ff9b::5db8:d70e", true, true},
		{"2002:7f00:1::", false, false},
		{"2002:a14:304::", false, true},
	} {
		ip := netip.MustParseAddr(tc.ip)
		if got := Public(ip); got != tc.public {
			t.Errorf("Public(%s) = %v", tc.ip, got)
		}
		if got := Allowed(ip, networks); got != tc.allowed {
			t.Errorf("Allowed(%s) = %v", tc.ip, got)
		}
	}
	if Public(netip.Addr{}) || Allowed(netip.Addr{}, networks) {
		t.Error("the zero address is not a destination")
	}
}
