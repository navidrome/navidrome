package apiv1

import (
	"net/http"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Facets on lists", func() {
	It("pins a filtered-out initial only when the selected title is in a visible library", func() {
		ctx := GinkgoT().Context()
		api := testClient{ctx: ctx, router: New(realDS, nil)}
		api.setup()
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "The Zoo", OrderTitle: "zoo", Year: 1990},
			model.MediaFile{ID: "b", Title: "Trees", OrderTitle: "trees", Year: 2000},
			model.MediaFile{ID: "c", Title: "Hidden", OrderTitle: "hidden", Year: 1990, LibraryID: 2})
		grant := defaultLibraryUserGrant(ctx, api)
		w := api.call(http.MethodGet, "/api/v1/tracks?filter=title:in:The+Zoo,Hidden&filter=year:2000&facets=title:letter&facetLimit=1", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page TrackList
		decodeJSON(w, &page)
		Expect((*page.Facets)["title:letter"].Buckets).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "T"), HaveField("Count", 1), HaveField("Selected", HaveValue(BeFalse()))),
			SatisfyAll(HaveField("Key", "Z"), HaveField("Count", 0), HaveField("Selected", HaveValue(BeTrue())))))
	})

	It("pins selected initials even when the year or missing status excludes the track", func() {
		ctx := GinkgoT().Context()
		api := testClient{ctx: ctx, router: New(realDS, nil)}
		grant := api.setup().Secret
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "lost", Title: "Lost", OrderTitle: "lost", Year: 1990, Missing: true},
			model.MediaFile{ID: "zoo", Title: "Zoo", OrderTitle: "zoo", Year: 2000})

		w := api.call(http.MethodGet, "/api/v1/tracks?facets=title:letter&filter=title:in:Lost,Zoo&filter=missing:true&filter=year:2000", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page TrackList
		decodeJSON(w, &page)
		Expect((*page.Facets)["title:letter"].Buckets).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "L"), HaveField("Count", 0), HaveField("Selected", HaveValue(BeTrue()))),
			SatisfyAll(HaveField("Key", "Z"), HaveField("Count", 0), HaveField("Selected", HaveValue(BeTrue())))))
	})

	It("counts alternatives and pins selected values, including zero matches only within visible libraries", func() {
		ctx := GinkgoT().Context()
		api := testClient{ctx: ctx, router: New(realDS, nil)}
		api.setup()
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Year: 2000, Tags: model.Tags{"genre": {"Jazz", "Rock"}}},
			model.MediaFile{ID: "b", Year: 2000, Tags: model.Tags{"genre": {"Jazz"}}},
			model.MediaFile{ID: "c", Year: 2000, Tags: model.Tags{"genre": {"Blues"}}},
			model.MediaFile{ID: "d", Year: 1990, Tags: model.Tags{"genre": {"Pop"}}},
			model.MediaFile{ID: "e", Year: 1990, Tags: model.Tags{"genre": {"Hidden"}}, LibraryID: 2})
		grant := defaultLibraryUserGrant(ctx, api)
		facet := func(mode string) Facet {
			w := api.call(http.MethodGet, "/api/v1/tracks?limit=0&sort=random&filter=year:2000&filter=genres.name:in:Rock,Pop,Hidden&facets=genres&facetLimit=1"+mode, grant, nil)
			Expect(w.Code).To(Equal(200), w.Body.String())
			var page TrackList
			decodeJSON(w, &page)
			Expect(page.Items).To(BeEmpty())
			Expect(page.Total).To(HaveValue(Equal(1)))
			return (*page.Facets)["genres"]
		}
		all := facet("")
		Expect(all.Total).To(Equal(3))
		Expect(all.HasMore).To(BeTrue())
		Expect(all.Buckets).To(HaveLen(3))
		Expect(all.Buckets[0].Ref.Name).To(Equal("Jazz"))
		Expect(all.Buckets[0].Count).To(Equal(2))
		Expect(all.Buckets[0].Selected).To(HaveValue(BeFalse()))
		Expect(all.Buckets[1].Ref.Name).To(Equal("Rock"))
		Expect(all.Buckets[1].Selected).To(HaveValue(BeTrue()))
		Expect(all.Buckets[2].Ref.Name).To(Equal("Pop"))
		Expect(all.Buckets[2].Count).To(Equal(0))
		Expect(facet("&facetMode=conjunctive").Total).To(Equal(2))
	})
})
