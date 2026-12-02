package sqlrun_test

import (
	"database/sql"

	_ "github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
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
		res, err := sqlrun.Exec(ctx, db, sqlb.Insert("item").Columns("id", "name", "size").
			Values("a", "first", 10).Values("b", "second", 20))
		Expect(err).ToNot(HaveOccurred())
		Expect(res.RowsAffected()).To(BeEquivalentTo(2))
	})

	Describe("One", func() {
		It("returns the first row", func() {
			it, err := sqlrun.One[item](GinkgoT().Context(), db, sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "b"}))
			Expect(err).ToNot(HaveOccurred())
			Expect(it).To(Equal(item{ID: "b", Name: "second", Size: 20, scanned: 1}))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			_, err := sqlrun.One[item](GinkgoT().Context(), db, sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("returns the render error without running the query", func() {
			_, err := sqlrun.One[item](GinkgoT().Context(), db, sqlb.Select())
			Expect(err).To(MatchError("select statements must have at least one result column"))
		})

		It("returns an error for a type that is not a struct", func() {
			_, err := sqlrun.One[string](GinkgoT().Context(), db, sqlb.Select("name").From("item"))
			Expect(err).To(MatchError(ContainSubstring("not a struct")))
		})
	})

	Describe("OneMap", func() {
		It("returns the first row by column name", func() {
			m, err := sqlrun.OneMap(GinkgoT().Context(), db, sqlb.Select("name", "size", "NULL AS missing").From("item").Where(sqlb.Eq{"id": "a"}))
			Expect(err).ToNot(HaveOccurred())
			Expect(m).To(Equal(sqlrun.NullStringMap{
				"name":    {String: "first", Valid: true},
				"size":    {String: "10", Valid: true},
				"missing": {},
			}))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			_, err := sqlrun.OneMap(GinkgoT().Context(), db, sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).To(MatchError(sql.ErrNoRows))
		})
	})

	Describe("Value", func() {
		It("returns the first column of the first row", func() {
			name, err := sqlrun.Value[string](GinkgoT().Context(), db, sqlb.Select("name", "size").From("item").OrderBy("id"))
			Expect(err).ToNot(HaveOccurred())
			Expect(name).To(Equal("first"))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			_, err := sqlrun.Value[string](GinkgoT().Context(), db, sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("scans a NULL into a nullable type", func() {
			v, err := sqlrun.Value[sql.NullInt32](GinkgoT().Context(), db, sqlb.Select("max(size)").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).ToNot(HaveOccurred())
			Expect(v.Valid).To(BeFalse())
		})
	})

	Describe("All", func() {
		It("returns every row, keeping the named slice type", func() {
			type items []item
			all, err := sqlrun.All[items](GinkgoT().Context(), db, sqlb.Select("*").From("item").OrderBy("id"))
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(Equal(items{
				{ID: "a", Name: "first", Size: 10, scanned: 1},
				{ID: "b", Name: "second", Size: 20, scanned: 1},
			}))
		})

		It("returns an empty, non-nil slice when nothing matches", func() {
			all, err := sqlrun.All[[]item](GinkgoT().Context(), db, sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).ToNot(HaveOccurred())
			Expect(all).ToNot(BeNil())
			Expect(all).To(BeEmpty())
		})
	})

	Describe("Column", func() {
		It("returns the first column of each row", func() {
			names, err := sqlrun.Column[string](GinkgoT().Context(), db, sqlb.Select("name", "size").From("item").OrderBy("id"))
			Expect(err).ToNot(HaveOccurred())
			Expect(names).To(Equal([]string{"first", "second"}))
		})

		It("returns an empty, non-nil slice when nothing matches", func() {
			names, err := sqlrun.Column[string](GinkgoT().Context(), db, sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}))
			Expect(err).ToNot(HaveOccurred())
			Expect(names).ToNot(BeNil())
			Expect(names).To(BeEmpty())
		})
	})

	Describe("Iter", func() {
		query := func() *sql.Rows {
			rows, err := sqlrun.Query(GinkgoT().Context(), db, sqlb.Select("*").From("item").OrderBy("id"))
			Expect(err).ToNot(HaveOccurred())
			return rows
		}

		It("yields each row as a scanned struct", func() {
			var items []item
			for it, err := range sqlrun.Iter[item](query()) {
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
			for range sqlrun.Iter[item](rows) {
				break
			}
			Expect(rows.Err()).To(Succeed())
			Expect(rows.Next()).To(BeFalse(), "rows must be closed")
		})
	})
})
