package criteria

import (
	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = Describe("fields", func() {
	Describe("LookupField", func() {
		It("finds built-in fields case-insensitively", func() {
			field, ok := LookupField("Title")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.Name()).To(gomega.Equal("title"))
		})

		It("resolves aliases to their canonical field name", func() {
			field, ok := LookupField("albumtype")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.Name()).To(gomega.Equal("releasetype"))
			gomega.Expect(field.IsTag).To(gomega.BeTrue())
		})

		It("recognizes genre even when the scanner has no genre mapping", func() {
			field, ok := LookupField("genre")
			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.IsTag).To(gomega.BeTrue())
		})

		It("finds registered tag names", func() {
			AddTagNames([]string{"custom_mood"})

			field, ok := LookupField("custom_mood")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.Name()).To(gomega.Equal("custom_mood"))
			gomega.Expect(field.IsTag).To(gomega.BeTrue())
		})

		It("gives each registered tag an id field without replacing an existing one", func() {
			AddTagNames([]string{"custom_mood", "genre"})

			id, ok := LookupField("custom_mood_id")
			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(id.IsTagID).To(gomega.BeTrue())
			genreID, _ := LookupField("genre_id")
			gomega.Expect(genreID.IsTagID).To(gomega.BeFalse())
		})

		It("marks registered numeric tags", func() {
			AddTagNames([]string{"custom_score"})
			AddNumericTags([]string{"custom_score"})

			field, ok := LookupField("custom_score")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.IsTag).To(gomega.BeTrue())
			gomega.Expect(field.Numeric).To(gomega.BeTrue())
		})

		It("finds registered roles", func() {
			AddRoles([]string{"custom_producer"})

			field, ok := LookupField("custom_producer")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.Name()).To(gomega.Equal("custom_producer"))
			gomega.Expect(field.IsRole).To(gomega.BeTrue())
			id, ok := LookupField("custom_producer_id")
			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(id.IsRole).To(gomega.BeFalse())
		})

		It("marks ReplayGain column fields as nullable", func() {
			field, ok := LookupField("rgAlbumGain")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.Name()).To(gomega.Equal("rgalbumgain"))
			gomega.Expect(field.Nullable).To(gomega.BeTrue())
			gomega.Expect(field.IsTag).To(gomega.BeFalse())
		})

		It("resolves replaygain_* tag names as aliases to nullable column fields", func() {
			// AddTagNames skips names already in the field map, so the startup tag registration
			// (from mappings.yaml) must not convert the pre-registered alias into a tag field.
			AddTagNames([]string{"replaygain_album_gain"})

			field, ok := LookupField("replaygain_album_gain")

			gomega.Expect(ok).To(gomega.BeTrue())
			gomega.Expect(field.Name()).To(gomega.Equal("rgalbumgain"))
			gomega.Expect(field.Nullable).To(gomega.BeTrue())
			gomega.Expect(field.IsTag).To(gomega.BeFalse())
		})

		It("marks mbz_* and lyrics string fields as nullable (empty means missing)", func() {
			for _, name := range []string{"mbz_album_id", "mbz_album_artist_id", "mbz_artist_id",
				"mbz_recording_id", "mbz_release_track_id", "mbz_release_group_id", "lyrics",
				"album", "comment", "catalognumber", "discsubtitle", "albumcomment",
				"sorttitle", "sortalbum", "sortartist", "sortalbumartist", "explicitstatus"} {
				field, ok := LookupField(name)
				gomega.Expect(ok).To(gomega.BeTrue(), name)
				gomega.Expect(field.Nullable).To(gomega.BeTrue(), name)
				gomega.Expect(field.Numeric).To(gomega.BeFalse(), name)
			}
		})

	})
})
