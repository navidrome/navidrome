package persistence

import (
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Criteria grouping", func() {
	It("counts both editions under their normalized album name before pagination", func() {
		ctx := request.WithUser(GinkgoT().Context(), adminUser)
		repo := newSQLStore(testDB()).Album()
		c := criteria.Criteria{Expression: criteria.Is{"id": []string{albumAbbeyRoad.ID, albumWithVersion.ID}}, Limit: 1, Offset: 1}
		g := criteria.Grouping{Fields: []criteria.GroupField{{Name: "album"}}, Mode: criteria.GroupCounts}
		rows := collectCursor(repo.GroupsByCriteria(ctx, c, g))
		Expect(rows).To(Equal([]criteria.GroupRow{{Key: "abbey road", Label: "Abbey Road", Count: 2}}))
	})

	It("counts and aggregates only the rows on the matching side of a date filter", func() {
		ctx := request.WithUser(GinkgoT().Context(), adminUser)
		repo := newSQLStore(testDB()).Album()
		stats := func(filter criteria.Expression) criteria.GroupRow {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": albumAbbeyRoad.ID}, filter}}
			g := criteria.Grouping{Fields: []criteria.GroupField{{Name: "year"}}, Mode: criteria.GroupStats}
			rows := collectCursor(repo.GroupsByCriteria(ctx, c, g))
			Expect(rows).To(HaveLen(1))
			return rows[0]
		}
		Expect(stats(criteria.Gt{"dateadded": "2000-01-01"})).To(Equal(criteria.GroupRow{
			Key: "year", Count: 1, Min: "1969", Max: "1969", Sum: 1969,
		}))
		Expect(stats(criteria.Lt{"dateadded": "2000-01-01"})).To(Equal(criteria.GroupRow{Key: "year"}))
	})
})
