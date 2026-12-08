package e2e

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// The image endpoint is public and resolves artwork under an elevated (admin) context. The suite
// wires a spyArtwork that captures the resolved ArtworkID and the context, so these tests assert
// resolution and elevation without needing real image processing.
var _ = Describe("Item images", func() {
	BeforeEach(func() { setupTestDB() })

	It("resolves an album's Primary image", func() {
		id := albumID("Abbey Road")
		w := get("/Items/" + enc(id) + "/Images/Primary")
		Expect(w.Code).To(Equal(http.StatusOK))
		Expect(w.Body.String()).To(Equal("IMG"))
		Expect(artworkSpy.lastID).To(ContainSubstring(id))
	})

	It("resolves an artist's Primary image", func() {
		id := artistID("Miles Davis")
		Expect(get("/Items/" + enc(id) + "/Images/Primary").Code).To(Equal(http.StatusOK))
		Expect(artworkSpy.lastID).To(ContainSubstring(id))
	})

	It("answers HEAD without authentication", func() {
		Expect(rawReq("HEAD", "/Items/"+enc(albumID("Abbey Road"))+"/Images/Primary", "").Code).To(Equal(http.StatusOK))
	})

	// Covers are served regardless of playlist visibility — see getItemImage for the rationale.
	It("resolves a private playlist's cover for an unauthenticated caller", func() {
		plID := createPlaylist("Secret Mix", nil) // owned by admin, private
		w := rawReq("GET", "/Items/"+enc(plID)+"/Images/Primary", "")
		Expect(w.Code).To(Equal(http.StatusOK))
		Expect(artworkSpy.lastID).To(ContainSubstring(plID))
	})
})
