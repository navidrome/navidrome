package sqlb_test

import (
	"database/sql/driver"
	"errors"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type valuedInner struct {
	ID        string
	AlbumID   string `db:"album_id"`
	Computed  int    `db:",readonly"`
	Secret    string `db:"secret,omitempty,writeonly"`
	Ignored   string `db:"-"`
	UpdatedAt *time.Time
}

type upper string

func (u upper) Value() (driver.Value, error) { return "UP:" + string(u), nil }

type valuedRow struct {
	*valuedInner
	Name   upper
	Extras string `db:",readonly"`
}

func (r *valuedRow) PostValues(values map[sqlb.SQL]any) error {
	values["extras"] = "post:" + r.Extras
	return nil
}

type failingValues struct{ ID string }

func (failingValues) PostValues(map[sqlb.SQL]any) error { return errors.New("bad values") }

var _ = Describe("Values", func() {
	now := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

	It("maps written fields by tag or default column name, then calls PostValues", func() {
		row := &valuedRow{
			valuedInner: &valuedInner{ID: "1", AlbumID: "a", Computed: 9, Secret: "s", Ignored: "x", UpdatedAt: &now},
			Name:        "n",
			Extras:      "e",
		}
		values, err := sqlb.ColumnValues(row)
		Expect(err).ToNot(HaveOccurred())
		Expect(values).To(Equal(map[sqlb.SQL]any{
			"id":         "1",
			"album_id":   "a",
			"secret":     "s",
			"updated_at": now,
			"name":       "UP:n",
			"extras":     "post:e",
		}))
	})

	It("leaves out empty omitempty fields and fields behind a nil embedded pointer", func() {
		values, err := sqlb.ColumnValues(&valuedRow{Name: "n"})
		Expect(err).ToNot(HaveOccurred())
		Expect(values).To(Equal(map[sqlb.SQL]any{"name": "UP:n", "extras": "post:"}))
	})

	It("leaves out an omitempty field holding its zero value", func() {
		values, err := sqlb.ColumnValues(&valuedRow{valuedInner: &valuedInner{ID: "1"}})
		Expect(err).ToNot(HaveOccurred())
		Expect(values).ToNot(HaveKey(sqlb.SQL("secret")))
		Expect(values).To(HaveKeyWithValue(sqlb.SQL("id"), "1"))
	})

	It("writes a named struct field as one column", func() {
		type rules struct{ Limit int }
		values, err := sqlb.ColumnValues(&struct {
			Rules rules `db:"rules"`
		}{Rules: rules{Limit: 5}})
		Expect(err).ToNot(HaveOccurred())
		Expect(values).To(Equal(map[sqlb.SQL]any{"rules": rules{Limit: 5}}))
	})

	It("returns the PostValues error", func() {
		_, err := sqlb.ColumnValues(&failingValues{ID: "1"})
		Expect(err).To(MatchError("bad values"))
	})

	It("rejects a value that is not a struct", func() {
		s := "x"
		_, err := sqlb.ColumnValues(&s)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("ColumnOf", func() {
	DescribeTable("resolves a column or a Go field name to the written column",
		func(name string, want sqlb.SQL, found bool) {
			col, ok := sqlb.ColumnOf[valuedRow](name)
			Expect(ok).To(Equal(found))
			Expect(col).To(Equal(want))
		},
		Entry("column", "album_id", sqlb.SQL("album_id"), true),
		Entry("Go field name", "AlbumID", sqlb.SQL("album_id"), true),
		Entry("JSON-style key", "albumId", sqlb.SQL("album_id"), true),
		Entry("readonly field", "Computed", sqlb.SQL(""), false),
		Entry("ignored field", "Ignored", sqlb.SQL(""), false),
		Entry("unknown name", "nope", sqlb.SQL(""), false),
	)
})

var _ = Describe("Columns", func() {
	It("lists only the columns that are both read and written", func() {
		Expect(sqlb.ColumnsOf[valuedRow]()).To(ConsistOf(
			sqlb.SQL("id"), sqlb.SQL("album_id"), sqlb.SQL("updated_at"), sqlb.SQL("name"),
		))
	})
})
