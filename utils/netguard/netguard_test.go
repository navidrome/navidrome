package netguard_test

import (
	"net"
	"net/netip"

	"github.com/navidrome/navidrome/utils/netguard"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("netguard", func() {
	DescribeTable("IsPrivateIP",
		func(addr string, expected bool) {
			Expect(netguard.IsPrivateIP(net.ParseIP(addr))).To(Equal(expected))
		},
		Entry("IPv4 loopback", "127.0.0.1", true),
		Entry("IPv4 loopback range", "127.0.0.2", true),
		Entry("IPv6 loopback", "::1", true),
		Entry("IPv4-mapped IPv6 loopback", "::ffff:127.0.0.1", true),
		Entry("10.x", "10.1.2.3", true),
		Entry("172.16.x", "172.16.0.1", true),
		Entry("192.168.x", "192.168.1.10", true),
		Entry("IPv6 unique local", "fd00::1", true),
		Entry("link-local (cloud metadata)", "169.254.169.254", true),
		Entry("IPv6 link-local", "fe80::1", true),
		Entry("link-local multicast", "224.0.0.1", true),
		Entry("IPv4 unspecified", "0.0.0.0", true),
		Entry("IPv6 unspecified", "::", true),
		Entry("CGNAT shared address space", "100.64.0.1", true),
		Entry("CGNAT upper bound", "100.127.255.255", true),
		Entry("this-network block", "0.1.2.3", true),
		Entry("IETF protocol assignments", "192.0.0.8", true),
		Entry("IPv4 documentation", "192.0.2.1", true),
		Entry("IPv4 documentation TEST-NET-2", "198.51.100.1", true),
		Entry("IPv4 documentation TEST-NET-3", "203.0.113.1", true),
		Entry("6to4 relay anycast", "192.88.99.1", true),
		Entry("benchmarking", "198.18.0.1", true),
		Entry("IPv4 multicast", "239.1.2.3", true),
		Entry("IPv4 reserved", "240.0.0.1", true),
		Entry("IPv4 broadcast", "255.255.255.255", true),
		Entry("6to4 embedding loopback", "2002:7f00:1::", true),
		Entry("6to4 embedding cloud metadata", "2002:a9fe:a9fe::", true),
		Entry("6to4 embedding CGNAT", "2002:6440:1::", true),
		Entry("Teredo", "2001:0:4136:e378:8000:63bf:80ff:fffe", true),
		Entry("NAT64 embedding cloud metadata", "64:ff9b::a9fe:a9fe", true),
		Entry("NAT64 embedding loopback", "64:ff9b::7f00:1", true),
		Entry("NAT64 local-use prefix", "64:ff9b:1::a9fe:a9fe", true),
		Entry("IPv4-compatible IPv6 loopback", "::127.0.0.1", true),
		Entry("IPv6 discard prefix", "100::1", true),
		Entry("IPv6 documentation", "2001:db8::1", true),
		Entry("IPv6 documentation 3fff::/20", "3fff::1", true),
		Entry("IPv6 site-local", "fec0::1", true),
		Entry("IPv6 global multicast", "ff0e::1", true),
		Entry("unparseable address", "garbage", true),
		Entry("public IPv4", "93.184.216.34", false),
		Entry("public IPv4 next to CGNAT", "100.128.0.1", false),
		Entry("6to4 embedding a public IPv4", "2002:5db8:d822::1", false),
		Entry("NAT64 embedding a public IPv4", "64:ff9b::5db8:d822", false),
		Entry("public IPv6 near Teredo", "2001:4860:4860::8888", false),
		Entry("172.32.x is outside the private block", "172.32.0.1", false),
		Entry("public IPv6", "2606:4700:4700::1111", false),
	)

	Describe("DialControl", func() {
		It("rejects private and loopback addresses", func() {
			control := netguard.DialControl()
			for _, addr := range []string{"127.0.0.1:80", "[::1]:443", "169.254.169.254:80", "10.0.0.1:8080", "0.0.0.0:80"} {
				Expect(control("tcp", addr, nil)).To(MatchError(netguard.ErrPrivateAddress), addr)
			}
		})

		It("rejects addresses that are not globally routable", func() {
			control := netguard.DialControl()
			for _, addr := range []string{"100.64.0.1:80", "198.18.0.1:80", "[2002:7f00:1::]:80", "[64:ff9b::a9fe:a9fe]:80", "[64:ff9b:1::a9fe:a9fe]:80", "[2001:0:4136:e378:8000:63bf:80ff:fffe]:80"} {
				Expect(control("tcp", addr, nil)).To(MatchError(netguard.ErrPrivateAddress), addr)
			}
		})

		It("allows public addresses", func() {
			control := netguard.DialControl()
			Expect(control("tcp", "93.184.216.34:443", nil)).To(Succeed())
			Expect(control("tcp6", "[2606:4700:4700::1111]:443", nil)).To(Succeed())
		})

		It("allows private addresses covered by an allowed prefix, and only those", func() {
			control := netguard.DialControl(netip.MustParsePrefix("127.0.0.1/32"))
			Expect(control("tcp", "127.0.0.1:8080", nil)).To(Succeed())
			Expect(control("tcp", "127.0.0.2:8080", nil)).To(MatchError(netguard.ErrPrivateAddress))
		})

		It("matches IPv4-mapped IPv6 addresses against IPv4 prefixes", func() {
			control := netguard.DialControl(netip.MustParsePrefix("127.0.0.0/8"))
			Expect(control("tcp", "[::ffff:127.0.0.1]:80", nil)).To(Succeed())
		})

		It("fails closed when the address is not an IP", func() {
			Expect(netguard.DialControl()("tcp", "localhost:80", nil)).ToNot(Succeed())
			Expect(netguard.DialControl()("tcp", "garbage", nil)).ToNot(Succeed())
		})
	})
})
