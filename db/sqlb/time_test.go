package sqlb_test

import (
	"context"
	"database/sql"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type timeRow struct {
	ID      string
	At      time.Time
	MaybeAt *time.Time
}

var _ = Describe("Time columns", func() {
	var ctx context.Context
	var db *sql.DB
	BeforeEach(func() {
		ctx = GinkgoT().Context()
		db = openTestDB()
		_, err := db.ExecContext(ctx, `CREATE TABLE times (id TEXT PRIMARY KEY, at INTEGER, maybe_at INTEGER)`)
		Expect(err).ToNot(HaveOccurred())
	})

	put := func(row timeRow) {
		GinkgoHelper()
		_, err := sqlb.Insert("times").Model(&row).Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
	}
	get := func(id string) timeRow {
		GinkgoHelper()
		row, err := sqlb.Select("*").From("times").Where(sqlb.Eq{"id": id}).One[timeRow](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		return row
	}

	It("stores times as UTC Unix milliseconds, and the zero time and a nil time as NULL", func() {
		at := time.Date(2024, 1, 2, 3, 4, 5, 678_900_000, time.FixedZone("X", -3*3600))
		put(timeRow{ID: "a", At: at, MaybeAt: &time.Time{}})
		put(timeRow{ID: "b"})

		stored, err := sqlb.Select("id", "at", "maybe_at").From("times").OrderBy("id").All[[]struct {
			ID      string
			At      sql.NullInt64
			MaybeAt sql.NullInt64
		}](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(stored[0].At).To(Equal(sql.NullInt64{Int64: 1704175445678, Valid: true}))
		Expect(stored[0].MaybeAt.Valid).To(BeFalse())
		Expect(stored[1].At.Valid).To(BeFalse())
		Expect(stored[1].MaybeAt.Valid).To(BeFalse())
	})

	It("reads back the same instant in the local zone, before 2001 too", func() {
		at := time.Date(1999, 12, 31, 23, 59, 59, 123_000_000, time.UTC)
		put(timeRow{ID: "a", At: at, MaybeAt: &at})

		row := get("a")
		Expect(row.At.Equal(at)).To(BeTrue(), "got %s", row.At)
		Expect(row.At.Location()).To(Equal(time.Local))
		Expect(row.MaybeAt).ToNot(BeNil())
		Expect(row.MaybeAt.Equal(at)).To(BeTrue(), "got %s", row.MaybeAt)
	})

	It("reads back NULL as the zero time, or as nil for a pointer", func() {
		put(timeRow{ID: "zero", MaybeAt: &time.Time{}})

		zero := get("zero")
		Expect(zero.At.IsZero()).To(BeTrue())
		Expect(zero.MaybeAt).To(BeNil())
	})

	It("keeps the Unix epoch distinct from the zero time, and orders the zero time first", func() {
		epoch := time.Unix(0, 0)
		before1970 := time.Date(1950, 1, 1, 0, 0, 0, 0, time.UTC)
		put(timeRow{ID: "epoch", At: epoch})
		put(timeRow{ID: "1950", At: before1970})
		put(timeRow{ID: "zero"})

		Expect(get("epoch").At.IsZero()).To(BeFalse())
		Expect(get("epoch").At.Equal(epoch)).To(BeTrue())
		ids, err := sqlb.Select("id").From("times").OrderBy("at").Column[string](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(Equal([]string{"zero", "1950", "epoch"}))
	})

	DescribeTable("compares with the zero time as if empty times held it",
		func(cond sqlb.Sqlizer, want []string) {
			epoch := time.Unix(0, 0)
			put(timeRow{ID: "epoch", At: epoch, MaybeAt: &epoch})
			put(timeRow{ID: "zero", MaybeAt: &time.Time{}})

			ids, err := sqlb.Select("id").From("times").Where(cond).OrderBy("id").Column[string](ctx, db)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(Equal(want))
		},
		Entry("Eq", sqlb.Eq{"at": time.Time{}}, []string{"zero"}),
		Entry("NotEq", sqlb.NotEq{"at": time.Time{}}, []string{"epoch"}),
		Entry("Eq with a pointer", sqlb.Eq{"maybe_at": &time.Time{}}, []string{"zero"}),
		Entry("NotEq with a pointer", sqlb.NotEq{"maybe_at": &time.Time{}}, []string{"epoch"}),
		Entry("Gt", sqlb.Gt{"at": time.Time{}}, []string{"epoch"}),
		Entry("Gt with a pointer", sqlb.Gt{"maybe_at": &time.Time{}}, []string{"epoch"}),
		Entry("GtOrEq", sqlb.GtOrEq{"at": time.Time{}}, []string{"epoch", "zero"}),
		Entry("LtOrEq", sqlb.LtOrEq{"at": time.Time{}}, []string{"zero"}),
	)

	It("lets SQLite run a LEFT JOIN filtered by a set time as an inner join", func() {
		_, err := db.ExecContext(ctx, `CREATE TABLE plays (owner TEXT, times_id TEXT, at INTEGER, PRIMARY KEY (owner, times_id))`)
		Expect(err).ToNot(HaveOccurred())
		query, args, err := sqlb.Select("times.id").From("times").
			LeftJoin("plays ON plays.times_id = times.id AND plays.owner = 'u'").
			Where(sqlb.Eq{"times.maybe_at": 1}).
			Where(sqlb.Gt{"plays.at": time.Time{}}).ToSQL()
		Expect(err).ToNot(HaveOccurred())

		rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+string(query), args...)
		Expect(err).ToNot(HaveOccurred())
		defer rows.Close()
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			Expect(rows.Scan(&id, &parent, &unused, &detail)).To(Succeed())
			plan = append(plan, detail)
		}
		Expect(rows.Err()).To(Succeed())
		Expect(plan).ToNot(ContainElement(HavePrefix("SCAN times")), "plan: %v", plan)
	})

	It("reads an aggregate of a time column, as a struct field and as a value", func() {
		older := time.Date(1990, 5, 6, 7, 8, 9, 0, time.UTC)
		newer := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
		put(timeRow{ID: "a", At: older})
		put(timeRow{ID: "b", At: newer})

		row, err := sqlb.Select("max(at) AS last_at").From("times").One[struct{ LastAt time.Time }](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(row.LastAt.Equal(newer)).To(BeTrue(), "got %s", row.LastAt)

		first, err := sqlb.Select("min(at)").From("times").Value[time.Time](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(first.Equal(older)).To(BeTrue(), "got %s", first)
	})

	It("orders and compares times by instant, whatever zone wrote them", func() {
		base := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
		// Later instants written in zones further west, so their local clock reads earlier.
		put(timeRow{ID: "1", At: base.In(time.FixedZone("E", 9*3600))})
		put(timeRow{ID: "2", At: base.Add(time.Hour).In(time.FixedZone("W", -5*3600))})
		put(timeRow{ID: "3", At: base.Add(2 * time.Hour).In(time.FixedZone("W2", -10*3600))})

		ids, err := sqlb.Select("id").From("times").Where(sqlb.Gt{"at": base.In(time.FixedZone("W3", -11*3600))}).
			OrderBy("at").Column[string](ctx, db)
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(Equal([]string{"2", "3"}))
	})

	It("fails loudly on a value that is not stored as milliseconds", func() {
		_, err := db.ExecContext(ctx, `INSERT INTO times (id, at) VALUES ('t', '2024-01-02 03:04:05')`)
		Expect(err).ToNot(HaveOccurred())
		_, err = sqlb.Select("*").From("times").One[timeRow](ctx, db)
		Expect(err).To(MatchError(ContainSubstring("cannot read string")))
	})
})
