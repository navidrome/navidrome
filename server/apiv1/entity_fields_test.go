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

var _ = Describe("entityFields", func() {
	var f entityFields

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

	It("allows new role names in artist responses but rejects non-string roles", func() {
		roles := loadSpec().Components.Schemas["Artist"].Value.Properties["roles"].Value
		Expect(roles.VisitJSON([]any{"artist", "masteringengineer"})).To(Succeed())
		Expect(roles.VisitJSON([]any{"artist", 42.0})).To(MatchError(ContainSubstring("value must be a string")))
	})

	It("reads the type of every scalar field, also inside objects and lists of objects", func() {
		Expect(f.types).To(ContainMap(map[string]FieldType{
			"title":                   FieldTypeString,
			"release.name":            FieldTypeString,
			"artists.name":            FieldTypeString,
			"audio.bitRate":           FieldTypeInteger,
			"replayGain.trackGain":    FieldTypeNumber,
			"addedAt":                 FieldTypeDateTime,
			"dates.releaseDate":       FieldTypeDate,
			"musicBrainz.recordingId": FieldTypeUuid,
			"musicBrainz.artistIds":   FieldTypeUuid,
			"compilation":             FieldTypeBoolean,
		}))
		Expect(f.types).ToNot(HaveKey("release"))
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
			Entry("role no track has", "participants.maincredit"),
		)
	})

	Describe("field map", func() {
		It("rejects a sortable key missing from the map", func() {
			m := maps.Clone(trackCriteriaFields)
			delete(m, "year")
			Expect(f.checkFieldMap(m)).To(MatchError(ContainSubstring("year")))
		})

		It("rejects a filterable key missing from the map", func() {
			m := maps.Clone(trackCriteriaFields)
			delete(m, "artists.name")
			Expect(f.checkFieldMap(m)).To(MatchError(ContainSubstring("artists.name")))
		})

		DescribeTable("rejects a criteria field the entity's SQL does not know",
			func(path, field string) {
				cfg := trackConfig
				cfg.criteria = maps.Clone(trackCriteriaFields)
				cfg.criteria[path] = field
				_, err := newEntityFields(loadSpec(), cfg)
				Expect(err).To(MatchError(ContainSubstring(path)))
			},
			Entry("misspelled", "year", "yearz"),
			Entry("role suffix", "participants.*.id", "_nosuch"),
		)

		It("rejects a map key the spec marks neither sortable nor filterable", func() {
			m := maps.Clone(trackCriteriaFields)
			m["file.bitRate"] = "bitrate"
			Expect(f.checkFieldMap(m)).To(MatchError(ContainSubstring("file.bitRate")))
		})
	})

	DescribeTable("rejects a bad x-filterable mark",
		func(property string, mark any) {
			doc := loadSpec()
			doc.Components.Schemas["Track"].Value.Properties[property].Value.Extensions["x-filterable"] = mark
			_, err := newTrackFields(doc)
			Expect(err).To(MatchError(ContainSubstring(property)))
		},
		Entry("an operator the type does not allow", "year", []any{"contains"}),
		Entry("an unknown operator", "title", []any{"like"}),
		Entry("false", "title", false),
		Entry("a member the object lacks", "audio", map[string]any{"nosuch": true}),
		Entry("a text operator on UUID values", "musicBrainz", map[string]any{"artistIds": []any{"contains"}}),
		Entry("an object as a whole", "audio", true),
	)

	DescribeTable("rejects a bucket or aggregate mark the field cannot have",
		func(property, ext string, mark any, field string) {
			doc := loadSpec()
			doc.Components.Schemas["Track"].Value.Properties[property].Value.Extensions[ext] = mark
			_, err := newTrackFields(doc)
			Expect(err).To(MatchError(ContainSubstring(field)))
		},
		Entry("letter on an integer", "trackNumber", "x-buckets", []any{"letter"}, "trackNumber"),
		Entry("month on a partial date", "dates", "x-buckets", map[string]any{"releaseDate": []any{"month"}}, "dates.releaseDate"),
		Entry("decade on a ref", "release", "x-buckets", []any{"decade"}, "release"),
		Entry("sum on a date", "addedAt", "x-aggregates", []any{"sum"}, "addedAt"),
		Entry("an unknown granularity", "title", "x-buckets", []any{"week"}, "title"),
		Entry("a member the object lacks", "audio", "x-buckets", map[string]any{"nosuch": []any{"value"}}, "audio.nosuch"),
	)

	It("rejects a ref mark with no ref config", func() {
		cfg := trackConfig
		cfg.refs = maps.Clone(trackConfig.refs)
		delete(cfg.refs, "genres")
		_, err := newEntityFields(loadSpec(), cfg)
		Expect(err).To(MatchError(ContainSubstring("genres")))
	})

	It("rejects a bucket mark persistence cannot group", func() {
		doc := loadSpec()
		doc.Components.Schemas["Track"].Value.Properties["compilation"].Value.Extensions["x-buckets"] = []any{"value"}
		_, err := newTrackFields(doc)
		Expect(err).To(MatchError(ContainSubstring("compilation")))
	})

	It("gives buckets only to tags whose values have ids", func() {
		criteria.AddTagNames([]string{"mbz_recording"})
		byName := map[string]Field{}
		for _, field := range f.catalog([]model.TagName{"mbz_recording", "mood"}) {
			byName[field.Name] = field
		}
		Expect(byName["tags.mbz_recording"].Buckets).To(BeEmpty())
		Expect(byName["tags.mood"].Buckets).To(Equal([]Granularity{GranularityValue}))
	})

	Describe("operators", func() {
		It("narrows the type's operators to the ones the mark lists", func() {
			ops, ok := f.operators("library.id", FieldTypeString)
			Expect(ok).To(BeTrue())
			Expect(ops).To(Equal([]FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn}))
		})
	})

	Describe("sort", func() {
		DescribeTable("sortString",
			func(raw, want string) {
				keys, err := f.parseSortKeys(raw)
				Expect(err).ToNot(HaveOccurred())
				Expect(f.sortString(keys)).To(Equal(want))
			},
			Entry("default", "", "title"),
			Entry("several keys, one descending", "-year,title", "-year,title"),
			Entry("tag", "tags.mood", "mood"),
			Entry("role, by its model name", "-participants.releaseartist.name", "-albumartist"),
			Entry("random", "random", "random"),
			Entry("release key, then the release id", "release.year,title", "albumyear,album_id,title"),
			Entry("release id in the run's last direction", "-release.year,discNumber", "-albumyear,-album_id,discnumber"),
			Entry("release name alone", "release.name", "album"),
			Entry("release name last", "title,release.name", "title,album"),
			Entry("release name before another key", "release.name,title", "album,album_id,title"),
			Entry("one id after a run of release keys", "release.year,-release.name,title", "albumyear,-album,-album_id,title"),
			Entry("release run ending in release.name last", "release.year,release.name", "albumyear,album"),
		)

		DescribeTable("parseSortKeys rejects",
			func(raw string) {
				_, err := f.parseSortKeys(raw)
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
			Entry("filterable only", "genres.id"),
			Entry("role id", "participants.composer.id"),
			Entry("role sub-role", "participants.performer.subRole"),
			Entry("unknown role", "participants.nosuch.name"),
			Entry("role wildcard", "participants.*.name"),
			Entry("a release member it cannot sort by", "release.trackCount"),
			Entry("the release itself", "release"),
		)

		It("types a sort key through a ref by the referenced schema's member", func() {
			byName := map[string]Field{}
			for _, field := range f.catalog(nil) {
				byName[field.Name] = field
			}
			year := byName["release.year"]
			Expect(year.Type).To(Equal(FieldTypeInteger))
			Expect(year.Sortable).To(BeTrue())
			Expect(year.Filterable).To(BeFalse())
			Expect(byName["release.addedAt"].Type).To(Equal(FieldTypeDateTime))
		})

		It("rejects a tag the database cannot sort by", func() {
			criteria.AddTagNames([]string{"odd]tag"})
			_, err := f.parseSortKeys("tags.odd]tag")
			Expect(err).To(MatchError(model.ErrValidation))
		})
	})
})
