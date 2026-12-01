package sqlrun_test

import (
	"database/sql"
	"errors"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type ScanInner struct {
	ID    string
	Name  string
	Title string
}

type scanRow struct {
	*ScanInner
	Title     string
	Tagged    int `db:"other_col"`
	CreatedAt time.Time
	posted    bool
}

func (r *scanRow) PostScan() error {
	r.posted = true
	return nil
}

type failingRow struct{ ID string }

func (*failingRow) PostScan() error { return errors.New("bad row") }

func scanOne[T any](db *sql.DB, query sqlb.SQL) (T, error) {
	return sqlrun.One[T](GinkgoT().Context(), db, sqlb.Expr(query))
}

var _ = Describe("Row scanning", func() {
	var db *sql.DB
	BeforeEach(func() { db = openTestDB() })

	It("maps columns through embedded pointers, db tags and default column names, and calls PostScan", func() {
		_, err := db.ExecContext(GinkgoT().Context(), `CREATE TABLE r (id, name, title, other_col, created_at DATETIME, unknown);
			INSERT INTO r VALUES ('id1', 'n', 't', 7, '2024-01-02 03:04:05', 'x')`)
		Expect(err).ToNot(HaveOccurred())
		row, err := scanOne[scanRow](db, `SELECT * FROM r`)
		Expect(err).ToNot(HaveOccurred())
		Expect(row.ScanInner).ToNot(BeNil())
		Expect(row.ID).To(Equal("id1"))
		Expect(row.Name).To(Equal("n"))
		Expect(row.Title).To(Equal("t"))
		Expect(row.ScanInner.Title).To(BeEmpty(), "the shallower Title field wins the column")
		Expect(row.Tagged).To(Equal(7))
		Expect(row.CreatedAt).To(Equal(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)))
		Expect(row.posted).To(BeTrue())
	})

	It("does not fill writeonly or ignored fields", func() {
		type secretRow struct {
			ID      string
			Secret  string `db:"secret,writeonly"`
			Ignored string `db:"-"`
		}
		row, err := scanOne[secretRow](db, `SELECT 'a' AS id, 's' AS secret, 'i' AS ignored, 'i' AS "-"`)
		Expect(err).ToNot(HaveOccurred())
		Expect(row.ID).To(Equal("a"))
		Expect(row.Secret).To(BeEmpty())
		Expect(row.Ignored).To(BeEmpty())
	})

	It("returns the PostScan error", func() {
		_, err := scanOne[failingRow](db, `SELECT 'a' AS id`)
		Expect(err).To(MatchError("bad row"))
	})
})

var _ = DescribeTable("ColumnName",
	func(field, column string) { Expect(sqlrun.ColumnName(field)).To(Equal(column)) },
	Entry(nil, "ID", "id"),
	Entry(nil, "FirstName", "first_name"),
	Entry(nil, "MyID", "my_id"),
	Entry(nil, "MbzAlbumID", "mbz_album_id"),
	Entry(nil, "RGAlbumGain", "rgalbum_gain"),
)
