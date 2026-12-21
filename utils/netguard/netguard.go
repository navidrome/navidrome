// Package netguard keeps outbound connections driven by untrusted input away from internal addresses.
package netguard

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"
)

var ErrPrivateAddress = errors.New("dial to private/loopback address blocked")

var (
	globalIPv6 = netip.MustParsePrefix("2000::/3")
	sixToFour  = netip.MustParsePrefix("2002::/16")
	nat64      = netip.MustParsePrefix("64:ff9b::/96")

	// nonGlobal lists the IANA special-purpose blocks that are not globally reachable. It blocks each
	// block whole, including its few global anycast exceptions (such as 192.0.0.9), so it fails closed.
	nonGlobal = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("224.0.0.0/3"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

// IsPrivateIP reports whether ip is anything but a globally routable unicast address, judging
// 6to4 and NAT64 addresses by the IPv4 address they carry. An invalid ip counts as private.
func IsPrivateIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	return !ok || isPrivateAddr(addr.Unmap())
}

func isPrivateAddr(addr netip.Addr) bool {
	addr = embeddedIPv4(addr)
	if addr.Is6() && !globalIPv6.Contains(addr) {
		return true
	}
	return slices.ContainsFunc(nonGlobal, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func embeddedIPv4(addr netip.Addr) netip.Addr {
	b := addr.As16()
	switch {
	case sixToFour.Contains(addr):
		return netip.AddrFrom4([4]byte(b[2:6]))
	case nat64.Contains(addr):
		return netip.AddrFrom4([4]byte(b[12:16]))
	}
	return addr
}

// DialControl returns a net.Dialer Control hook that rejects private addresses not covered by allowed.
// It sees the resolved IP, so DNS names, redirects and rebinding cannot get around it.
func DialControl(allowed ...netip.Prefix) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("%w: unparseable address %q: %w", ErrPrivateAddress, address, err)
		}
		addr := ap.Addr().Unmap()
		if !isPrivateAddr(addr.WithZone("")) {
			return nil
		}
		for _, p := range allowed {
			if p.Contains(addr) {
				return nil
			}
		}
		return fmt.Errorf("%w: %s", ErrPrivateAddress, address)
	}
}
