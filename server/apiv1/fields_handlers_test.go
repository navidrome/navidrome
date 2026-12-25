package apiv1

import (
	"context"
	"net/http"
	"slices"

	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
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
		api = testClient{ctx: ctx, router: New(realDS, nil)}
		grant = api.setup().Secret
	})

	It("lists base fields and extras, with what each allows", func() {
		f := fields(grant)
		Expect(f).To(ContainMap(map[string]any{
			"title": Field{
				Name: "title", Type: FieldTypeString,
				Granularities: []Granularity{GranularityValue, GranularityLetter}, Aggregates: []Aggregate{},
				Base: true, Sortable: true, Filterable: true,
				Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
					FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
			},
			"id":            Field{Name: "id", Type: FieldTypeString, Granularities: []Granularity{}, Aggregates: []Aggregate{}, Base: true, Operators: []FilterOperator{}},
			"displayArtist": Field{Name: "displayArtist", Type: FieldTypeString, Granularities: []Granularity{GranularityValue, GranularityLetter}, Aggregates: []Aggregate{}, Base: true, Sortable: true, Operators: []FilterOperator{}},
			"addedAt": Field{
				Name: "addedAt", Type: FieldTypeDateTime,
				Granularities: []Granularity{GranularityYear, GranularityMonth, GranularityDay}, Aggregates: []Aggregate{AggregateMin, AggregateMax},
				Base: true, Sortable: true, Filterable: true,
				Operators: []FilterOperator{FilterOperatorBefore, FilterOperatorAfter, FilterOperatorBetween},
			},
			"audio.bitRate": Field{
				Name: "audio.bitRate", Type: FieldTypeInteger,
				Granularities: []Granularity{GranularityValue}, Aggregates: []Aggregate{AggregateMin, AggregateMax},
				Sortable: true, Filterable: true,
				Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorGt, FilterOperatorGte,
					FilterOperatorLt, FilterOperatorLte, FilterOperatorBetween, FilterOperatorIn, FilterOperatorNotIn},
			},
			"library.id": Field{
				Name: "library.id", Type: FieldTypeString,
				Granularities: []Granularity{}, Aggregates: []Aggregate{},
				Filterable: true,
				Operators:  []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
			},
			"musicBrainz.recordingId": Field{
				Name: "musicBrainz.recordingId", Type: FieldTypeUuid,
				Granularities: []Granularity{}, Aggregates: []Aggregate{},
				Filterable: true,
				Operators:  []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
			},
			"participants.composer.name": Field{
				Name: "participants.composer.name", Type: FieldTypeString, MultiValued: true,
				Granularities: []Granularity{}, Aggregates: []Aggregate{},
				Sortable: true, Filterable: true,
				Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
					FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
			},
			"participants.releaseartist.id": Field{
				Name: "participants.releaseartist.id", Type: FieldTypeString, MultiValued: true,
				Granularities: []Granularity{}, Aggregates: []Aggregate{},
				Filterable: true,
				Operators:  []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
			},
			"participants.performer.subRole": SatisfyAll(HaveField("Filterable", BeTrue()), HaveField("Operators", ContainElement(FilterOperatorContains))),
			"musicBrainz.artistIds":          SatisfyAll(HaveField("Type", FieldTypeUuid), HaveField("MultiValued", true), HaveField("Operators", ContainElement(FilterOperatorIn))),
			"genres.name":                    HaveField("Sortable", BeTrue()),
			"file.path":                      HaveField("Sortable", BeTrue()),
			"compilation":                    HaveField("Type", FieldTypeBoolean),
			"replayGain.trackGain":           HaveField("Type", FieldTypeNumber),
			"dates.releaseDate":              HaveField("Type", FieldTypeDate),
			"artists.name":                   SatisfyAll(HaveField("Base", BeTrue()), HaveField("Sortable", BeTrue()), HaveField("MultiValued", true)),
			"release.id":                     HaveField("Base", BeTrue()),
			"release.name":                   SatisfyAll(HaveField("Base", BeTrue()), HaveField("Sortable", BeTrue())),
			"release.year":                   SatisfyAll(HaveField("Base", BeFalse()), HaveField("Sortable", BeTrue()), HaveField("Type", FieldTypeInteger)),
			"release.addedAt":                SatisfyAll(HaveField("Base", BeFalse()), HaveField("Sortable", BeTrue()), HaveField("Type", FieldTypeDateTime)),
		}))
		Expect(f["release"]).To(SatisfyAll(HaveField("Type", FieldTypeRef), HaveField("Granularities", []Granularity{GranularityValue})))
		Expect(f["participants.composer"]).To(SatisfyAll(HaveField("Type", FieldTypeRef), HaveField("MultiValued", true)))
		Expect(f).ToNot(HaveKey("participants.maincredit.name"))
		Expect(f).ToNot(HaveKey("participants.*.name"))
		Expect(f).ToNot(HaveKey("tags"))
	})

	It("lists every mapped tag, even with no track carrying it", func() {
		f := fields(grant)
		Expect(f).To(HaveKeyWithValue("tags.mood", Field{
			Name: "tags.mood", Type: FieldTypeString,
			Granularities: []Granularity{GranularityValue}, Aggregates: []Aggregate{},
			MultiValued: true, Sortable: true, Filterable: true, Browsable: true,
			Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
				FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
		}))
		Expect(f).To(HaveKeyWithValue("tags.mood.id", Field{
			Name: "tags.mood.id", Type: FieldTypeString, MultiValued: true,
			Granularities: []Granularity{}, Aggregates: []Aggregate{},
			Filterable: true,
			Operators:  []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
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
				Name: "name", Type: FieldTypeString,
				Granularities: []Granularity{GranularityValue, GranularityLetter}, Aggregates: []Aggregate{},
				Base: true, Sortable: true, Filterable: true,
				Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
					FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
			},
			"trackCount": SatisfyAll(HaveField("Type", FieldTypeInteger), HaveField("Base", BeTrue()), HaveField("Sortable", BeTrue())),
			"size":       SatisfyAll(HaveField("Base", BeFalse()), HaveField("Sortable", BeTrue()), HaveField("Filterable", BeTrue())),
			"library.id": Field{
				Name: "library.id", Type: FieldTypeString,
				Granularities: []Granularity{}, Aggregates: []Aggregate{},
				Filterable: true,
				Operators:  []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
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
			"roles": Field{Name: "roles", Type: FieldTypeString, Granularities: []Granularity{}, Aggregates: []Aggregate{}, Filterable: true, Sortable: true, MultiValued: true,
				Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn}},
			"libraries.id": SatisfyAll(HaveField("Base", BeFalse()), HaveField("Filterable", BeTrue())),
			"sortName":     HaveField("Sortable", BeTrue()),
		}))
		Expect(f).ToNot(HaveKey("tags.mood"))
		Expect(f).ToNot(HaveKey("participants.artist.name"))
	})

	It("rejects an unknown entity", func() {
		expectValidationError(api.call(http.MethodGet, "/api/v1/fields?entity=nosuch", grant, nil), "entity")
	})
})
