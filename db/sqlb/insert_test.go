package sqlb_test

import (
	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("InsertBuilder", func() {
	It("renders rows of values", func() {
		sql, args := render(sqlb.Insert("t").Columns("a", "b").Values(1, 2).Values(3, sqlb.Expr("now()")))
		Expect(sql).To(Equal("INSERT INTO t (a,b) VALUES (?,?),(?,now())"))
		Expect(args).To(Equal([]any{1, 2, 3}))
	})

	It("takes columns from SetMap in order", func() {
		sql, args := render(sqlb.Insert("t").SetMap(map[sqlb.SQL]any{"b": 2, "a": 1}))
		Expect(sql).To(Equal("INSERT INTO t (a,b) VALUES (?,?)"))
		Expect(args).To(Equal([]any{1, 2}))
	})

	It("inserts from a select, with a suffix", func() {
		sel := sqlb.Select("id").ColumnExpr(sqlb.Expr("?", "k")).From("album").Where(sqlb.Eq{"x": 1})
		sql, args := render(sqlb.Insert("q").Columns("id", "k").Select(sel).Suffix("ON CONFLICT DO NOTHING"))
		Expect(sql).To(Equal("INSERT INTO q (id,k) SELECT id, ? FROM album WHERE x = ? ON CONFLICT DO NOTHING"))
		Expect(args).To(Equal([]any{"k", 1}))
	})

	It("needs values or a select", func() {
		_, _, err := sqlb.Insert("t").Columns("a").ToSQL()
		Expect(err).To(HaveOccurred())
	})
})
