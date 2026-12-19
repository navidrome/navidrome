package apiv1

import (
	"context"
	"net/http"
	"slices"

	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var (
	stringOps = []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
		FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn}
	idOps        = []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn}
	noBuckets    = []Granularity{}
	noAggregates = []Aggregate{}
)

var _ = Describe("GET /fields", func() {
	var ctx context.Context
	var api testClient
	var grant string

	fieldsOf := func(entity, bearer string) map[string]Field {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/fields?entity="+entity, bearer, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var fl FieldList
		decodeJSON(w, &fl)
		Expect(slices.IsSorted(slice.Map(fl.Items, func(f Field) string { return f.Name }))).To(BeTrue())
		byName := make(map[string]Field, len(fl.Items))
		for _, f := range fl.Items {
			byName[f.Name] = f
		}
		return byName
	}
	fields := func(bearer string) map[string]Field { return fieldsOf("track", bearer) }

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
	})

	It("lists base fields and extras, with what each allows", func() {
		f := fields(grant)
		Expect(f).To(ContainMap(map[string]any{
			"title": Field{
				Name: "title", Type: FieldTypeString, Base: true, Sortable: true, Filterable: true, Operators: stringOps,
				Buckets: []Granularity{GranularityValue, GranularityLetter}, Aggregates: noAggregates,
			},
			"id": Field{Name: "id", Type: FieldTypeString, Base: true, Operators: []FilterOperator{}, Buckets: noBuckets, Aggregates: noAggregates},
			"displayArtist": Field{
				Name: "displayArtist", Type: FieldTypeString, Base: true, Sortable: true, Operators: []FilterOperator{},
				Buckets: []Granularity{GranularityValue, GranularityLetter}, Aggregates: noAggregates,
			},
			"addedAt": Field{
				Name: "addedAt", Type: FieldTypeDateTime, Base: true, Sortable: true, Filterable: true,
				Operators:  []FilterOperator{FilterOperatorBefore, FilterOperatorAfter, FilterOperatorBetween},
				Buckets:    []Granularity{GranularityYear, GranularityMonth, GranularityDay},
				Aggregates: []Aggregate{AggregateMin, AggregateMax},
			},
			"audio.bitRate": Field{
				Name: "audio.bitRate", Type: FieldTypeInteger, Sortable: true, Filterable: true, Operators: numberOperators,
				Buckets: []Granularity{GranularityValue}, Aggregates: []Aggregate{AggregateMin, AggregateMax},
			},
			"library.id": Field{
				Name: "library.id", Type: FieldTypeString, Filterable: true, Operators: idOps,
				Buckets: noBuckets, Aggregates: noAggregates,
			},
			"musicBrainz.recordingId": Field{
				Name: "musicBrainz.recordingId", Type: FieldTypeUuid, Filterable: true, Operators: idOps,
				Buckets: noBuckets, Aggregates: noAggregates,
			},
			"participants.composer.name": Field{
				Name: "participants.composer.name", Type: FieldTypeString, Sortable: true, Filterable: true, Operators: stringOps,
				Buckets: noBuckets, Aggregates: noAggregates, MultiValued: true,
			},
			"participants.releaseartist.id": Field{
				Name: "participants.releaseartist.id", Type: FieldTypeString, Filterable: true, Operators: idOps,
				Buckets: noBuckets, Aggregates: noAggregates, MultiValued: true,
			},
			"participants.performer.subRole": SatisfyAll(HaveField("Filterable", BeTrue()), HaveField("Operators", ContainElement(FilterOperatorContains))),
			"musicBrainz.artistIds":          SatisfyAll(HaveField("Type", FieldTypeUuid), HaveField("Operators", ContainElement(FilterOperatorIn))),
			"genres.name":                    HaveField("Sortable", BeTrue()),
			"file.path":                      HaveField("Sortable", BeTrue()),
			"compilation":                    HaveField("Type", FieldTypeBoolean),
			"replayGain.trackGain":           HaveField("Type", FieldTypeNumber),
			"dates.releaseDate":              HaveField("Type", FieldTypeDate),
			"artists.name":                   SatisfyAll(HaveField("Base", BeTrue()), HaveField("Sortable", BeTrue())),
		}))
		Expect(f).ToNot(HaveKey("participants.maincredit.name"))
		Expect(f).ToNot(HaveKey("participants.maincredit"))
		Expect(f).ToNot(HaveKey("participants.*.name"))
		Expect(f).ToNot(HaveKey("tags"))
	})

	It("lists every mapped tag, even with no track carrying it", func() {
		f := fields(grant)
		Expect(f).To(HaveKeyWithValue("tags.mood", Field{
			Name: "tags.mood", Type: FieldTypeString, Sortable: true, Filterable: true, Browsable: true, Operators: stringOps,
			Buckets: []Granularity{GranularityValue}, Aggregates: noAggregates, MultiValued: true,
		}))
		Expect(f).To(HaveKeyWithValue("tags.mood.id", Field{
			Name: "tags.mood.id", Type: FieldTypeString, Filterable: true, Operators: idOps,
			Buckets: noBuckets, Aggregates: noAggregates, MultiValued: true,
		}))
		Expect(f).To(HaveKeyWithValue("tags.musicbrainz_workid", HaveField("Type", FieldTypeUuid)))
		for _, tag := range []string{"genre", "grouping", "language", "recordlabel", "releasetype", "media", "releasecountry", "releasestatus"} {
			Expect(f).To(HaveKeyWithValue("tags."+tag, HaveField("Browsable", BeTrue())))
		}
		for _, tag := range []string{"isrc", "barcode", "musicbrainz_workid"} {
			Expect(f).To(HaveKeyWithValue("tags."+tag, HaveField("Browsable", BeFalse())))
		}
		Expect(f).ToNot(HaveKey("tags.title"))
	})

	It("lists every field in one response, past the default page size", func() {
		Expect(len(fields(grant))).To(BeNumerically(">", defaultPageSize))
	})

	It("lists the release fields, with the release-level tags only", func() {
		f := fieldsOf("release", grant)
		Expect(f).To(ContainMap(map[string]any{
			"name": Field{
				Name: "name", Type: FieldTypeString, Base: true, Sortable: true, Filterable: true, Operators: stringOps,
				Buckets: []Granularity{GranularityValue, GranularityLetter}, Aggregates: noAggregates,
			},
			"trackCount": SatisfyAll(HaveField("Type", FieldTypeInteger), HaveField("Base", BeTrue()), HaveField("Sortable", BeTrue())),
			"size":       SatisfyAll(HaveField("Base", BeFalse()), HaveField("Sortable", BeTrue()), HaveField("Filterable", BeTrue())),
			"library.id": Field{
				Name: "library.id", Type: FieldTypeString, Filterable: true, Operators: idOps,
				Buckets: noBuckets, Aggregates: noAggregates,
			},
			"participants.composer.name":     SatisfyAll(HaveField("Sortable", BeTrue()), HaveField("Filterable", BeTrue())),
			"participants.performer.subRole": HaveField("Filterable", BeTrue()),
			"musicBrainz.artistIds":          SatisfyAll(HaveField("Type", FieldTypeUuid), HaveField("Filterable", BeTrue())),
			"genres.name":                    HaveField("Sortable", BeTrue()),
			"tags.recordlabel":               HaveField("Browsable", BeTrue()),
			"tags.releasetype":               HaveField("Browsable", BeTrue()),
			"tags.albumversion":              SatisfyAll(HaveField("Browsable", BeFalse()), HaveField("Sortable", BeTrue()), HaveField("Filterable", BeTrue())),
		}))
		Expect(f).ToNot(HaveKey("title"))
		Expect(f).ToNot(HaveKey("audio.codec"))
		Expect(f).ToNot(HaveKey("tags.musicbrainz_workid"))
		Expect(fields(grant)).ToNot(HaveKey("trackCount"))
	})

	It("describes artist counts, extras and operators without track or release fields", func() {
		f := fieldsOf("artist", grant)
		Expect(f).To(ContainMap(map[string]any{
			"name":          SatisfyAll(HaveField("Base", BeTrue()), HaveField("Sortable", BeTrue()), HaveField("Operators", ContainElement(FilterOperatorContains))),
			"releaseCount":  SatisfyAll(HaveField("Base", BeFalse()), HaveField("Type", FieldTypeInteger), HaveField("Sortable", BeTrue()), HaveField("Operators", ContainElement(FilterOperatorGt))),
			"trackCount":    SatisfyAll(HaveField("Base", BeFalse()), HaveField("Filterable", BeTrue()), HaveField("Sortable", BeTrue())),
			"musicBrainzId": SatisfyAll(HaveField("Base", BeFalse()), HaveField("Type", FieldTypeUuid)),
			"roles": Field{Name: "roles", Type: FieldTypeString, Filterable: true, Sortable: true, Operators: idOps,
				Buckets: noBuckets, Aggregates: noAggregates, MultiValued: true},
			"libraries.id": SatisfyAll(HaveField("Base", BeFalse()), HaveField("Filterable", BeTrue())),
			"sortName":     HaveField("Sortable", BeTrue()),
		}))
		Expect(f).ToNot(HaveKey("tags.mood"))
		Expect(f).ToNot(HaveKey("participants.artist.name"))
	})

	refField := func(name string, base, multi bool) Field {
		return Field{
			Name: name, Type: FieldTypeRef, Base: base, MultiValued: multi, Operators: []FilterOperator{},
			Buckets: []Granularity{GranularityValue}, Aggregates: noAggregates,
		}
	}

	DescribeTable("describes grouping support",
		func(entity, name string, want Field) {
			Expect(fieldsOf(entity, grant)).To(HaveKeyWithValue(name, want))
		},
		Entry("a single ref", "track", "release", refField("release", true, false)),
		Entry("a list of refs", "track", "genres", refField("genres", false, true)),
		Entry("a role", "track", "participants.composer", refField("participants.composer", false, true)),
		Entry("a release's role", "release", "participants.composer", refField("participants.composer", false, true)),
		Entry("a release's library", "release", "library", refField("library", false, false)),
		Entry("a string with letters", "track", "title", Field{
			Name: "title", Type: FieldTypeString, Base: true, Sortable: true, Filterable: true, Operators: stringOps,
			Buckets: []Granularity{GranularityValue, GranularityLetter}, Aggregates: noAggregates,
		}),
		Entry("a year with decades and a range", "track", "year", Field{
			Name: "year", Type: FieldTypeInteger, Base: true, Sortable: true, Filterable: true, Operators: numberOperators,
			Buckets: []Granularity{GranularityValue, GranularityDecade}, Aggregates: []Aggregate{AggregateMin, AggregateMax},
		}),
		Entry("a duration with a sum only", "track", "duration", Field{
			Name: "duration", Type: FieldTypeNumber, Base: true, Sortable: true, Filterable: true, Operators: numberOperators,
			Buckets: noBuckets, Aggregates: []Aggregate{AggregateSum, AggregateMin, AggregateMax},
		}),
		Entry("a partial date by decade and year", "track", "dates.releaseDate", Field{
			Name: "dates.releaseDate", Type: FieldTypeDate, Sortable: true, Filterable: true, Operators: operatorsByType[FieldTypeDate],
			Buckets: []Granularity{GranularityDecade, GranularityYear}, Aggregates: noAggregates,
		}),
		Entry("a member of a list", "track", "artists.name", Field{
			Name: "artists.name", Type: FieldTypeString, Base: true, Sortable: true, Filterable: true, Operators: stringOps,
			Buckets: noBuckets, Aggregates: noAggregates, MultiValued: true,
		}),
		Entry("a tag", "track", "tags.mood", Field{
			Name: "tags.mood", Type: FieldTypeString, Sortable: true, Filterable: true, Browsable: true, Operators: stringOps,
			Buckets: []Granularity{GranularityValue}, Aggregates: noAggregates, MultiValued: true,
		}),
		Entry("an id", "track", "id", Field{
			Name: "id", Type: FieldTypeString, Base: true, Operators: []FilterOperator{}, Buckets: noBuckets, Aggregates: noAggregates,
		}),
		Entry("a release's track count", "release", "trackCount", Field{
			Name: "trackCount", Type: FieldTypeInteger, Base: true, Sortable: true, Filterable: true, Operators: numberOperators,
			Buckets: noBuckets, Aggregates: []Aggregate{AggregateSum, AggregateMin, AggregateMax},
		}),
		Entry("an artist's name", "artist", "name", Field{
			Name: "name", Type: FieldTypeString, Base: true, Sortable: true, Filterable: true, Operators: stringOps,
			Buckets: []Granularity{GranularityValue, GranularityLetter}, Aggregates: noAggregates,
		}),
	)

	It("lists a ref field for every role", func() {
		f := fields(grant)
		for role := range apiRoles() {
			Expect(f).To(HaveKeyWithValue("participants."+role, HaveField("Type", FieldTypeRef)))
		}
		Expect(f).ToNot(HaveKey("participants.*"))
	})

	It("lists no ref fields for artists", func() {
		for _, field := range fieldsOf("artist", grant) {
			Expect(field.Type).ToNot(Equal(FieldTypeRef), field.Name)
		}
	})

	It("rejects an unknown entity", func() {
		expectValidationError(api.call(http.MethodGet, "/api/v1/fields?entity=nosuch", grant, nil), "entity")
	})
})
