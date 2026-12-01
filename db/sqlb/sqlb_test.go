package sqlb_test

import (
	"regexp"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Join", func() {
	It("puts the separator between parts only", func() {
		Expect(sqlb.Join([]sqlb.SQL{"a", "b", "c"}, ", ")).To(BeEquivalentTo("a, b, c"))
		Expect(sqlb.Join(nil, ", ")).To(BeEquivalentTo(""))
	})
})

var _ = Describe("Placeholders", func() {
	DescribeTable("renders n question marks",
		func(n int, expected string) { Expect(sqlb.Placeholders(n)).To(BeEquivalentTo(expected)) },
		Entry("none", 0, ""),
		Entry("one", 1, "?"),
		Entry("three", 3, "?,?,?"),
	)
})

var _ = Describe("Split", func() {
	DescribeTable("cuts outside parentheses only",
		func(s string, sep rune, expected []sqlb.SQL) {
			Expect(sqlb.Split(sqlb.SQL(s), sep)).To(Equal(expected))
		},
		Entry("commas", "a, b ,c", ',', []sqlb.SQL{"a", "b", "c"}),
		Entry("nested commas stay", "coalesce(a, b), c", ',', []sqlb.SQL{"coalesce(a, b)", "c"}),
		Entry("spaces", "(x collate nocase) desc", ' ', []sqlb.SQL{"(x collate nocase)", "desc"}),
		Entry("empty pieces dropped", ",a,,b,", ',', []sqlb.SQL{"a", "b"}),
		Entry("empty", "", ',', []sqlb.SQL(nil)),
	)
})

var _ = Describe("NumberPlaceholders", func() {
	It("numbers each placeholder in order", func() {
		Expect(sqlb.NumberPlaceholders("a = ? AND b IN (?,?)", "{:p%d}")).To(BeEquivalentTo("a = {:p0} AND b IN ({:p1},{:p2})"))
	})
})

var _ = Describe("ToLower", func() {
	It("lower-cases the text", func() {
		Expect(sqlb.ToLower("ORDER_Title")).To(BeEquivalentTo("order_title"))
	})
})

var _ = Describe("ReplaceAllRegexp", func() {
	It("expands the template with the match's groups", func() {
		re := regexp.MustCompile(`order_([a-z_]+)`)
		Expect(sqlb.ReplaceAllRegexp(re, "order_title, x", "(t.order_$1 collate nocase)")).
			To(BeEquivalentTo("(t.order_title collate nocase), x"))
	})
})

var _ = Describe("Int", func() {
	It("renders a number literal", func() {
		Expect(sqlb.Int(-42)).To(BeEquivalentTo("-42"))
	})
})

var _ = Describe("Float", func() {
	It("renders a number literal with the given decimals", func() {
		Expect(sqlb.Float(10, 1)).To(BeEquivalentTo("10.0"))
		Expect(sqlb.Float(2.25, 1)).To(BeEquivalentTo("2.2"))
	})
})

var _ = Describe("List", func() {
	It("binds each value as its own placeholder", func() {
		sql, args := render(sqlb.Expr("id IN (?)", sqlb.List([]string{"a", "b", "c"})))
		Expect(sql).To(Equal("id IN (?,?,?)"))
		Expect(args).To(Equal([]any{"a", "b", "c"}))
	})
})

var _ = Describe("ReplaceAll", func() {
	It("replaces every occurrence", func() {
		Expect(sqlb.ReplaceAll("value = ? OR value > ?", "value", "artist.name")).
			To(BeEquivalentTo("artist.name = ? OR artist.name > ?"))
	})
})

var _ = Describe("JSONPath", func() {
	It("renders a quoted path", func() {
		Expect(sqlb.JSONPath("artist", "m")).To(BeEquivalentTo("'$.artist.m'"))
		Expect(sqlb.JSONPath()).To(BeEquivalentTo("'$'"))
		Expect(sqlb.JSONPath("genre", "[0]", "value")).To(BeEquivalentTo("'$.genre[0].value'"))
		Expect(sqlb.JSONPath("custom-tag", "my tag")).To(BeEquivalentTo("'$.custom-tag.my tag'"))
	})
	DescribeTable("rejects keys that could leave the literal",
		func(key string) {
			_, err := sqlb.JSONPath("tags", key)
			Expect(err).To(HaveOccurred())
		},
		Entry("quote", "x')--"),
		Entry("double quote", `a"b`),
		Entry("backslash", `a\b`),
		Entry("closing bracket", "a]"),
		Entry("newline", "a\nb"),
		Entry("dot", "a.b"),
		Entry("bad index", "[0"),
		Entry("empty", ""),
	)
})

var _ = Describe("Ident", func() {
	DescribeTable("accepts identifiers",
		func(name string) {
			sql, err := sqlb.Ident(name)
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo(name))
		},
		Entry("plain", "album_id"),
		Entry("qualified", "media_file.id"),
		Entry("all columns", "album.*"),
		Entry("single letter", "a"),
		Entry("underscore and digits", "_a1.b_2"),
	)
	DescribeTable("rejects anything else",
		func(name string) {
			_, err := sqlb.Ident(name)
			Expect(err).To(HaveOccurred())
		},
		Entry("empty", ""),
		Entry("quote", "id' OR '1'='1"),
		Entry("space", "id desc"),
		Entry("comment", "id--"),
		Entry("leading digit", "1id"),
		Entry("two dots", "a.b.c"),
		Entry("paren", "count(id)"),
		Entry("trailing dot", "a."),
		Entry("leading dot", ".a"),
		Entry("bare star", "*"),
		Entry("star after name", "a.b*"),
		Entry("star as table", "*.a"),
		Entry("empty segment", "a..b"),
		Entry("column leading digit", "a.1b"),
		Entry("trailing newline", "a\n"),
		Entry("non-ASCII letter", "ál"),
	)
})

var _ = Describe("Expr", func() {
	It("keeps the fragment and its arguments", func() {
		sql, args := render(sqlb.Expr("a = ? AND b = ?", 1, "x"))
		Expect(sql).To(Equal("a = ? AND b = ?"))
		Expect(args).To(Equal([]any{1, "x"}))
	})

	It("renders a Sqlizer argument in place of its placeholder", func() {
		sub := sqlb.Select("id").From("album").Where(sqlb.Eq{"name": "x"})
		sql, args := render(sqlb.Expr("id IN (?) AND n > ?", sub, 3))
		Expect(sql).To(Equal("id IN (SELECT id FROM album WHERE name = ?) AND n > ?"))
		Expect(args).To(Equal([]any{"x", 3}))
	})

	It("skips an escaped ?? while expanding", func() {
		sql, args := render(sqlb.Expr("a ?? b = ?", sqlb.Expr("c")))
		Expect(sql).To(Equal("a ?? b = c"))
		Expect(args).To(BeEmpty())
	})
})
