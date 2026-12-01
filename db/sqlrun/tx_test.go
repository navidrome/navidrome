package sqlrun_test

import (
	"database/sql"
	"errors"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("InTx", func() {
	var db *sql.DB
	BeforeEach(func() { db = openTestDB() })

	insert := func(tx sqlrun.Runner, id string) error {
		_, err := sqlrun.Exec(GinkgoT().Context(), tx, sqlb.Insert("item").Columns("id").Values(id))
		return err
	}
	count := func() int64 {
		n, err := sqlrun.Value[int64](GinkgoT().Context(), db, sqlb.Select("count(*)").From("item"))
		Expect(err).ToNot(HaveOccurred())
		return n
	}

	It("commits when f succeeds", func() {
		Expect(sqlrun.InTx(GinkgoT().Context(), db, func(tx sqlrun.Runner) error { return insert(tx, "a") })).To(Succeed())
		Expect(count()).To(BeEquivalentTo(1))
	})

	It("rolls back when f fails", func() {
		err := sqlrun.InTx(GinkgoT().Context(), db, func(tx sqlrun.Runner) error {
			Expect(insert(tx, "a")).To(Succeed())
			return errors.New("boom")
		})
		Expect(err).To(MatchError("boom"))
		Expect(count()).To(BeZero())
	})

	It("joins a transaction it is given instead of committing it", func() {
		outer, err := db.BeginTx(GinkgoT().Context(), nil)
		Expect(err).ToNot(HaveOccurred())
		Expect(sqlrun.InTx(GinkgoT().Context(), outer, func(tx sqlrun.Runner) error {
			Expect(tx).To(BeIdenticalTo(outer))
			return insert(tx, "a")
		})).To(Succeed())
		Expect(outer.Rollback()).To(Succeed())
		Expect(count()).To(BeZero())
	})
})
