package persistence

import (
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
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
})
