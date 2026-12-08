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
	var f trackFields

	BeforeEach(func() {
		var err error
		f, err = newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
	})

	It("reads the extras and their members from the embedded spec", func() {
		Expect(f.extras).To(HaveKey("participants"))
		Expect(f.extras).ToNot(HaveKey("title"))
		Expect(f.extras["file"]).To(Equal(map[string]bool{"path": true, "suffix": true, "size": true}))
		Expect(f.extras["genres"]).To(BeNil())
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
		It("keeps named members, unless the whole extra is also named", func() {
			inc, err := f.parseIncludes([]string{"audio.codec", "audio", "tags", "tags.mood", "file.size", "file.path", "genres", "participants.composer", "participants.releaseartist"})
			Expect(err).ToNot(HaveOccurred())
			Expect(inc).To(Equal(includeSet{
				"audio": nil, "tags": nil, "genres": nil,
				"file": {"size": true, "path": true}, "participants": {"composer": true, "releaseartist": true},
			}))
		})

		DescribeTable("rejects a member the extra does not have",
			func(value string) {
				_, err := f.parseIncludes([]string{value})
				Expect(err).To(HaveOccurred())
			},
			Entry("unknown member", "audio.nosuch"),
			Entry("empty member", "file."),
			Entry("member of a scalar", "genres.id"),
			Entry("unknown role", "participants.nosuch"),
			Entry("model name of a renamed role", "participants.albumartist"),
			Entry("column under tags", "tags.comment"),
		)
	})

	Describe("sort", func() {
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
			func(raw string, want []criteria.SortField) {
				fields, err := parseSort(raw)
				Expect(err).ToNot(HaveOccurred())
				Expect(fields).To(Equal(want))
			},
			Entry("default", "", []criteria.SortField{{Field: "title"}}),
			Entry("several keys, one descending", "title,-year", []criteria.SortField{{Field: "title"}, {Field: "year", Desc: true}}),
			Entry("tag", "tags.mood", []criteria.SortField{{Field: "mood"}}),
			Entry("random", "random", []criteria.SortField{{Field: "random"}}),
		)

		DescribeTable("parseSort rejects",
			func(raw string) {
				_, err := parseSort(raw)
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

		It("rejects a tag the database cannot sort by", func() {
			criteria.AddTagNames([]string{"odd]tag"})
			_, err := parseSort("tags.odd]tag")
			Expect(err).To(MatchError(model.ErrValidation))
		})
	})
})
