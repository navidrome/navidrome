package apiv1

import (
	"context"
	"net/http"
	"time"

	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("GET /{entity}/facets/{field}", func() {
	var ctx context.Context
	var api testClient
	var grant string
	var tracks []model.MediaFile

	values := func(path string) FacetValueList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/"+path, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var page FacetValueList
		decodeJSON(w, &page)
		return page
	}
	keys := func(page FacetValueList) []string {
		return slice.Map(page.Items, func(v FacetValue) string { return v.Key })
	}
	labels := func(page FacetValueList) []string {
		return slice.Map(page.Items, func(v FacetValue) string { return *v.Label })
	}
	// creditReleaseArtists credits each fixture track to its release's artist.
	creditReleaseArtists := func() {
		GinkgoHelper()
		ids := map[string]model.Artist{
			"The Beatles": {ID: "beatles", Name: "The Beatles", OrderArtistName: "beatles"},
			"Queen":       {ID: "queen", Name: "Queen", OrderArtistName: "queen"},
			"ABBA":        {ID: "abba", Name: "ABBA", OrderArtistName: "abba"},
		}
		persistencetest.PutArtists(ctx, realDS, 1, ids["The Beatles"], ids["Queen"], ids["ABBA"])
		for i := range tracks {
			if ar, ok := ids[tracks[i].Artist]; ok {
				tracks[i].Participants = model.Participants{}
				tracks[i].Participants.Add(model.RoleAlbumArtist, ar)
			}
		}
		persistencetest.PutMediaFiles(ctx, realDS, tracks...)
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		tracks = putGroupingLibrary(ctx)
	})

	It("pages a playlist's album grid with the releases", func() {
		page := values("tracks/facets/release?sort=-year&item=true&include=dates&limit=2")
		Expect(keys(page)).To(Equal([]string{"al-gh2", "al-gh1"}))
		Expect(page.Total).To(HaveValue(Equal(4)))
		Expect(page.Items[0].Offset).To(BeNil())
		Expect(page.Items[0].Item).ToNot(BeNil())
		release, err := page.Items[0].Item.AsRelease()
		Expect(err).ToNot(HaveOccurred())
		Expect(release.Id).To(Equal("al-gh2"))
		Expect(release.Dates).ToNot(BeNil())
	})

	It("searches artist values by word prefix", func() {
		creditReleaseArtists()
		page := values("tracks/facets/releaseArtists?sort=label&q=bea")
		Expect(page.Items).To(HaveLen(1))
		Expect(page.Items[0].Ref).To(HaveValue(Equal(EntityRef{Id: "beatles", Name: "The Beatles"})))
		Expect(page.Items[0].Count).To(Equal(5))
	})

	It("adds each artist as an item, in the artists' own order", func() {
		creditReleaseArtists()
		page := values("tracks/facets/releaseArtists?sort=-name&item=true&include=trackCount")
		Expect(keys(page)).To(Equal([]string{"queen", "beatles", "abba"}))
		artist, err := page.Items[1].Item.AsArtist()
		Expect(err).ToNot(HaveOccurred())
		Expect(artist.Name).To(Equal("The Beatles"))
		Expect(artist.TrackCount).ToNot(BeNil())
	})

	It("pages a jump map in list order", func() {
		page := values("tracks/facets/title?granularity=letter&sort=list&listSort=title&offset=2&limit=2")
		Expect(keys(page)).To(Equal([]string{"C", "D"}))
		Expect(slice.Map(page.Items, func(v FacetValue) int { return *v.Offset })).To(Equal([]int{3, 4}))
		Expect(page.Total).To(HaveValue(Equal(7)))
	})

	It("pages release headers in list order, with no item for the unknown album", func() {
		page := values("tracks/facets/release?sort=list&listSort=-release.year&item=true")
		Expect(keys(page)).To(Equal([]string{"al-gh2", "al-gh1", "al-ar", "al-help", "al-unknown"}))
		Expect(slice.Map(page.Items, func(v FacetValue) int { return *v.Offset })).To(Equal([]int{0, 1, 2, 5, 7}))
		Expect(page.Items[2].Item).ToNot(BeNil())
		Expect(page.Items[4].Label).To(BeNil())
		Expect(page.Items[4].Item).To(BeNil())
	})

	It("pages an expanded jump map", func() {
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: "george", Name: "George Harrison", OrderArtistName: "george harrison"},
			model.Artist{ID: "john", Name: "John Lennon", OrderArtistName: "john lennon"},
			model.Artist{ID: "paul", Name: "Paul McCartney", OrderArtistName: "paul mccartney"})
		tracks[2].Participants = model.Participants{model.RoleComposer: {{ID: "george"}}}
		tracks[4].Participants = model.Participants{model.RoleComposer: {{ID: "john"}, {ID: "paul"}}}
		persistencetest.PutMediaFiles(ctx, realDS, tracks[2], tracks[4])

		page := values("tracks/facets/participants.composer?sort=list&listSort=participants.composer.name")
		Expect(keys(page)).To(Equal([]string{"", "george", "john", "paul"}))
		Expect(slice.Map(page.Items, func(v FacetValue) int { return v.Count })).To(Equal([]int{6, 1, 1, 1}))
		Expect(slice.Map(page.Items, func(v FacetValue) int { return *v.Offset })).To(Equal([]int{0, 6, 7, 8}))
		Expect(page.Total).To(HaveValue(Equal(4)))
	})

	It("keeps the base list's filters", func() {
		Expect(keys(values("tracks/facets/release?filter=year:1969"))).To(Equal([]string{"al-ar"}))
		Expect(keys(values("tracks/facets/release?listQ=yesterday"))).To(Equal([]string{"al-help"}))
	})

	It("counts within the filtered list in conjunctive mode", func() {
		page := values("tracks/facets/genres?filter=genres.name:Rock&facetMode=conjunctive")
		Expect(labels(page)).To(Equal([]string{"Rock", "Pop"}))
		Expect(slice.Map(page.Items, func(v FacetValue) int { return v.Count })).To(Equal([]int{5, 1}))
	})

	It("marks a selected value without adding it to another page", func() {
		pop := model.NewTag("genre", "Pop").ID
		page := values("tracks/facets/genres?filter=genres.id:" + pop + "&limit=1")
		Expect(labels(page)).To(Equal([]string{"Rock"}))
		Expect(page.Items[0].Selected).To(HaveValue(BeFalse()))
		page = values("tracks/facets/genres?filter=genres.id:" + pop + "&offset=1")
		Expect(labels(page)).To(Equal([]string{"Pop"}))
		Expect(page.Items[0].Selected).To(HaveValue(BeTrue()))
	})

	It("returns null total with total=false", func() {
		page := values("tracks/facets/release?total=false")
		Expect(page.Total).To(BeNil())
		Expect(page.Items).To(HaveLen(4))
	})

	It("leaves the unknown album out of the release list's values", func() {
		page := values("releases/facets/library")
		Expect(slice.Map(page.Items, func(v FacetValue) int { return v.Count })).To(Equal([]int{3, 1}))
	})

	It("pages the values of an artist field", func() {
		creditReleaseArtists()
		Expect(labels(values("artists/facets/name?granularity=letter&sort=label"))).To(Equal([]string{"A", "B", "Q"}))
	})

	It("orders release values by the releases' year", func() {
		Expect(keys(values("tracks/facets/release?sort=year"))).To(Equal([]string{"al-help", "al-ar", "al-gh1", "al-gh2"}))
	})

	It("orders release values by the releases' added time", func() {
		for id, month := range map[string]int{"al-help": 1, "al-gh2": 2, "al-ar": 3, "al-gh1": 4} {
			added := time.Date(2026, time.Month(month), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
			_, err := db.Db().ExecContext(ctx, "UPDATE album SET created_at = ? WHERE id = ?", added, id)
			Expect(err).ToNot(HaveOccurred())
		}
		Expect(keys(values("tracks/facets/release?sort=-addedAt"))).To(Equal([]string{"al-gh1", "al-ar", "al-gh2", "al-help"}))
	})

	DescribeTable("answers every release sort key without a server error", func(key string) {
		Expect(values("tracks/facets/release?sort=" + key).Items).To(HaveLen(4))
	},
		Entry(nil, "name"), Entry(nil, "-displayArtist"), Entry(nil, "artists.name"), Entry(nil, "year"),
		Entry(nil, "trackCount"), Entry(nil, "duration"), Entry(nil, "size"), Entry(nil, "addedAt"),
		Entry(nil, "updatedAt"), Entry(nil, "genres.name"), Entry(nil, "tags.releasetype"),
		Entry(nil, "participants.composer.name"), Entry(nil, "-year,name"),
	)

	DescribeTable("rejects bad facet requests", func(path, field string) {
		expectValidationError(api.call(http.MethodGet, "/api/v1/"+path, grant, nil), field)
	},
		Entry("an unknown field", "tracks/facets/lyrics", "field"),
		Entry("a field with a granularity", "tracks/facets/year:decade", "field"),
		Entry("a granularity the field lacks", "tracks/facets/year?granularity=letter", "granularity"),
		Entry("a list sort the field does not lead", "tracks/facets/year?sort=list&listSort=title", "listSort"),
		Entry("an unknown list sort key", "tracks/facets/year?sort=list&listSort=nope", "listSort"),
		Entry("a list sort without sort=list", "tracks/facets/year?listSort=year", "listSort"),
		Entry("a name key after the first list sort key", "tracks/facets/genres?sort=list&listSort=title,genres.name", "listSort"),
		Entry("list order with a label search", "tracks/facets/year?sort=list&listSort=year&q=19", "q"),
		Entry("an item of a field with no entity", "tracks/facets/year?item=true", "item"),
		Entry("include without item", "tracks/facets/release?include=dates", "include"),
		Entry("an include the item lacks", "tracks/facets/release?item=true&include=audio", "include"),
		Entry("an artist sort key that needs the artist's stats", "tracks/facets/releaseArtists?sort=trackCount", "sort"),
		Entry("a ref sort key on a field with no entity", "tracks/facets/genres?sort=name", "sort"),
		Entry("a random ref order", "tracks/facets/release?sort=random", "sort"),
		Entry("an unknown sort", "tracks/facets/year?sort=year", "sort"),
	)

	It("requires the read scope", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/facets/release", api.login([]string{}).Secret, nil)
		Expect(w.Code).To(Equal(http.StatusForbidden))
	})
})
