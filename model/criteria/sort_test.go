package criteria

import (
	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = Describe("OrderByFields", func() {
	asc := func(f string) SortField { return SortField{Field: f} }
	desc := func(f string) SortField { return SortField{Field: f, Desc: true} }

	DescribeTable("parses the sort spec",
		func(sort, order string, expected ...SortField) {
			c := Criteria{Sort: sort, Order: order}
			gomega.Expect(c.OrderByFields()).To(gomega.Equal(expected))
		},
		Entry("defaults to title ascending when Sort is empty", "", "", asc("title")),
		Entry("parses descending prefix", "-rating", "", desc("rating")),
		Entry("parses ascending prefix", "+title", "", asc("title")),
		Entry("parses multiple comma-separated fields", "title,-rating", "", asc("title"), desc("rating")),
		Entry("inverts directions when Order is desc", "-date,title", "desc", asc("date"), desc("title")),
		Entry("skips invalid fields", "bogus,title", "", asc("title")),
		Entry("falls back to title when all fields are invalid", "bogus,invalid", "", asc("title")),
		Entry("resolves tag aliases (albumtype -> releasetype)", "albumtype", "", asc("releasetype")),
		Entry("handles the random field", "random", "", asc("random")),
		Entry("ignores invalid Order value", "-title", "invalid", desc("title")),
		Entry("handles whitespace in fields", " title , -rating ", "", asc("title"), desc("rating")),
		Entry("skips empty parts from trailing commas", "title,,rating,", "", asc("title"), asc("rating")),
	)

	It("resolves field aliases (recordingdate -> date)", func() {
		AddTagNames([]string{"recordingdate"})
		c := Criteria{Sort: "recordingdate"}
		gomega.Expect(c.OrderByFields()).To(gomega.Equal([]SortField{{Field: "date", Desc: false}}))
	})
})

var _ = Describe("SortFieldNames", func() {
	It("returns canonical field names", func() {
		c := Criteria{Sort: "title,-rating,albumtype"}
		gomega.Expect(c.SortFieldNames()).To(gomega.Equal([]string{"title", "rating", "releasetype"}))
	})

	It("defaults to title when Sort is empty", func() {
		c := Criteria{}
		gomega.Expect(c.SortFieldNames()).To(gomega.Equal([]string{"title"}))
	})
})
