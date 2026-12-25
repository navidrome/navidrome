package model_test

import (
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Share.CoverArtID", func() {
	It("returns an empty artwork ID for a media file share with no visible tracks", func() {
		s := model.Share{ResourceType: "media_file", ResourceIDs: "mf-1"}
		Expect(s.CoverArtID()).To(Equal(model.ArtworkID{}))
	})

	It("picks a track's cover for a media file share", func() {
		s := model.Share{ResourceType: "media_file", ResourceIDs: "mf-1", Tracks: model.MediaFiles{{ID: "mf-1"}}}
		Expect(s.CoverArtID()).To(Equal(model.MediaFile{ID: "mf-1"}.CoverArtID()))
	})

	DescribeTable("returns an empty artwork ID when the owner can no longer see any shared album",
		func(resourceType string) {
			s := model.Share{ResourceType: resourceType, ResourceIDs: "id-1"}
			Expect(s.CoverArtID()).To(Equal(model.ArtworkID{}))
		},
		Entry("album share", "album"),
		Entry("artist share", "artist"),
	)

	It("uses the first shared album's cover, with its image hash, when the owner can see it", func() {
		s := model.Share{ResourceType: "album", ResourceIDs: "al-1,al-2", Albums: model.Albums{
			{ID: "al-2", ImageHash: "h2"}, {ID: "al-1", ImageHash: "h1"},
		}}
		Expect(s.CoverArtID()).To(Equal(model.ArtworkID{Kind: model.KindAlbumArtwork, ID: "al-1", Hash: "h1"}))
	})

	It("falls back to a visible album when the first shared album is no longer visible", func() {
		s := model.Share{ResourceType: "album", ResourceIDs: "al-1,al-2", Albums: model.Albums{{ID: "al-2"}}}
		Expect(s.CoverArtID()).To(Equal(model.Album{ID: "al-2"}.CoverArtID()))
	})

	It("uses the artist's cover when the owner can still see one of the artist's albums", func() {
		s := model.Share{ResourceType: "artist", ResourceIDs: "ar-1", Albums: model.Albums{{ID: "al-1"}}}
		Expect(s.CoverArtID()).To(Equal(model.Artist{ID: "ar-1"}.CoverArtID()))
	})
})
