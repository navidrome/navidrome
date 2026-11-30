package sqlb_test

import (
	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("UpdateBuilder", func() {
	It("renders sets, conditions and a suffix", func() {
		sql, args := render(sqlb.Update("t").
			Set("a", 1).
			SetMap(map[sqlb.SQL]any{"c": 3, "b": sqlb.Expr("b + ?", 2)}).
			Set("d", sqlb.Select("max(x)").From("u").Where(sqlb.Eq{"y": 4})).
			Where(sqlb.Eq{"id": "i"}).
			Suffix("RETURNING id"))
		Expect(sql).To(Equal("UPDATE t SET a = ?, b = b + ?, c = ?, d = (SELECT max(x) FROM u WHERE y = ?) WHERE id = ? RETURNING id"))
		Expect(args).To(Equal([]any{1, 2, 3, 4, "i"}))
	})

	It("needs a Set clause", func() {
		_, _, err := sqlb.Update("t").Where(sqlb.Eq{"id": 1}).ToSQL()
		Expect(err).To(HaveOccurred())
	})
})
