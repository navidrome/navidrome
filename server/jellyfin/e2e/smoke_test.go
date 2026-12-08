package e2e

import (
	"github.com/navidrome/navidrome/server/jellyfin/dto"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Smoke test: proves the harness boots (DB, scan, snapshot, router, token auth) and the seeded
// library is queryable end-to-end. Broader per-endpoint coverage lives in the sibling files.
var _ = Describe("Smoke", func() {
	BeforeEach(func() { setupTestDB() })

	It("resolves a seeded album id round-trip (encoded in the URL)", func() {
		id := albumID("Abbey Road")
		var item dto.BaseItemDto
		parseInto(get("/Items/"+enc(id)), &item)
		Expect(item.Id).To(Equal(enc(id)))
		Expect(item.Name).To(Equal("Abbey Road"))
		Expect(item.Type).To(Equal("MusicAlbum"))
	})
})
