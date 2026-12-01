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
		It("scans the first row", func() {
			var it item
			err := sqlrun.One(GinkgoT().Context(), db, sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "b"}), &it)
			Expect(err).ToNot(HaveOccurred())
			Expect(it).To(Equal(item{ID: "b", Name: "second", Size: 20, scanned: 1}))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			var it item
			err := sqlrun.One(GinkgoT().Context(), db, sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "z"}), &it)
			Expect(err).To(MatchError(sql.ErrNoRows))
		})

		It("returns the render error without running the query", func() {
			var it item
			Expect(sqlrun.One(GinkgoT().Context(), db, sqlb.Select("*"), &it)).ToNot(Succeed())
		})
	})

	Describe("All", func() {
		It("scans every row into a slice of structs", func() {
			var items []item
			err := sqlrun.All(GinkgoT().Context(), db, sqlb.Select("*").From("item").OrderBy("id"), &items)
			Expect(err).ToNot(HaveOccurred())
			Expect(items).To(Equal([]item{
				{ID: "a", Name: "first", Size: 10, scanned: 1},
				{ID: "b", Name: "second", Size: 20, scanned: 1},
			}))
		})

		It("scans into a slice of pointers", func() {
			var items []*item
			err := sqlrun.All(GinkgoT().Context(), db, sqlb.Select("id").From("item").OrderBy("id"), &items)
			Expect(err).ToNot(HaveOccurred())
			Expect(items).To(HaveLen(2))
			Expect(items[1].ID).To(Equal("b"))
			Expect(items[1].scanned).To(Equal(1))
		})

		It("leaves an empty, non-nil slice when nothing matches", func() {
			var items []item
			err := sqlrun.All(GinkgoT().Context(), db, sqlb.Select("*").From("item").Where(sqlb.Eq{"id": "z"}), &items)
			Expect(err).ToNot(HaveOccurred())
			Expect(items).ToNot(BeNil())
			Expect(items).To(BeEmpty())
		})

		It("rejects a destination that is not a slice of structs", func() {
			var names []string
			Expect(sqlrun.All(GinkgoT().Context(), db, sqlb.Select("name").From("item"), &names)).ToNot(Succeed())
		})
	})

	Describe("Column", func() {
		It("scans the first column of each row", func() {
			var names []string
			err := sqlrun.Column(GinkgoT().Context(), db, sqlb.Select("name", "size").From("item").OrderBy("id"), &names)
			Expect(err).ToNot(HaveOccurred())
			Expect(names).To(Equal([]string{"first", "second"}))
		})
	})
	Describe("Row", func() {
		It("scans the first row into the given values", func() {
			var name string
			var size int
			err := sqlrun.Row(GinkgoT().Context(), db, sqlb.Select("name", "size").From("item").OrderBy("id desc"), &name, &size)
			Expect(err).ToNot(HaveOccurred())
			Expect(name).To(Equal("second"))
			Expect(size).To(Equal(20))
		})

		It("returns sql.ErrNoRows when nothing matches", func() {
			var name string
			err := sqlrun.Row(GinkgoT().Context(), db, sqlb.Select("name").From("item").Where(sqlb.Eq{"id": "z"}), &name)
			Expect(err).To(MatchError(sql.ErrNoRows))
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
