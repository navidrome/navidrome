package sqlb_test

import (
	"database/sql"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Conditions", func() {
	DescribeTable("render to SQL and arguments",
		func(cond sqlb.Sqlizer, expectedSQL string, expectedArgs []any) {
			sql, args := render(cond)
			Expect(sql).To(Equal(expectedSQL))
			if len(expectedArgs) == 0 {
				Expect(args).To(BeEmpty())
			} else {
				Expect(args).To(Equal(expectedArgs))
			}
		},
		Entry("Eq, keys in order", sqlb.Eq{"b": 2, "a": 1}, "a = ? AND b = ?", []any{1, 2}),
		Entry("Eq nil", sqlb.Eq{"a": nil}, "a IS NULL", nil),
		Entry("Eq nil pointer", sqlb.Eq{"a": (*string)(nil)}, "a IS NULL", nil),
		Entry("Eq pointer", sqlb.Eq{"a": new(7)}, "a = ?", []any{7}),
		Entry("Eq slice", sqlb.Eq{"a": []string{"x", "y"}}, "a IN (?,?)", []any{"x", "y"}),
		Entry("Eq empty slice", sqlb.Eq{"a": []int{}}, "(1=0)", nil),
		Entry("Eq empty", sqlb.Eq{}, "(1=1)", nil),
		Entry("Eq bytes are one value", sqlb.Eq{"a": []byte("x")}, "a = ?", []any{[]byte("x")}),
		Entry("Eq driver.Valuer", sqlb.Eq{"a": sql.NullString{}}, "a IS NULL", nil),
		Entry("NotEq", sqlb.NotEq{"a": 1, "b": nil}, "a <> ? AND b IS NOT NULL", []any{1}),
		Entry("NotEq slice", sqlb.NotEq{"a": []int{1}}, "a NOT IN (?)", []any{1}),
		Entry("NotEq empty slice", sqlb.NotEq{"a": []int{}}, "(1=1)", nil),
		Entry("Like", sqlb.Like{"b": "%x", "a": "y%"}, "a LIKE ? AND b LIKE ?", []any{"y%", "%x"}),
		Entry("NotLike", sqlb.NotLike{"a": "%x"}, "a NOT LIKE ?", []any{"%x"}),
		Entry("Lt", sqlb.Lt{"a": 1}, "a < ?", []any{1}),
		Entry("LtOrEq", sqlb.LtOrEq{"a": 1}, "a <= ?", []any{1}),
		Entry("Gt", sqlb.Gt{"a": 1}, "a > ?", []any{1}),
		Entry("GtOrEq", sqlb.GtOrEq{"a": 1}, "a >= ?", []any{1}),
		Entry("And", sqlb.And{sqlb.Eq{"a": 1}, sqlb.Expr("b > ?", 2)}, "(a = ? AND b > ?)", []any{1, 2}),
		Entry("Or", sqlb.Or{sqlb.Eq{"a": 1}, sqlb.Eq{"b": 2}}, "(a = ? OR b = ?)", []any{1, 2}),
		Entry("And empty", sqlb.And{}, "(1=1)", nil),
		Entry("Or empty", sqlb.Or{}, "(1=0)", nil),
		Entry("And skips empty parts", sqlb.And{sqlb.Expr(""), sqlb.Eq{"a": 1}}, "(a = ?)", []any{1}),
		Entry("nested", sqlb.And{sqlb.Or{sqlb.Eq{"a": 1}, sqlb.Eq{"b": 2}}, sqlb.Eq{"c": 3}}, "((a = ? OR b = ?) AND c = ?)", []any{1, 2, 3}),
	)

	DescribeTable("reject values a comparison cannot bind",
		func(cond sqlb.Sqlizer) {
			_, _, err := cond.ToSQL()
			Expect(err).To(HaveOccurred())
		},
		Entry("Like nil", sqlb.Like{"a": nil}),
		Entry("Like slice", sqlb.Like{"a": []string{"x"}}),
		Entry("Gt nil", sqlb.Gt{"a": nil}),
		Entry("Lt slice", sqlb.Lt{"a": []int{1}}),
	)
})
