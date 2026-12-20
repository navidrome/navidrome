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
