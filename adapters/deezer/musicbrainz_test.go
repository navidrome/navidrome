package deezer

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("deezerArtistIDFromURL", func() {
	It("parses standard Deezer artist URLs", func() {
		id, ok := deezerArtistIDFromURL("https://www.deezer.com/artist/69128312")
		Expect(ok).To(BeTrue())
		Expect(id).To(Equal(69128312))
	})

	It("is case-insensitive on the host", func() {
		id, ok := deezerArtistIDFromURL("https://WWW.DEEZER.COM/artist/42")
		Expect(ok).To(BeTrue())
		Expect(id).To(Equal(42))
	})

	It("returns false for unrelated URLs", func() {
		_, ok := deezerArtistIDFromURL("https://open.spotify.com/artist/example")
		Expect(ok).To(BeFalse())
	})
})
