package sqlrun_test

import (
	"database/sql/driver"
	"errors"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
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
		values, err := sqlrun.ColumnValues(row)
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
		values, err := sqlrun.ColumnValues(&valuedRow{Name: "n"})
		Expect(err).ToNot(HaveOccurred())
		Expect(values).To(Equal(map[sqlb.SQL]any{"name": "UP:n", "extras": "post:"}))
	})

	It("leaves out an omitempty field holding its zero value", func() {
		values, err := sqlrun.ColumnValues(&valuedRow{valuedInner: &valuedInner{ID: "1"}})
		Expect(err).ToNot(HaveOccurred())
		Expect(values).ToNot(HaveKey(sqlb.SQL("secret")))
		Expect(values).To(HaveKeyWithValue(sqlb.SQL("id"), "1"))
	})

	It("writes a named struct field as one column", func() {
		type rules struct{ Limit int }
		values, err := sqlrun.ColumnValues(&struct {
			Rules rules `db:"rules"`
		}{Rules: rules{Limit: 5}})
		Expect(err).ToNot(HaveOccurred())
		Expect(values).To(Equal(map[sqlb.SQL]any{"rules": rules{Limit: 5}}))
	})

	It("returns the PostValues error", func() {
		_, err := sqlrun.ColumnValues(&failingValues{ID: "1"})
		Expect(err).To(MatchError("bad values"))
	})

	It("rejects a value that is not a struct", func() {
		s := "x"
		_, err := sqlrun.ColumnValues(&s)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Columns", func() {
	It("lists only the columns that are both read and written", func() {
		Expect(sqlrun.Columns[valuedRow]()).To(ConsistOf(
			sqlb.SQL("id"), sqlb.SQL("album_id"), sqlb.SQL("updated_at"), sqlb.SQL("name"),
		))
	})
})

var _ = Describe("NoUpdateColumns", func() {
	It("lists the written columns tagged noupdate, including those of embedded structs", func() {
		type inner struct {
			BornAt time.Time `db:"born_at,noupdate"`
		}
		type row struct {
			valuedRow
			inner
			CreatedAt time.Time `db:"created_at,noupdate"`
			Locked    string    `db:"locked,readonly,noupdate"`
		}
		Expect(sqlrun.NoUpdateColumns[row]()).To(ConsistOf(sqlb.SQL("born_at"), sqlb.SQL("created_at")))
	})
})
