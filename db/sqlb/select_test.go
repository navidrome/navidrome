package sqlb_test

import (
	"errors"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type failing struct{}

func (failing) ToSQL() (sqlb.SQL, []any, error) { return "", nil, errors.New("boom") }

var _ = Describe("SelectBuilder", func() {
	It("renders every clause in order", func() {
		sql, args := render(sqlb.Select("a.id", "count(*)").
			From("album a").
			Join("artist r ON r.id = a.artist_id AND r.x = ?", 1).
			LeftJoin("annotation n ON n.item_id = a.id AND n.user_id = ?", "u1").
			Where(sqlb.Eq{"a.name": "x"}).
			Where(sqlb.Expr("a.year > ?", 2000)).
			GroupBy("a.id", "a.name").
			Having(sqlb.Gt{"count(*)": 2}).
			Having(sqlb.Lt{"count(*)": 10}).
			OrderBy("a.name", "a.id desc").
			Limit(10).
			Offset(20))
		Expect(sql).To(Equal("SELECT a.id, count(*) FROM album a " +
			"JOIN artist r ON r.id = a.artist_id AND r.x = ? " +
			"LEFT JOIN annotation n ON n.item_id = a.id AND n.user_id = ? " +
			"WHERE a.name = ? AND a.year > ? GROUP BY a.id, a.name " +
			"HAVING count(*) > ? AND count(*) < ? ORDER BY a.name, a.id desc " +
			"LIMIT 10 OFFSET 20"))
		Expect(args).To(Equal([]any{1, "u1", "x", 2000, 2, 10}))
	})

	It("binds common table expressions in order before parameters in the main query", func() {
		albums := sqlb.Select("id").From("album").Where(sqlb.Eq{"library_id": 2})
		sql, args := render(sqlb.Select("id").From("visible").
			With("albums AS (?)", albums).
			With("visible AS (SELECT id FROM albums WHERE id <> ?)", "hidden").
			Where(sqlb.Eq{"id": "a"}))
		Expect(sql).To(Equal("WITH albums AS (SELECT id FROM album WHERE library_id = ?), " +
			"visible AS (SELECT id FROM albums WHERE id <> ?) SELECT id FROM visible WHERE id = ?"))
		Expect(args).To(Equal([]any{2, "hidden", "a"}))
	})

	It("never changes a builder it was derived from", func() {
		base := sqlb.Select("id").From("album").Where(sqlb.Eq{"a": 1}).Where(sqlb.Eq{"b": 2}).Where(sqlb.Eq{"c": 3})
		withD := base.Where(sqlb.Eq{"d": 4})
		withE := base.Where(sqlb.Eq{"e": 5})

		sql, _ := render(base)
		Expect(sql).To(Equal("SELECT id FROM album WHERE a = ? AND b = ? AND c = ?"))
		sql, _ = render(withD)
		Expect(sql).To(Equal("SELECT id FROM album WHERE a = ? AND b = ? AND c = ? AND d = ?"))
		sql, _ = render(withE)
		Expect(sql).To(Equal("SELECT id FROM album WHERE a = ? AND b = ? AND c = ? AND e = ?"))
	})

	It("ignores a nil condition", func() {
		var cond sqlb.Sqlizer
		sql, _ := render(sqlb.Select("id").From("t").Where(cond))
		Expect(sql).To(Equal("SELECT id FROM t"))
	})

	It("writes an unlimited LIMIT for an offset alone, which SQLite rejects", func() {
		sql, _ := render(sqlb.Select("a").From("t").Offset(20))
		Expect(sql).To(BeEquivalentTo("SELECT a FROM t LIMIT -1 OFFSET 20"))
	})

	It("replaces columns, order, limit and offset when removed", func() {
		q := sqlb.Select("a", "b").From("t").OrderBy("a").Limit(1).Offset(2)
		sql, _ := render(q.RemoveColumns().Columns("count(*)").RemoveOrderBy().RemoveLimit().RemoveOffset())
		Expect(sql).To(Equal("SELECT count(*) FROM t"))
	})

	It("adds a column with arguments", func() {
		sql, args := render(sqlb.Select("id").ColumnExpr("? AS p", 5).From("t"))
		Expect(sql).To(Equal("SELECT id, ? AS p FROM t"))
		Expect(args).To(Equal([]any{5}))
	})

	It("orders by a term with arguments", func() {
		sql, args := render(sqlb.Select("id").From("t").OrderBy("a").OrderByClause("f(?, id) desc", "k"))
		Expect(sql).To(Equal("SELECT id FROM t ORDER BY a, f(?, id) desc"))
		Expect(args).To(Equal([]any{"k"}))
	})

	It("needs a result column", func() {
		_, _, err := sqlb.Select().From("t").ToSQL()
		Expect(err).To(HaveOccurred())
	})

	It("returns a condition's error", func() {
		_, _, err := sqlb.Select("id").From("t").Where(failing{}).ToSQL()
		Expect(err).To(MatchError("boom"))
	})
})
