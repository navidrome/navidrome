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
})
