package model_test

import (
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Share.CoverArtID", func() {
	It("picks a track's cover for a media file share", func() {
		s := model.Share{ResourceType: "media_file", ResourceIDs: "mf-1", Tracks: model.MediaFiles{{ID: "mf-1"}}}
		Expect(s.CoverArtID()).To(Equal(model.MediaFile{ID: "mf-1"}.CoverArtID()))
	})

	DescribeTable("returns an empty artwork ID when the owner can see none of the shared tracks or albums",
		func(resourceType string) {
			s := model.Share{ResourceType: resourceType, ResourceIDs: "id-1"}
			Expect(s.CoverArtID()).To(Equal(model.ArtworkID{}))
		},
		Entry("media file share", "media_file"),
		Entry("album share", "album"),
		Entry("artist share", "artist"),
		Entry("playlist share", "playlist"),
	)

	It("uses the first shared album's cover, without its image hash, when the owner can see it", func() {
		s := model.Share{ResourceType: "album", ResourceIDs: "al-1,al-2", Tracks: model.MediaFiles{{ID: "mf-1"}}, Albums: model.Albums{
			{ID: "al-2", ImageHash: "h2"}, {ID: "al-1", ImageHash: "h1"},
		}}
		Expect(s.CoverArtID()).To(Equal(model.ArtworkID{Kind: model.KindAlbumArtwork, ID: "al-1"}))
	})

	It("returns an empty artwork ID when only a later shared album is still visible", func() {
		s := model.Share{ResourceType: "album", ResourceIDs: "al-1,al-2", Tracks: model.MediaFiles{{ID: "mf-2"}}, Albums: model.Albums{{ID: "al-2"}}}
		Expect(s.CoverArtID()).To(Equal(model.ArtworkID{}))
	})

	It("returns an empty artwork ID for an artist share with visible tracks but no visible album", func() {
		s := model.Share{ResourceType: "artist", ResourceIDs: "ar-1", Tracks: model.MediaFiles{{ID: "mf-1"}}}
		Expect(s.CoverArtID()).To(Equal(model.ArtworkID{}))
	})

	It("uses the artist's cover when the owner can still see one of the artist's albums", func() {
		s := model.Share{ResourceType: "artist", ResourceIDs: "ar-1", Tracks: model.MediaFiles{{ID: "mf-1"}}, Albums: model.Albums{{ID: "al-1"}}}
		Expect(s.CoverArtID()).To(Equal(model.Artist{ID: "ar-1"}.CoverArtID()))
	})

	It("uses the playlist's cover for a playlist share with visible tracks", func() {
		s := model.Share{ResourceType: "playlist", ResourceIDs: "pls-1", Tracks: model.MediaFiles{{ID: "mf-1"}}}
		Expect(s.CoverArtID()).To(Equal(model.Playlist{ID: "pls-1"}.CoverArtID()))
	})
})
