package plugins

import (
	"strings"

	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const notInAllowedHosts = "is not in the plugin's allowed hosts"

var _ = Describe("hostLimit", func() {
	DescribeTable("compares the host written in the URL",
		func(allowed []string, host string, matcher OmegaMatcher) {
			Expect(hostLimit{restricted: true, hosts: allowed}.check(host)).To(matcher)
		},
		Entry("in lowercase", []string{"*.example.com"}, "API.Example.com", Succeed()),
		Entry("without the port", []string{"audio_muse"}, "audio_muse:8000", Succeed()),
		Entry("naming the blocked host", []string{"example.com"}, "other.com:80",
			MatchError(`host "other.com:80" is not in the plugin's allowed hosts`)),
	)
})

var _ = Describe("normalizeAllowedHosts", func() {
	DescribeTable("accepts", func(input, expected string) {
		Expect(normalizeAllowedHosts(input)).To(Equal(expected))
	},
		Entry("hostnames, trimmed and in lowercase", `[" API.Example.com ","localhost"]`, `["api.example.com","localhost"]`),
		Entry("a hostname with an underscore", `["audio_muse"]`, `["audio_muse"]`),
		Entry("a subdomain wildcard", `["*.example.com"]`, `["*.example.com"]`),
		Entry("IP addresses", `["127.0.0.1","::1"]`, `["127.0.0.1","::1"]`),
		Entry("CIDR ranges", `["10.0.0.0/8","fd00::/8"]`, `["10.0.0.0/8","fd00::/8"]`),
		Entry("an empty list", `[]`, `[]`),
		Entry("an empty string as an empty list", ``, `[]`),
	)

	DescribeTable("rejects", func(input, message string) {
		_, err := normalizeAllowedHosts(input)
		Expect(err).To(MatchError(model.ErrValidation))
		Expect(err).To(MatchError(ContainSubstring(message)))
	},
		Entry("one bad entry among good ones", `["example.com","bad host"]`, `"bad host"`),
		Entry("a URL", `["http://example.com"]`, `"http://example.com"`),
		Entry("a hostname with a port", `["example.com:8000"]`, `"example.com:8000"`),
		Entry("a bare wildcard", `["*"]`, `"*"`),
		Entry("a wildcard inside a name", `["api.*.com"]`, `"api.*.com"`),
		Entry("a blank entry", `[" "]`, `" "`),
		Entry("a CIDR range with a bad mask", `["10.0.0.0/33"]`, `"10.0.0.0/33"`),
		Entry("a name over 253 characters", `["`+strings.Repeat("a.", 127)+`"]`, "invalid allowed host"),
		Entry("invalid JSON", `["example.com"`, "must be a JSON array"),
		Entry("JSON that is not an array", `{"host":"example.com"}`, "must be a JSON array"),
		Entry("a JSON null", `null`, "must be a JSON array"),
	)
})

var _ = Describe("host_netguard", func() {
	DescribeTable("checkPrivateDial",
		func(requiredHosts []string, address string, allowed bool) {
			err := checkPrivateDial(requiredHosts, address)
			if allowed {
				Expect(err).ToNot(HaveOccurred())
			} else {
				Expect(err).To(MatchError(ContainSubstring("blocked")))
			}
		},
		Entry("blocks IPv6 loopback with a zone", nil, "[::1%lo]:80", false),
		// Go's dialer reports an IPv4-mapped address with a zone in this form.
		Entry("blocks IPv4 loopback with a zone", nil, "127.0.0.1%lo:80", false),
		Entry("blocks CGNAT", nil, "100.64.0.1:80", false),
		Entry("blocks a 6to4 address that embeds loopback", nil, "[2002:7f00:1::]:80", false),
		Entry("blocks a NAT64 address that embeds cloud metadata", nil, "[64:ff9b::a9fe:a9fe]:80", false),
		Entry("allows public IPv4", nil, "93.184.216.34:443", true),
		Entry("allows public IPv6 with a zone", nil, "[2606:4700:4700::1111%eth0]:443", true),
		Entry("allows a zoned address covered by a CIDR entry", []string{"fe80::/10"}, "[fe80::1%eth0]:80", true),
		Entry("allows a zoned address listed with its zone", []string{"fe80::1%eth0"}, "[fe80::1%eth0]:80", true),
		Entry("blocks a zoned address outside the CIDR entry", []string{"fd00::/8"}, "[fe80::1%eth0]:80", false),
	)

	DescribeTable("isHostInAllowlist",
		func(requiredHosts []string, hostname string, expected bool) {
			Expect(isHostInAllowlist(requiredHosts, hostname)).To(Equal(expected))
		},
		Entry("a zone does not match a name wildcard", []string{"*.example.com"}, "::ffff:93.184.216.34%x.example.com", false),
		Entry("a name matches a name wildcard", []string{"*.example.com"}, "x.example.com", true),
		Entry("'*' matches an IP", []string{"*"}, "::1%lo", true),
		Entry("an IP entry matches with a zone", []string{"::1"}, "::1%lo", true),
		Entry("an entry with a zone matches", []string{"fe80::1%eth0"}, "fe80::1%eth0", true),
		Entry("a CIDR entry matches an IPv4-mapped address", []string{"10.0.0.0/8"}, "::ffff:10.0.0.1", true),
	)
})
