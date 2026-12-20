package apiv1

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Grouped API lists", func() {
	var ctx context.Context
	var api testClient
	var grant string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
	})
	tracks := func(query string) TrackList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page TrackList
		decodeJSON(w, &page)
		return page
	}
	ids := func(page TrackList) []string {
		return slice.Map(page.Items, func(t Track) string { return t.Id })
	}

	It("returns complete nested counts and absolute offsets across pages of expanded genres", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Year: 1992, Duration: 2, Tags: model.Tags{"genre": {"Jazz", "Rock", "Rock"}}},
			model.MediaFile{ID: "b", Year: 1992, Duration: 3, Tags: model.Tags{"genre": {"Jazz"}}},
			model.MediaFile{ID: "c", Year: 2001, Duration: 5, Tags: model.Tags{"genre": {"Jazz"}}},
			model.MediaFile{ID: "d", Duration: 7},
		)
		const query = "sections=genres,year&sort=genres.name,-year&index=genres&stats=duration,year"
		all := tracks(query)
		Expect(ids(all)).To(Equal([]string{"d", "c", "a", "b", "a"}))
		Expect(all.Total).To(HaveValue(Equal(5)))
		Expect(all.ExpandedBy).To(HaveValue(Equal("genres")))
		Expect((*all.Sections)[0].Label).To(BeNil())
		Expect((*all.Stats)["duration"].Sum).To(HaveValue(Equal(17.0)))
		Expect((*all.Stats)["year"].Min).To(Equal(1992.0))
		page := tracks(query + "&offset=3&limit=2")
		Expect(ids(page)).To(Equal([]string{"b", "a"}))
		Expect(page.Index.Buckets).To(HaveLen(3))
		Expect(*page.Sections).To(HaveLen(2))
		jazz := (*page.Sections)[0]
		Expect(jazz.Ref.Name).To(Equal("Jazz"))
		Expect(jazz.Offset).To(HaveValue(Equal(1)))
		Expect(jazz.Count).To(Equal(3))
		Expect(*jazz.Sections).To(HaveExactElements(SatisfyAll(HaveField("Value", 1992.0), HaveField("Offset", HaveValue(Equal(2))), HaveField("Count", 2))))
		Expect((*page.Sections)[1].Offset).To(HaveValue(Equal(4)))
	})

	It("expands and indexes only credits matching the requested instrument", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "a", Name: "Ada"}, model.Artist{ID: "b", Name: "Ben"})
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "duet", Participants: model.Participants{
			model.RolePerformer: {{ID: "a", Name: "Ada", SubRole: "Guitar"}, {ID: "b", Name: "Ben", SubRole: "Piano"}},
		}})
		page := tracks("filter=participants.performer.subRole:startsWith:pia&sections=participants.performer&index=participants.performer")
		Expect(ids(page)).To(Equal([]string{"duet"}))
		Expect(page.Total).To(HaveValue(Equal(1)))
		Expect(*page.Sections).To(HaveExactElements(HaveField("Key", "b")))
		Expect(page.Index.Buckets).To(HaveExactElements(SatisfyAll(HaveField("Key", "b"), HaveField("Offset", HaveValue(Equal(0))))))
	})

	It("orders tracks inside an expanded section without sorting again on their first genre", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "Zoo", OrderTitle: "zoo", Tags: model.Tags{"genre": {"Jazz", "Rock"}}},
			model.MediaFile{ID: "b", Title: "Ash", OrderTitle: "ash", Tags: model.Tags{"genre": {"Rock"}}},
		)
		page := tracks("sections=genres&sort=genres.name,title")
		Expect(ids(page)).To(Equal([]string{"a", "b", "a"}))
	})

	It("preserves descending release order when only the first page asks for an index", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", AlbumID: "r1", Album: "Twin", OrderAlbumName: "twin"},
			model.MediaFile{ID: "b", AlbumID: "r2", Album: "Twin", OrderAlbumName: "twin"},
		)
		first := tracks("sort=-release.name&index=release&limit=1")
		second := tracks("sort=-release.name&offset=1&limit=1")
		Expect(first.Index.Buckets).To(HaveExactElements(HaveField("Key", "r2"), HaveField("Key", "r1")))
		Expect(append(ids(first), ids(second)...)).To(Equal([]string{"b", "a"}))
	})

	It("caps the index at 500 buckets and pages the rest through the list order", func() {
		files := make(model.MediaFiles, 501)
		for i := range files {
			files[i] = model.MediaFile{ID: strconv.Itoa(i), Year: 1000 + i}
		}
		persistencetest.PutMediaFiles(ctx, realDS, files...)
		p := tracks("index=year&sort=year&limit=0")
		Expect(p.Index.HasMore).To(BeTrue())
		Expect(p.Index.Buckets).To(HaveLen(500))
		Expect(p.Index.Buckets[499].Value).To(Equal(1499.0))
		w := api.call(http.MethodGet, "/api/v1/tracks/facets/year?sort=list&listSort=year&offset=500", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page FacetValueList
		decodeJSON(w, &page)
		Expect(page.Total).To(HaveValue(Equal(501)))
		Expect(page.Items).To(HaveExactElements(SatisfyAll(HaveField("Value", 1500.0), HaveField("Offset", HaveValue(Equal(500))))))
	})

	It("keeps same-name releases separate and sorts them by release year with disc and track ties", func() {
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "r1", Name: "Same", MaxYear: 1983}, model.Album{ID: "r2", Name: "Same", MaxYear: 2024})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Album: "Same", AlbumID: "r1", TrackNumber: 2},
			model.MediaFile{ID: "b", Album: "Same", AlbumID: "r2", TrackNumber: 1},
			model.MediaFile{ID: "c", Album: "Same", AlbumID: "r1", TrackNumber: 1},
			model.MediaFile{ID: "d", Album: consts.UnknownAlbum, AlbumID: "un"},
		)
		const order = "sort=-release.year,release.name,trackNumber"
		Expect(ids(tracks(order))).To(Equal([]string{"b", "c", "a", "d"}))
		page := tracks(order + "&sections=release&index=release")
		Expect(ids(page)).To(Equal([]string{"b", "c", "a", "d"}))
		Expect(page.Index.Buckets).To(HaveExactElements(HaveField("Key", "r2"), HaveField("Key", "r1"), HaveField("Label", BeNil())))
		Expect((*page.Sections)[1].Filter).To(HaveValue(Equal("release.id:r1")))
	})

	It("keeps tracks without release tags together even when their placeholder albums have different years", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "p1", Name: consts.UnknownAlbum, MaxYear: 1980},
			model.Album{ID: "r", Name: "Live", MaxYear: 2000},
			model.Album{ID: "p2", Name: consts.UnknownAlbum, MaxYear: 2020})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", AlbumID: "p1", Album: consts.UnknownAlbum},
			model.MediaFile{ID: "b", AlbumID: "r", Album: "Live"},
			model.MediaFile{ID: "c", AlbumID: "p2", Album: consts.UnknownAlbum})
		page := tracks("sections=release&sort=release.year")
		Expect(*page.Sections).To(HaveExactElements(
			SatisfyAll(HaveField("Label", BeNil()), HaveField("Count", 2)),
			SatisfyAll(HaveField("Key", "r"), HaveField("Offset", HaveValue(Equal(2))))))
		Expect(ids(tracks("sort=release.year"))).To(Equal([]string{"a", "c", "b"}))
	})

	It("keeps indexes and statistics within the matching visible tracks with no page requested", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Year: 1991, Duration: 4}, model.MediaFile{ID: "b", Year: 1995, Duration: 5},
			model.MediaFile{ID: "c", Year: 2005, Duration: 2}, model.MediaFile{ID: "d", Year: 2010, LibraryID: 2, Duration: 30},
			model.MediaFile{ID: "e", Year: 1990, Missing: true}, model.MediaFile{ID: "f", Year: 1980},
		)
		grant = defaultLibraryUserGrant(ctx, api)
		page := tracks("sort=-year&filter=year:gte:1990&limit=0&index=year:decade&sections=year:decade,year&stats=duration&facets=year:decade&facetMode=conjunctive")
		Expect(page.Items).To(BeEmpty())
		Expect(page.Total).To(HaveValue(Equal(3)))
		Expect(page.Sections).To(HaveValue(BeEmpty()))
		Expect(page.Index.Buckets).To(HaveExactElements(HaveField("Label", HaveValue(Equal("2000s"))), SatisfyAll(HaveField("Offset", HaveValue(Equal(1))), HaveField("Count", 2), HaveField("Filter", HaveValue(Equal("year:between:1990,1999"))))))
		Expect((*page.Stats)["duration"].Sum).To(HaveValue(Equal(11.0)))
		Expect((*page.Facets)["year:decade"].TotalValues).To(Equal(2))
	})

	It("pins the codec selected by a mixed-case filter beyond the facet limit", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Codec: "flac"},
			model.MediaFile{ID: "b", Codec: "mp3"},
			model.MediaFile{ID: "c", Codec: "mp3"})
		page := tracks("filter=audio.codec:FlAc&facets=audio.codec&facetLimit=1")
		Expect(ids(page)).To(Equal([]string{"a"}))
		Expect((*page.Facets)["audio.codec"].Buckets).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "mp3"), HaveField("Selected", HaveValue(BeFalse()))),
			SatisfyAll(HaveField("Key", "flac"), HaveField("Selected", HaveValue(BeTrue())))))
	})

	It("uses the sorted initials and gives separate non-letter ranges unique keys", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "a", Name: "1"}, model.Album{ID: "b", Name: "The Band", OrderAlbumName: "band"},
			model.Album{ID: "c", Name: "Blue"}, model.Album{ID: "d", Name: "静寂"}, model.Album{ID: "e", Name: consts.UnknownAlbum})
		w := api.call(http.MethodGet, "/api/v1/releases?index=name:letter&limit=0", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page ReleaseList
		decodeJSON(w, &page)
		b := page.Index.Buckets
		Expect(b).To(HaveLen(3))
		Expect(b[0].Key).ToNot(Equal(b[2].Key))
		Expect(*b[0].Label + *b[1].Label + *b[2].Label).To(Equal("#B#"))
		Expect(b[1].Count).To(Equal(2))
		Expect(b[1].Filter).To(BeNil())
	})

	It("aggregates filtered artist credit counts once per artist across libraries", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "a", Name: "Ann", OrderArtistName: "ann"}, model.Artist{ID: "b", Name: "Bob", OrderArtistName: "bob"})
		Expect(realDS.Library().AddArtist(ctx, 2, "a")).To(Succeed())
		for _, lib := range []int{1, 2} {
			persistencetest.SetArtistStats(ctx, lib, map[model.Role]model.ArtistStats{model.RoleComposer: {SongCount: 2}}, "a")
		}
		w := api.call(http.MethodGet, "/api/v1/artists?filter=roles:composer&sections=name:letter&stats=trackCount&include=trackCount", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page ArtistList
		decodeJSON(w, &page)
		Expect(page.Items).To(HaveExactElements(HaveField("TrackCount", HaveValue(Equal(4)))))
		Expect((*page.Stats)["trackCount"].Max).To(Equal(4.0))
		Expect((*page.Sections)[0].Count).To(Equal(1))
	})

	It("supplies filters for UTC months and partially tagged recording dates", func() {
		stamp := time.Date(2024, 3, 1, 1, 0, 0, 0, time.FixedZone("east", 7200))
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "t", UpdatedAt: stamp, Date: "1992-05"}, model.MediaFile{ID: "u", UpdatedAt: stamp, Date: "1992"})
		p := tracks("limit=0&index=updatedAt:month&sort=updatedAt&facets=dates.recordingDate:year&stats=updatedAt")
		Expect(p.Index.Buckets[0].Filter).To(HaveValue(Equal("updatedAt:between:2024-02-01,2024-02-29T23:59:59.999Z")))
		Expect((*p.Stats)["updatedAt"].Min).To(Equal("2024-02-29T23:00:00.000Z"))
		b := (*p.Facets)["dates.recordingDate:year"].Buckets[0]
		Expect(ids(tracks("sort=dates.recordingDate&filter=" + *b.Filter))).To(Equal([]string{"u", "t"}))
	})

	DescribeTable("rejects invalid grouping combinations", func(query, field string) {
		expectValidationError(api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil), field)
	},
		Entry("random positions", "sort=random&sections=year", "sections"),
		Entry("two expansions", "sections=genres,artists", "sections"),
		Entry("non-leading sort", "sections=year&sort=title,year", "sections"),
		Entry("split nested groups", "sections=year:decade,genres", "sections"),
		Entry("unexpanded index", "index=genres&sort=genres.name", "index"),
		Entry("different first field", "sections=year&index=title", "index"),
		Entry("missing statistic", "stats=title", "stats"),
		Entry("wrong granularity", "facets=year:month", "facets"),
	)
})
