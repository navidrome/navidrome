package model_test

import (
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("QueryOptions", func() {
	DescribeTable("Where",
		func(existing sqlb.Sqlizer, expectedSQL string, expectedArgs ...any) {
			opts := model.QueryOptions{Sort: "name", Max: 10, Filters: existing}

			got := opts.Where(sqlb.Eq{"library_id": 2})

			sql, args, err := got.Filters.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo(expectedSQL))
			Expect(args).To(Equal(expectedArgs))
			Expect(got.Sort).To(Equal("name"))
			Expect(got.Max).To(Equal(10))
			Expect(opts).To(Equal(model.QueryOptions{Sort: "name", Max: 10, Filters: existing}))
		},
		Entry("uses the condition alone when there is no filter", nil, "library_id = ?", 2),
		Entry("requires both when there is one", sqlb.Gt{"rating": 3}, "(rating > ? AND library_id = ?)", 3, 2),
	)
})
