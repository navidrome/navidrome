package apiv1

import (
	"context"
	"maps"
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

	fields := func(bearer string) map[string]Field {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/fields?entity=track&limit=2000", bearer, nil)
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

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
	})

	It("lists base fields and extras, with what each allows", func() {
		f := fields(grant)
		Expect(f).To(HaveKeyWithValue("title", Field{
			Name: "title", Type: FieldTypeString, Base: true, Sortable: true, Filterable: true,
			Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
				FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
		}))
		Expect(f).To(HaveKeyWithValue("id", Field{Name: "id", Type: FieldTypeString, Base: true, Operators: []FilterOperator{}}))
		Expect(f).To(HaveKeyWithValue("displayArtist", Field{Name: "displayArtist", Type: FieldTypeString, Base: true, Sortable: true, Operators: []FilterOperator{}}))
		Expect(f).To(HaveKeyWithValue("addedAt", Field{
			Name: "addedAt", Type: FieldTypeDate, Base: true, Sortable: true, Filterable: true,
			Operators: []FilterOperator{FilterOperatorBefore, FilterOperatorAfter, FilterOperatorBetween},
		}))
		Expect(f).To(HaveKeyWithValue("audio.bitRate", Field{
			Name: "audio.bitRate", Type: FieldTypeNumber, Sortable: true, Filterable: true,
			Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorGt, FilterOperatorGte,
				FilterOperatorLt, FilterOperatorLte, FilterOperatorBetween, FilterOperatorIn, FilterOperatorNotIn},
		}))
		Expect(f).To(HaveKeyWithValue("library.id", Field{
			Name: "library.id", Type: FieldTypeString, Filterable: true,
			Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
		}))
		Expect(f).To(HaveKeyWithValue("compilation", HaveField("Type", FieldTypeBoolean)))
		Expect(f).To(HaveKeyWithValue("artists.name", HaveField("Base", BeTrue())))
		Expect(f).To(HaveKey("replayGain.trackGain"))
		Expect(f).ToNot(HaveKey("release"))
		Expect(f).ToNot(HaveKey("tags"))
	})

	It("lists every mapped tag, even with no track carrying it", func() {
		f := fields(grant)
		Expect(f).To(HaveKeyWithValue("tags.mood", Field{
			Name: "tags.mood", Type: FieldTypeString, Sortable: true, Filterable: true,
			Operators: []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
				FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
		}))
		Expect(f).To(HaveKey("tags.grouping"))
		Expect(f).ToNot(HaveKey("tags.title"))
	})

	It("pages the fields", func() {
		all := fields(grant)
		w := api.call(http.MethodGet, "/api/v1/fields?entity=track&offset=1&limit=2", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var page FieldList
		decodeJSON(w, &page)
		Expect(page.Total).To(Equal(len(all)))
		Expect(slice.Map(page.Items, func(f Field) string { return f.Name })).To(Equal(slices.Sorted(maps.Keys(all))[1:3]))

		w = api.call(http.MethodGet, "/api/v1/fields?entity=track&offset=9223372036854775807", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		decodeJSON(w, &page)
		Expect(page.Items).To(BeEmpty())
	})

	It("rejects an unknown entity", func() {
		expectValidationError(api.call(http.MethodGet, "/api/v1/fields?entity=nosuch", grant, nil), "entity")
	})
})
