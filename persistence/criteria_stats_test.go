package persistence

import (
	"context"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Criteria statistics", func() {
	It("counts and aggregates only the rows on the matching side of a date filter", func() {
		ctx := request.WithUser(GinkgoT().Context(), adminUser)
		repo := newSQLStore(testDB()).Album()
		stats := func(filter criteria.Expression) criteria.Stats {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": albumAbbeyRoad.ID}, filter}}
			result, err := repo.StatsByCriteria(ctx, c, []criteria.StatField{{Name: "year"}})
			Expect(err).NotTo(HaveOccurred())
			return result
		}
		after := stats(criteria.Gt{"dateadded": "2000-01-01"})
		Expect(after.Count).To(Equal(1))
		Expect(after.Fields["year"]).To(Equal(criteria.FieldStats{Min: "1969", Max: "1969", Sum: 1969}))
		before := stats(criteria.Lt{"dateadded": "2000-01-01"})
		Expect(before.Count).To(BeZero())
		Expect(before.Fields).To(HaveKeyWithValue("year", criteria.FieldStats{}))
	})

	It("aggregates every album when there is no filter", func() {
		ctx := request.WithUser(GinkgoT().Context(), adminUser)
		repo := newSQLStore(testDB()).Album()
		visible, err := repo.CountAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.missing": false}})
		Expect(err).NotTo(HaveOccurred())
		stats, err := repo.StatsByCriteria(ctx, criteria.Criteria{}, []criteria.StatField{{Name: "duration"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(stats.Count).To(Equal(int(visible)))
	})

	DescribeTable("reads the library statistics from an index, not from the full tracks", func(userCtx func() context.Context) {
		ctx, spy := userCtx(), analyzedSpy()
		fields := slice.Map(statsFields, func(name string) criteria.StatField { return criteria.StatField{Name: name} })
		_, err := newSQLStore(spy).MediaFile().StatsByCriteria(ctx, criteria.Criteria{}, fields)
		Expect(err).ToNot(HaveOccurred())
		Expect(trackSteps(spy)).To(HaveExactElements("SCAN media_file USING COVERING INDEX media_file_stats"))
	},
		Entry("for an admin", asAdmin),
		Entry("for a user of one library", asRestricted),
	)
})
