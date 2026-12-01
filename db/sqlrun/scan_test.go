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

var _ = Describe("ScanStruct", func() {
	var db *sql.DB
	BeforeEach(func() { db = openTestDB() })

	scanOne := func(query sqlb.SQL, dest any) error {
		rows, err := db.QueryContext(GinkgoT().Context(), string(query))
		Expect(err).ToNot(HaveOccurred())
		defer rows.Close()
		Expect(rows.Next()).To(BeTrue())
		return sqlrun.ScanStruct(rows, dest)
	}

	It("maps columns through embedded pointers, db tags and ColumnName, and calls PostScan", func() {
		var row scanRow
		_, err := db.ExecContext(GinkgoT().Context(), `CREATE TABLE r (id, name, title, other_col, created_at DATETIME, unknown);
			INSERT INTO r VALUES ('id1', 'n', 't', 7, '2024-01-02 03:04:05', 'x')`)
		Expect(err).ToNot(HaveOccurred())
		err = scanOne(`SELECT * FROM r`, &row)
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
		var row struct {
			ID      string
			Secret  string `db:"secret,writeonly"`
			Ignored string `db:"-"`
		}
		Expect(scanOne(`SELECT 'a' AS id, 's' AS secret, 'i' AS ignored, 'i' AS "-"`, &row)).To(Succeed())
		Expect(row.ID).To(Equal("a"))
		Expect(row.Secret).To(BeEmpty())
		Expect(row.Ignored).To(BeEmpty())
	})

	It("returns the PostScan error", func() {
		Expect(scanOne(`SELECT 'a' AS id`, &failingRow{})).To(MatchError("bad row"))
	})

	It("rejects a non-struct destination", func() {
		var s string
		Expect(scanOne(`SELECT 'a'`, &s)).ToNot(Succeed())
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
