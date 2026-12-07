package apiv1

import (
	"maps"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/navidrome/navidrome/api"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func loadSpec() *openapi3.T {
	doc, err := openapi3.NewLoader().LoadFromData(api.SpecJSON())
	ExpectWithOffset(1, err).ToNot(HaveOccurred())
	return doc
}

var _ = Describe("trackFields", func() {
	It("reads extras and sort keys from the embedded spec", func() {
		f, err := newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
		Expect(f.extras).To(HaveKey("participants"))
		Expect(f.extras).ToNot(HaveKey("title"))
		Expect(f.sortable).To(HaveKey("album.name"))
		Expect(f.sortable).To(HaveKey("title"))
		Expect(f.sortable).To(HaveKey("tags.*"))
		Expect(f.sortable).ToNot(HaveKey("tags"))
		Expect(f.sortable).ToNot(HaveKey("album"))
		Expect(f.sortable).ToNot(HaveKey("genres"))
	})

	It("fails when the spec has no Track schema", func() {
		doc := loadSpec()
		delete(doc.Components.Schemas, "Track")
		_, err := newTrackFields(doc)
		Expect(err).To(HaveOccurred())
	})

	DescribeTable("validTagName",
		func(name string, ok bool) { Expect(validTagName(name)).To(Equal(ok)) },
		Entry("tag", "mood", true),
		Entry("column", "comment", false),
		Entry("role", "composer", false),
		Entry("alias", "albumtype", false),
		Entry("unknown", "nosuch", false),
		Entry("wrong case", "Mood", false),
		Entry("empty", "", false),
	)

	Describe("parseIncludes", func() {
		var f trackFields

		BeforeEach(func() {
			var err error
			f, err = newTrackFields(loadSpec())
			Expect(err).ToNot(HaveOccurred())
		})

		It("splits extras, the whole tag map and single tags", func() {
			inc, err := f.parseIncludes([]string{"audio", "tags", "tags.mood"})
			Expect(err).ToNot(HaveOccurred())
			Expect(inc.extras).To(Equal(map[string]bool{"audio": true}))
			Expect(inc.allTags).To(BeTrue())
			Expect(inc.tagNames).To(ConsistOf("mood"))
		})

		It("rejects a single tag of a non-extra", func() {
			_, err := f.parseIncludes([]string{"audio.codec"})
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("sort", func() {
		var f trackFields

		BeforeEach(func() {
			var err error
			f, err = newTrackFields(loadSpec())
			Expect(err).ToNot(HaveOccurred())
		})

		It("accepts the shipped sort map", func() {
			Expect(f.checkSortMap(trackSortFields)).To(Succeed())
		})

		It("rejects a sortable key missing from the map", func() {
			m := maps.Clone(trackSortFields)
			delete(m, "year")
			Expect(f.checkSortMap(m)).To(MatchError(ContainSubstring("year")))
		})

		It("rejects a map key the spec does not mark sortable", func() {
			m := maps.Clone(trackSortFields)
			m["genres"] = "genre"
			Expect(f.checkSortMap(m)).To(MatchError(ContainSubstring("genres")))
		})

		DescribeTable("parseSort",
			func(raw string, want []criteria.SortField, random bool) {
				fields, isRandom, err := f.parseSort(raw)
				Expect(err).ToNot(HaveOccurred())
				Expect(fields).To(Equal(want))
				Expect(isRandom).To(Equal(random))
			},
			Entry("default", "", []criteria.SortField{{Field: "title"}}, false),
			Entry("nested and desc", "album.name,-year", []criteria.SortField{{Field: "album"}, {Field: "year", Desc: true}}, false),
			Entry("renamed keys", "displayAlbumArtist,-addedAt,format",
				[]criteria.SortField{{Field: "albumartist"}, {Field: "dateadded", Desc: true}, {Field: "filetype"}}, false),
			Entry("tag", "tags.mood", []criteria.SortField{{Field: "mood"}}, false),
			Entry("random", "random", nil, true),
		)

		DescribeTable("parseSort rejects",
			func(raw string) {
				_, _, err := f.parseSort(raw)
				Expect(err).To(MatchError(model.ErrValidation))
			},
			Entry("unknown", "nosuch"),
			Entry("list field", "genres"),
			Entry("random mixed", "random,title"),
			Entry("descending random", "-random"),
			Entry("duplicate", "year,-year"),
			Entry("bad tag", "tags.comment"),
			Entry("empty tag", "tags."),
			Entry("empty key", "title,,year"),
			Entry("internal name", "albumartist"),
		)
	})
})
