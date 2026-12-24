package persistence

import (
	"github.com/navidrome/navidrome/model/criteria"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Criteria positions", func() {
	It("counts the visible tracks at the edges of a deep page without reading the full tracks", func() {
		ctx := asAdmin()
		tx, err := testDB().BeginTx(ctx, nil)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(tx.Rollback)
		_, err = tx.ExecContext(ctx, `INSERT INTO media_file(id, library_id, year, missing)
			WITH n(i) AS (VALUES (1) UNION ALL SELECT i + 1 FROM n WHERE i < 510)
			SELECT 'deep-' || i || '-' || m.column1, 1, 1000 + i, m.column1 FROM n, (VALUES (0), (1)) AS m`)
		Expect(err).ToNot(HaveOccurred())

		spy := &querySpy{DBTX: tx}
		fields := []criteria.GroupField{{Name: "year", Granularity: "value", NullZero: true}}
		page, err := newSQLStore(spy).MediaFile().PositionsByCriteria(ctx, criteria.Criteria{Sort: "year", Limit: 2, Offset: 501}, fields)
		Expect(err).ToNot(HaveOccurred())
		Expect(page.Before).To(BeZero())
		Expect(page.After).To(BeZero())
		Expect(trackSteps(spy)).To(ContainElement(HavePrefix("SEARCH media_file USING COVERING INDEX media_file_year (year=?)")))
	})
})
