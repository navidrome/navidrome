package sqlb_test

import (
	"context"
	"database/sql"

	_ "github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func openTestDB() *sql.DB {
	GinkgoHelper()
	db, err := sql.Open("sqlite3", ":memory:")
	Expect(err).ToNot(HaveOccurred())
	db.SetMaxOpenConns(1)
	DeferCleanup(db.Close)
	_, err = db.ExecContext(GinkgoT().Context(), `CREATE TABLE item (id TEXT PRIMARY KEY, name TEXT, size INTEGER)`)
	Expect(err).ToNot(HaveOccurred())
	return db
}

type item struct {
	ID      string
	Name    string
	Size    int
	scanned int
}

func (i *item) PostScan() error {
	i.scanned++
	return nil
}

var _ = Describe("Runner functions", func() {
	var db *sql.DB
	BeforeEach(func() {
		ctx := GinkgoT().Context()
		db = openTestDB()
		res, err := sqlb.Insert("item").Columns("id", "name", "size").
			Values("a", "first", 10).Values("b", "second", 20).Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(res.RowsAffected()).To(BeEquivalentTo(2))
	})

	Describe("One", func() {
		It("returns the first row", func() {
			it, err := sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "b"}).One[item](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(it).To(Equal(item{ID: "b", Name: "second", Size: 20, scanned: 1}))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			_, err := sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "z"}).One[item](GinkgoT().Context(), db)
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("returns the render error without running the query", func() {
			_, err := sqlb.Select().One[item](GinkgoT().Context(), db)
			Expect(err).To(MatchError("select statements must have at least one result column"))
		})

		It("returns an error for a type that is not a struct", func() {
			_, err := sqlb.Select("name").From("item").One[string](GinkgoT().Context(), db)
			Expect(err).To(MatchError(ContainSubstring("not a struct")))
		})
	})

	Describe("OneMap", func() {
		It("returns the first row by column name", func() {
			m, err := sqlb.OneMapWith(GinkgoT().Context(), db, sqlb.Select("name", "size", "NULL AS missing").From("item").Where(sqlb.Eq{"id": "a"}))
			Expect(err).ToNot(HaveOccurred())
			Expect(m).To(Equal(sqlb.NullStringMap{
				"name":    {String: "first", Valid: true},
				"size":    {String: "10", Valid: true},
				"missing": {},
			}))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			_, err := sqlb.OneMapWith(GinkgoT().Context(), db, sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).To(MatchError(sql.ErrNoRows))
		})
	})

	Describe("Value", func() {
		It("returns the first column of the first row", func() {
			name, err := sqlb.Select("name", "size").From("item").OrderBy("id").Value[string](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(name).To(Equal("first"))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			_, err := sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}).Value[string](GinkgoT().Context(), db)
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("scans a NULL into a nullable type", func() {
			v, err := sqlb.Select("max(size)").From("item").Where(sqlb.Eq{"id": "z"}).Value[sql.NullInt32](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(v.Valid).To(BeFalse())
		})
	})

	Describe("All", func() {
		It("returns every row, keeping the named slice type", func() {
			type items []item
			all, err := sqlb.Select("*").From("item").OrderBy("id").All[items](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(Equal(items{
				{ID: "a", Name: "first", Size: 10, scanned: 1},
				{ID: "b", Name: "second", Size: 20, scanned: 1},
			}))
		})

		It("returns an empty, non-nil slice when nothing matches", func() {
			all, err := sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "z"}).All[[]item](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(all).ToNot(BeNil())
			Expect(all).To(BeEmpty())
		})
	})

	Describe("Column", func() {
		It("returns the first column of each row", func() {
			names, err := sqlb.Select("name", "size").From("item").OrderBy("id").Column[string](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(names).To(Equal([]string{"first", "second"}))
		})

		It("returns an empty, non-nil slice when nothing matches", func() {
			names, err := sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}).Column[string](GinkgoT().Context(), db)
			Expect(err).ToNot(HaveOccurred())
			Expect(names).ToNot(BeNil())
			Expect(names).To(BeEmpty())
		})
	})

	Describe("Iter", func() {
		query := func() *sql.Rows {
			rows, err := sqlb.QueryWith(GinkgoT().Context(), db, sqlb.Select("*").From("item").OrderBy("id"))
			Expect(err).ToNot(HaveOccurred())
			return rows
		}

		It("yields each row as a scanned struct", func() {
			var items []item
			for it, err := range sqlb.IterRows[item](query()) {
				Expect(err).ToNot(HaveOccurred())
				items = append(items, it)
			}
			Expect(items).To(Equal([]item{
				{ID: "a", Name: "first", Size: 10, scanned: 1},
				{ID: "b", Name: "second", Size: 20, scanned: 1},
			}))
		})

		It("closes the rows when the caller stops early", func() {
			rows := query()
			for range sqlb.IterRows[item](rows) {
				break
			}
			Expect(rows.Err()).To(Succeed())
			Expect(rows.Next()).To(BeFalse(), "rows must be closed")
		})
	})
})

var _ = Describe("Builder run methods", func() {
	var ctx context.Context
	var db *sql.DB
	BeforeEach(func() {
		ctx = GinkgoT().Context()
		db = openTestDB()
		_, err := sqlb.Insert("item").Columns("id", "name", "size").Values("a", "first", 10).Values("b", "second", 20).Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
	})
	names := func() []string {
		GinkgoHelper()
		all, err := sqlb.Select("name").From("item").OrderBy("id").Column[string](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		return all
	}

	It("SelectBuilder.Iter yields each row as a scanned struct", func() {
		seq, err := sqlb.Select("*").From("item").OrderBy("id").Iter[item](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		var got []item
		for it, err := range seq {
			Expect(err).ToNot(HaveOccurred())
			got = append(got, it)
		}
		Expect(got).To(Equal([]item{
			{ID: "a", Name: "first", Size: 10, scanned: 1},
			{ID: "b", Name: "second", Size: 20, scanned: 1},
		}))
	})

	It("SelectBuilder.Iter returns the render error", func() {
		_, err := sqlb.Select().Iter[item](ctx, db)
		Expect(err).To(MatchError("select statements must have at least one result column"))
	})

	It("UpdateBuilder.Exec updates the matching rows", func() {
		res, err := sqlb.Update("item").Set("name", "changed").Where(sqlb.Eq{"id": "b"}).Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(res.RowsAffected()).To(BeEquivalentTo(1))
		Expect(names()).To(Equal([]string{"first", "changed"}))
	})

	It("DeleteBuilder.Exec deletes the matching rows", func() {
		res, err := sqlb.Delete("item").Where(sqlb.Eq{"id": "a"}).Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(res.RowsAffected()).To(BeEquivalentTo(1))
		Expect(names()).To(Equal([]string{"second"}))
	})

	It("ExprBuilder.Exec runs the statement", func() {
		res, err := sqlb.Expr("INSERT INTO item (id, name) VALUES (?, ?)", "c", "third").Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(res.RowsAffected()).To(BeEquivalentTo(1))
		Expect(names()).To(Equal([]string{"first", "second", "third"}))
	})

	It("ExprBuilder.Value returns the first column of the first row", func() {
		size, err := sqlb.Expr("SELECT size FROM item WHERE id = ?", "b").Value[int](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(size).To(Equal(20))
	})

	It("ExprBuilder.All returns every row", func() {
		all, err := sqlb.Expr("SELECT * FROM item ORDER BY id DESC").All[[]item](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(all).To(Equal([]item{
			{ID: "b", Name: "second", Size: 20, scanned: 1},
			{ID: "a", Name: "first", Size: 10, scanned: 1},
		}))
	})

	It("ExprBuilder.Column returns the first column of each row", func() {
		sizes, err := sqlb.Expr("SELECT size, name FROM item ORDER BY id").Column[int](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(sizes).To(Equal([]int{10, 20}))
	})
})
