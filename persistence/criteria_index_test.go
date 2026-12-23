package persistence

import (
	"github.com/navidrome/navidrome/model/criteria"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Criteria index", func() {
	It("counts each title letter as a range of the title index", func() {
		spy := analyzedSpy()
		g := criteria.Grouping{Field: criteria.GroupField{Name: "title", Granularity: "letter"}, Mode: criteria.GroupIndex}
		collectCursor(newSQLStore(spy).MediaFile().GroupsByCriteria(asAdmin(), criteria.Criteria{Sort: "title"}, g))
		Expect(trackSteps(spy)).To(ContainElement(
			"SEARCH media_file USING COVERING INDEX media_file_visible_title (missing=? AND order_title>? AND order_title<?)"))
	})
})
