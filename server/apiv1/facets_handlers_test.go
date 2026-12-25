package apiv1

import (
	"context"
	"net/http"
	"net/url"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("API facet values", func() {
	var ctx context.Context
	var api testClient
	var grant string
	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS, nil)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
	})
	get := func(path string) FacetValueList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/"+path, grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page FacetValueList
		decodeJSON(w, &page)
		return page
	}

	It("keeps accented labels on the same facet page after a disjunctive selection", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "echo", Title: "Écho", OrderTitle: "echo"},
			model.MediaFile{ID: "toi", Title: "à toi", OrderTitle: "a toi"})

		const query = "tracks/facets/title?sort=label&limit=1"
		before := get(query)
		after := get(query + "&listFilter=" + url.QueryEscape("title:Écho"))
		Expect(before.Total).To(HaveValue(Equal(2)))
		Expect(after.Total).To(HaveValue(Equal(2)))
		Expect(before.Items[0].Label).To(HaveValue(Equal("Écho")))
		Expect(after.Items[0].Label).To(Equal(before.Items[0].Label))
	})

	It("selects title initials by the stored sort keys, including custom sort tags", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "echo", Title: "Écho", OrderTitle: "echo"},
			model.MediaFile{ID: "custom", Title: "Song", OrderTitle: "zulu"},
			model.MediaFile{ID: "other", Title: "1999", OrderTitle: "1999"})
		const query = "tracks/facets/title?granularity=letter&sort=label&listFilter="
		page := get(query + url.QueryEscape("title:in:Écho,Song"))
		Expect(page.Items).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "#"), HaveField("Selected", HaveValue(BeFalse()))),
			SatisfyAll(HaveField("Key", "E"), HaveField("Selected", HaveValue(BeTrue()))),
			SatisfyAll(HaveField("Key", "Z"), HaveField("Selected", HaveValue(BeTrue())))))
	})

	It("resolves selected initials within the requested missing status", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "gone", Title: "Lost", OrderTitle: "lost", Missing: true},
			model.MediaFile{ID: "here", Title: "Lost", OrderTitle: "zulu"},
			model.MediaFile{ID: "other", Title: "Zoo", OrderTitle: "zoo", Missing: true})

		const query = "tracks/facets/title?granularity=letter&sort=label&listFilter=title:Lost&listFilter=missing:true"
		Expect(get(query).Items).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "L"), HaveField("Count", 1), HaveField("Selected", HaveValue(BeTrue()))),
			SatisfyAll(HaveField("Key", "Z"), HaveField("Count", 1), HaveField("Selected", HaveValue(BeFalse())))))
		Expect(get(query + "&listFilter=missing:false").Items).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "L"), HaveField("Selected", HaveValue(BeTrue()))),
			SatisfyAll(HaveField("Key", "Z"), HaveField("Selected", HaveValue(BeTrue())))))
	})

	It("sorts release references by the release's year and loads extras only for visible items", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "o", Name: "Água", MaxYear: 1970},
			model.Album{ID: "n", Name: "Zebra", MaxYear: 2020, Date: "2020-02"},
			model.Album{ID: "h", Name: "Hidden", MaxYear: 2030, LibraryID: 2})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "One", AlbumID: "o", Album: "Água"},
			model.MediaFile{ID: "b", Title: "One", AlbumID: "n", Album: "Zebra"},
			model.MediaFile{ID: "c", Title: "Two", AlbumID: "n", Album: "Zebra"},
			model.MediaFile{ID: "d", Title: "One", AlbumID: "h", Album: "Hidden", LibraryID: 2})
		grant = defaultLibraryUserGrant(ctx, api)
		page := get("tracks/facets/release?sort=-year&include=item.dates&limit=1&listQ=one")
		Expect(page.Total).To(HaveValue(Equal(2)))
		Expect(page.Items).To(HaveExactElements(SatisfyAll(HaveField("Key", "n"), HaveField("Count", 1), HaveField("Offset", BeNil()))))
		Expect(page.Items[0].Item).NotTo(BeNil())
		release, err := page.Items[0].Item.AsRelease()
		Expect(err).ToNot(HaveOccurred())
		Expect(release.Id).To(Equal("n"))
		Expect(**release.Dates.RecordingDate).To(Equal("2020-02"))
		Expect(get("tracks/facets/release?q=agu").Items).To(HaveExactElements(HaveField("Key", "o")))
	})

	It("pages the expanded jump map using all filters and absolute offsets", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{"mood": {"Moody", "Bright", "Moody"}}},
			model.MediaFile{ID: "b", Tags: model.Tags{"mood": {"Moody"}}},
			model.MediaFile{ID: "c", Tags: model.Tags{"mood": {"Bright"}}})
		page := get("tracks/facets/tags.mood?sort=list&listSort=-tags.mood&listFilter=tags.mood:Moody&offset=1&total=false")
		Expect(page.Total).To(BeNil())
		Expect(page.Items).To(HaveExactElements(SatisfyAll(HaveField("Label", HaveValue(Equal("Bright"))), HaveField("Count", 1), HaveField("Offset", HaveValue(Equal(2))))))
	})

	It("orders generated decade labels before paging descending facets", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Year: 1987}, model.MediaFile{ID: "b", Year: 2001}, model.MediaFile{ID: "c", Year: 1992},
			model.MediaFile{ID: "d", Year: 999})
		page := get("tracks/facets/year?granularity=decade&sort=-label&limit=2&total=true")
		Expect(page.Total).To(HaveValue(Equal(3)))
		Expect(page.Items).To(HaveExactElements(HaveField("Label", HaveValue(Equal("2000s"))), HaveField("Label", HaveValue(Equal("1990s")))))
	})

	It("keeps track numbers in numeric order when selecting a facet value", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", TrackNumber: 10}, model.MediaFile{ID: "b", TrackNumber: 2})
		const query = "tracks/facets/trackNumber?sort=label"
		for _, suffix := range []string{"", "&listFilter=trackNumber:2", "&listFilter=trackNumber:02", "&listFilter=trackNumber:in:02,7"} {
			page := get(query + suffix)
			Expect(page.Items).To(HaveExactElements(HaveField("Value", 2.0), HaveField("Value", 10.0)))
			Expect(page.Items[0].Selected).To(HaveValue(Equal(suffix != "")))
		}
	})

	It("pages numeric tag labels by value even when they are stored as text", func() {
		const tag = "apiv1score"
		mappings := model.TagMappings()
		mappings[tag] = model.TagConf{Type: model.TagTypeFloat}
		DeferCleanup(func() { delete(mappings, tag) })
		criteria.AddNumericTags([]string{tag})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{tag: {"10.5", "2.5", "15x"}}})

		const query = "tracks/facets/tags.apiv1score?sort="
		Expect(get(query + "label").Items).To(HaveExactElements(HaveField("Value", 2.5), HaveField("Value", 10.5), HaveField("Value", "15x")))
		Expect(get(query + "-label&offset=1&limit=1").Items).To(HaveExactElements(HaveField("Value", 10.5)))
	})

	It("skips null facet values while preserving their positions in the base list", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a"}, model.MediaFile{ID: "b", Year: 1995}, model.MediaFile{ID: "c", Year: 2001})
		page := get("tracks/facets/year?sort=list&listSort=year&limit=1")
		Expect(page.Total).To(HaveValue(Equal(2)))
		Expect(page.Items).To(HaveExactElements(SatisfyAll(HaveField("Value", 1995.0), HaveField("Offset", HaveValue(Equal(1))))))
	})

	It("reports total values past the end of a SQL-paged ref facet and counts distinct list jumps", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "r1", Name: "First", MaxYear: 2020},
			model.Album{ID: "r2", Name: "Second", MaxYear: 2021})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "t1", Title: "Alpha", OrderTitle: "alpha", AlbumID: "r1", Album: "First"},
			model.MediaFile{ID: "t2", Title: "Beta", OrderTitle: "beta", AlbumID: "r2", Album: "Second"},
			model.MediaFile{ID: "t3", Title: "Ghost", OrderTitle: "ghost", AlbumID: "r2", Album: "Second", Missing: true})

		pastEnd := get("tracks/facets/release?sort=-year&offset=5&limit=2")
		Expect(pastEnd.Items).To(BeEmpty())
		Expect(pastEnd.Total).To(HaveValue(Equal(2)))

		jumps := get("tracks/facets/title?sort=list&listSort=title&limit=1")
		Expect(jumps.Total).To(HaveValue(Equal(2)))
		Expect(jumps.Items).To(HaveExactElements(SatisfyAll(HaveField("Key", "alpha"), HaveField("Offset", HaveValue(Equal(0))))))
	})

	It("identifies artist selections through the equivalent participant role", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "a", Name: "Ada"}, model.Artist{ID: "b", Name: "Bea"})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "1", Participants: model.Participants{model.RoleArtist: {{ID: "a", Name: "Ada"}}}},
			model.MediaFile{ID: "2", Participants: model.Participants{model.RoleArtist: {{ID: "b", Name: "Bea"}}}})
		page := get("tracks/facets/participants.artist?listFilter=artists.id:a&sort=label")
		Expect(page.Items).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "a"), HaveField("Selected", HaveValue(BeTrue()))),
			SatisfyAll(HaveField("Key", "b"), HaveField("Selected", HaveValue(BeFalse())))))
	})

	It("keeps the instrument filter and selects only the exact performer name", func() {
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: "a", Name: "Ada"}, model.Artist{ID: "b", Name: "ADA"}, model.Artist{ID: "c", Name: "Bea"})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "1", Participants: model.Participants{model.RolePerformer: {{ID: "a", Name: "Ada", SubRole: "Piano"}}}},
			model.MediaFile{ID: "2", Participants: model.Participants{model.RolePerformer: {{ID: "b", Name: "ADA", SubRole: "Piano"}}}},
			model.MediaFile{ID: "3", Participants: model.Participants{model.RolePerformer: {{ID: "c", Name: "Bea", SubRole: "Guitar"}}}})
		const query = "tracks/facets/participants.performer?listFilter=participants.performer.subRole:Piano&listFilter=participants.performer.name:Ada"
		Expect(get(query).Items).To(ConsistOf(
			SatisfyAll(HaveField("Key", "a"), HaveField("Selected", HaveValue(BeTrue()))),
			SatisfyAll(HaveField("Key", "b"), HaveField("Selected", HaveValue(BeFalse())))))
		Expect(get(query + "&facetMode=conjunctive").Items).To(HaveExactElements(HaveField("Key", "a")))
	})

	It("counts only the performers playing the filtered instrument and pins an unmatched selection at zero", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "a", Name: "Ada"}, model.Artist{ID: "b", Name: "Ben"})
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "duet", Participants: model.Participants{
			model.RolePerformer: {{ID: "a", Name: "Ada", SubRole: "Piano"}, {ID: "b", Name: "Ben", SubRole: "Guitar"}},
		}})
		const piano = "participants.performer.subRole:Piano"
		const field = "participants.performer"
		Expect(get("tracks/facets/" + field + "?listFilter=" + piano).Items).To(HaveExactElements(HaveField("Key", "a")))
		w := api.call(http.MethodGet, "/api/v1/tracks?limit=0&facets="+field+"&filter="+piano+"&filter=participants.performer.id:b", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page TrackList
		decodeJSON(w, &page)
		Expect(page.Total).To(HaveValue(Equal(0)))
		Expect((*page.Facets)[field].Buckets).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "a"), HaveField("Count", 1), HaveField("Selected", HaveValue(BeFalse()))),
			SatisfyAll(HaveField("Key", "b"), HaveField("Count", 0), HaveField("Selected", HaveValue(BeTrue())))))
	})

	It("returns a scalar record label whose filter selects the same tracks regardless of case", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{"recordlabel": {"Blue Note"}}},
			model.MediaFile{ID: "b", Tags: model.Tags{"recordlabel": {"EMI"}}})
		page := get("tracks/facets/tags.recordlabel?listFilter=tags.recordlabel:BLUE+NOTE&sort=label")
		Expect(page.Items).To(HaveLen(2))
		label := page.Items[0]
		Expect(label.Value).To(Equal("Blue Note"))
		Expect(label.Ref).To(BeNil())
		Expect(label.Selected).To(HaveValue(BeTrue()))
		Expect(label.Filter).NotTo(BeNil())
		w := api.call(http.MethodGet, "/api/v1/tracks?filter="+url.QueryEscape(*label.Filter), grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var tracks TrackList
		decodeJSON(w, &tracks)
		Expect(tracks.Items).To(HaveExactElements(HaveField("Id", "a")))
	})

	It("deduplicates performer credits and includes the matching artist", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "ann", Name: "Ann", Biography: "Pianist"})
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "r", Name: "Live", Participants: model.Participants{
			model.RolePerformer: {{ID: "ann", Name: "Ann", SubRole: "Piano"}, {ID: "ann", Name: "Ann", SubRole: "Vocals"}},
		}})
		page := get("releases/facets/participants.performer?include=item.biography")
		Expect(page.Items).To(HaveExactElements(SatisfyAll(HaveField("Count", 1), HaveField("Filter", HaveValue(Equal("participants.performer.id:ann"))))))
		Expect(page.Items[0].Item).NotTo(BeNil())
		artist, err := page.Items[0].Item.AsArtist()
		Expect(err).ToNot(HaveOccurred())
		Expect(**artist.Biography).To(Equal("Pianist"))
	})

	It("sends a null item for a value with none, and no item key without include=item", func() {
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "r", Name: "Rec"})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", AlbumID: "r", Album: "Rec"}, model.MediaFile{ID: "b", AlbumID: "gone", Album: "Gone"})
		items := func(query string) []any {
			GinkgoHelper()
			w := api.call(http.MethodGet, "/api/v1/tracks/facets/release?sort=list&listSort=release.name"+query, grant, nil)
			Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
			return bodyMap(w)["items"].([]any)
		}
		Expect(items("&include=item")).To(ConsistOf(
			And(HaveKeyWithValue("key", "r"), HaveKeyWithValue("item", Not(BeNil()))),
			And(HaveKeyWithValue("key", "gone"), HaveKeyWithValue("item", BeNil()))))
		Expect(items("")).To(HaveEach(Not(HaveKey("item"))))
	})

	It("limits the base list to listIds", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "A", Year: 1969}, model.MediaFile{ID: "b", Title: "B", Year: 1970},
			model.MediaFile{ID: "c", Title: "C", Year: 1971})
		page := get("tracks/facets/year?listIds=a,c&sort=label")
		Expect(page.Items).To(HaveExactElements(HaveField("Value", 1969.0), HaveField("Value", 1971.0)))
	})

	It("filters artist facet labels separately from the base list", func() {
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: "a", Name: "Bob Marley", OrderArtistName: "bob marley"},
			model.Artist{ID: "b", Name: "Bob Dylan", OrderArtistName: "bob dylan"},
			model.Artist{ID: "c", Name: "Amy Marsh", OrderArtistName: "amy marsh"})
		page := get("artists/facets/name?listQ=bob&q=mar")
		Expect(page.Items).To(HaveExactElements(HaveField("Value", "Bob Marley")))
	})

	It("requires read access for facet values", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/facets/year", api.login([]string{}).Secret, nil)
		Expect(w.Code).To(Equal(http.StatusForbidden))
		Expect(decodeProblem(w).Code).To(Equal(ProblemCodeInsufficientScope))
	})

	DescribeTable("validates facet parameters", func(path, field string) {
		expectValidationError(api.call(http.MethodGet, "/api/v1/tracks/facets/"+path, grant, nil), field)
	},
		Entry("unknown field", "bad", "field"),
		Entry("unsupported granularity", "year?granularity=letter", "granularity"),
		Entry("bad base list filter", "year?listFilter=nosuch:1", "listFilter"),
		Entry("scalar items", "year?include=item", "include"),
		Entry("an include outside item", "release?include=dates", "include"),
		Entry("an extra the item lacks", "release?include=item.audio", "include"),
		Entry("non-leading key", "year?sort=list&listSort=title", "listSort"),
		Entry("list search conflicts with positions", "title?sort=list&q=a", "q"),
		Entry("random references", "release?sort=random", "sort"),
	)
})
