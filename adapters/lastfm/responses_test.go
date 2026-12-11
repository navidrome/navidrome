package lastfm

import (
	"encoding/json"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("LastFM responses", func() {
	Describe("Artist", func() {
		It("parses the response correctly", func() {
			var resp Response
			body, _ := os.ReadFile("tests/fixtures/lastfm.artist.getinfo.json")
			err := json.Unmarshal(body, &resp)
			Expect(err).ToNot(HaveOccurred())

			Expect(resp.Artist.Name).To(Equal("U2"))
			Expect(resp.Artist.MBID).To(Equal("a3cb23fc-acd3-4ce0-8f36-1e5aa6a18432"))
			Expect(resp.Artist.URL).To(Equal("https://www.last.fm/music/U2"))
			Expect(resp.Artist.Bio.Summary).To(ContainSubstring("U2 é uma das mais importantes bandas de rock de todos os tempos"))
		})
	})
})
