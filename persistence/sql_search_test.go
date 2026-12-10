package persistence

import (
	"github.com/navidrome/navidrome/conf"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("sqlRepository", func() {
	Describe("formatFullText", func() {
		It("prefixes with a space", func() {
			Expect(formatFullText("legiao urbana")).To(Equal(" legiao urbana"))
		})
	})

	DescribeTable("getSearchStrategy",
		func(backend string, fullString bool, query, expected string) {
			conf.Update(func(c *conf.Options) {
				c.Search.Backend = backend
				c.Search.FullString = fullString
			})

			sql, _, err := getSearchStrategy("media_file", query).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(ContainSubstring(expected))
		},
		Entry("uses FTS by default", "fts", false, "test", "MATCH"),
		Entry("uses legacy LIKE when the backend is legacy", "legacy", false, "test", "media_file.full_text LIKE"),
		Entry("falls back to legacy LIKE when FullString is enabled", "fts", true, "test", "media_file.full_text LIKE"),
		Entry("routes CJK queries to the column LIKE search", "fts", false, "周杰伦", "media_file.title LIKE"),
		Entry("uses legacy for CJK when the backend is legacy", "legacy", false, "周杰伦", "media_file.full_text LIKE"),
	)
})
