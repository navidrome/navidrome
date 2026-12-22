package deezer

import (
	"encoding/json"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Responses", func() {
	Describe("Related Artists", func() {
		It("parses the related artists response correctly", func() {
			var resp RelatedArtists
			body, err := os.ReadFile("tests/fixtures/deezer.artist.related.json")
			Expect(err).ToNot(HaveOccurred())
			err = json.Unmarshal(body, &resp)
			Expect(err).ToNot(HaveOccurred())

			Expect(resp.Data).To(HaveLen(20))
			justice := resp.Data[0]
			Expect(justice.Name).To(Equal("Justice"))
			Expect(justice.ID).To(Equal(6404))
		})
	})
})
