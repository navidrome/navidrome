package sqlb_test

import (
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type modelInner struct {
	BornAt time.Time `db:"born_at,noupdate"`
}

type modelRow struct {
	modelInner
	ID         string
	Name       string
	UpdatedAt  time.Time
	CreatedAt  time.Time `db:"created_at,noupdate"`
	OwnerName  string    `db:",readonly"`
	Hidden     string    `db:"hidden,omitempty"`
	DerivedSrc string    `db:"-"`
}

func (r *modelRow) PostValues(values map[sqlb.SQL]any) error {
	values["derived"] = "d:" + r.DerivedSrc
	return nil
}

var _ = Describe("Model", func() {
	t0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	var rec *modelRow
	BeforeEach(func() {
		rec = &modelRow{BornAt: t0, ID: "1", Name: "n", UpdatedAt: t1, CreatedAt: t0, DerivedSrc: "x"}
	})

	Describe("InsertBuilder", func() {
		It("inserts every written column, noupdate ones included", func() {
			sql, args := render(sqlb.Insert("t").Model(rec))
			Expect(sql).To(Equal("INSERT INTO t (born_at,created_at,derived,id,name,updated_at) VALUES (?,?,?,?,?,?)"))
			Expect(args).To(Equal([]any{t0, t0, "d:x", "1", "n", t1}))
		})

		It("adds, replaces and removes columns with Set and Remove", func() {
			sql, args := render(sqlb.Insert("t").Model(rec).Set("id", "2").Set("extra", 5).Remove("born_at", "derived"))
			Expect(sql).To(Equal("INSERT INTO t (created_at,extra,id,name,updated_at) VALUES (?,?,?,?,?)"))
			Expect(args).To(Equal([]any{t0, 5, "2", "n", t1}))
		})

		It("leaves the builder it came from unchanged", func() {
			base := sqlb.Insert("t").SetMap(map[sqlb.SQL]any{"a": 1})
			_ = base.Set("a", 2).Set("b", 3)
			_ = base.Remove("a")
			sql, args := render(base)
			Expect(sql).To(Equal("INSERT INTO t (a) VALUES (?)"))
			Expect(args).To(Equal([]any{1}))
		})

		It("updates every column but the target and the noupdate ones on conflict", func() {
			sql, _ := render(sqlb.Insert("t").Model(rec).OnConflictUpdate("id").Suffix("RETURNING id"))
			Expect(sql).To(HaveSuffix(" ON CONFLICT(id) DO UPDATE SET derived = excluded.derived, " +
				"name = excluded.name, updated_at = excluded.updated_at RETURNING id"))
		})

		It("keeps a noupdate column out of the conflict update when it is Set", func() {
			sql, _ := render(sqlb.Insert("t").Model(rec).Set("created_at", t1).OnConflictUpdate("id", "name"))
			Expect(sql).To(HaveSuffix(" ON CONFLICT(id,name) DO UPDATE SET derived = excluded.derived, updated_at = excluded.updated_at"))
		})

		It("returns the mapping error from ToSQL", func() {
			_, _, err := sqlb.Insert("t").Model(&failingValues{ID: "1"}).ToSQL()
			Expect(err).To(MatchError("bad values"))
		})

		It("rejects OnConflictUpdate without a target", func() {
			_, _, err := sqlb.Insert("t").Model(rec).OnConflictUpdate().ToSQL()
			Expect(err).To(MatchError(ContainSubstring("conflict target")))
		})

		It("rejects mixing Model with Values", func() {
			_, _, err := sqlb.Insert("t").Model(rec).Columns("a").Values(1).ToSQL()
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("UpdateBuilder", func() {
		It("sets every written column but the noupdate ones", func() {
			sql, args := render(sqlb.Update("t").Model(rec).Where(sqlb.Eq{"id": "1"}))
			Expect(sql).To(Equal("UPDATE t SET derived = ?, id = ?, name = ?, updated_at = ? WHERE id = ?"))
			Expect(args).To(Equal([]any{"d:x", "1", "n", t1, "1"}))
		})

		It("sets only the named columns, given as columns, Go field names or PostValues columns", func() {
			sql, args := render(sqlb.Update("t").Model(rec, "updatedAt", "NAME", "derived", "id"))
			Expect(sql).To(Equal("UPDATE t SET derived = ?, id = ?, name = ?, updated_at = ?"))
			Expect(args).To(Equal([]any{"d:x", "1", "n", t1}))
		})

		It("skips named columns that are noupdate, readonly or omitted as empty", func() {
			sql, _ := render(sqlb.Update("t").Model(rec, "name", "created_at", "BornAt", "ownerName", "owner_name", "hidden"))
			Expect(sql).To(Equal("UPDATE t SET name = ?"))
		})

		It("skips a name that is not a column or field", func() {
			sql, _ := render(sqlb.Update("t").Model(rec, "name", "nope"))
			Expect(sql).To(Equal("UPDATE t SET name = ?"))
		})

		It("replaces a Set of the same column in place and removes Sets", func() {
			sql, args := render(sqlb.Update("t").Model(rec, "id", "name").Set("id", "2").Set("x", 1).Remove("name"))
			Expect(sql).To(Equal("UPDATE t SET id = ?, x = ?"))
			Expect(args).To(Equal([]any{"2", 1}))
		})
	})
})

var _ = Describe("OnConflictUpdate", func() {
	It("keeps the existing row's noupdate columns and overwrites the others", func() {
		ctx := GinkgoT().Context()
		db := openTestDB()
		type sized struct {
			ID   string `db:"id"`
			Name string `db:"name,noupdate"`
			Size int    `db:"size"`
		}
		_, err := sqlb.Insert("item").Model(&sized{ID: "a", Name: "first", Size: 1}).Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		_, err = sqlb.Insert("item").Model(&sized{ID: "a", Name: "second", Size: 2}).OnConflictUpdate("id").Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		got, err := sqlb.Select("*").From("item").One[sized](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(Equal(sized{ID: "a", Name: "first", Size: 2}))
	})
})
