package sqlb_test

import (
	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("DeleteBuilder", func() {
	It("renders conditions", func() {
		sql, args := render(sqlb.Delete("t").Where(sqlb.Eq{"id": []int{1, 2}}).Where(sqlb.Expr("x < ?", 3)))
		Expect(sql).To(Equal("DELETE FROM t WHERE id IN (?,?) AND x < ?"))
		Expect(args).To(Equal([]any{1, 2, 3}))
	})

	It("deletes every row without conditions", func() {
		sql, _ := render(sqlb.Delete("t"))
		Expect(sql).To(Equal("DELETE FROM t"))
	})
})
