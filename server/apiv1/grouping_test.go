package apiv1

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Grouped API lists", func() {
	var ctx context.Context
	var api testClient
	var grant string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS, nil)}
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

	DescribeTable("keeps the missing artist between its neighbors in the index", func(before, missing, after string) {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "first", OrderTitle: "a", Artist: before, OrderArtistName: str.SanitizeFieldForSortingNoArticle(before)},
			model.MediaFile{ID: "missing", OrderTitle: "b", Artist: consts.UnknownArtist, OrderArtistName: str.SanitizeFieldForSortingNoArticle(missing)},
			model.MediaFile{ID: "last", OrderTitle: "c", Artist: after, OrderArtistName: str.SanitizeFieldForSortingNoArticle(after)})

		const query = "sections=displayArtist:letter&index=displayArtist:letter"
		for _, sort := range []string{"", "&sort=-displayArtist"} {
			page := tracks(query + sort)
			Expect(page.Index.Buckets).To(HaveLen(3))
			b := page.Index.Buckets[1]
			Expect(b.Label).To(BeNil())
			Expect(b.Offset).To(HaveValue(Equal(1)))
			Expect(b.Count).To(Equal(1))
			Expect(page.Items[*b.Offset].Id).To(Equal("missing"))
			Expect(*page.Sections).To(Equal(*tracks("sections=displayArtist:letter" + sort).Sections))
		}
	},
		Entry("between non-letter names", "1st Band", consts.UnknownArtist, "_Band"),
		Entry("inside a letter with a custom sort key", "Ada", "alice", "Amy"),
		Entry("when names share a sort key", "Alice", "alice", "Alice"),
	)

	It("sends null for a bucket's missing value and ref, and for min and max with no value", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "Alpha", OrderTitle: "alpha", AlbumID: "r", Album: "Rec", Year: 1990, Duration: 60})
		body := func(query string) map[string]any {
			GinkgoHelper()
			w := api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil)
			Expect(w.Code).To(Equal(200), w.Body.String())
			return bodyMap(w)
		}
		Expect(body("sections=release")["sections"]).To(HaveEach(HaveKeyWithValue("value", BeNil())))
		Expect(body("sections=year:decade")["sections"]).To(HaveEach(HaveKeyWithValue("ref", BeNil())))
		Expect(body("sections=title:letter")["sections"]).To(HaveEach(And(HaveKeyWithValue("value", BeNil()),
			HaveKeyWithValue("ref", BeNil()))))
		Expect(body("limit=0&stats=year,duration&filter=year:2099")["stats"]).To(Equal(map[string]any{
			"year":     map[string]any{"min": nil, "max": nil},
			"duration": map[string]any{"sum": 0.0, "min": nil, "max": nil},
		}))
	})

	It("keeps adjacent non-letter titles in the same section when an index is requested", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "first", Title: "1st", OrderTitle: "1st"},
			model.MediaFile{ID: "second", Title: "静寂", OrderTitle: "静寂"})

		plain := tracks("sections=title:letter")
		indexed := tracks("sections=title:letter&index=title:letter")
		Expect(ids(plain)).To(Equal([]string{"first", "second"}))
		Expect(ids(indexed)).To(Equal(ids(plain)))
		Expect(*plain.Sections).To(HaveExactElements(SatisfyAll(HaveField("Count", 2), HaveField("Label", HaveValue(Equal("#"))))))
		Expect(*indexed.Sections).To(Equal(*plain.Sections))
	})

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

	It("keeps items in their indexed year sections when the section field is implicit", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "b", Title: "Beta", OrderTitle: "beta", Year: 1994},
			model.MediaFile{ID: "a", Title: "Alpha", OrderTitle: "alpha", Year: 2001},
			model.MediaFile{ID: "z", Title: "Zulu", OrderTitle: "zulu", Year: 1994})

		page := tracks("sections=year&index=year&limit=2")
		Expect(ids(page)).To(Equal([]string{"b", "z"}))
		Expect(*page.Sections).To(HaveExactElements(SatisfyAll(HaveField("Key", "1994"), HaveField("Count", 2))))
		Expect(page.Index.Buckets[1].Offset).To(HaveValue(Equal(2)))
	})

	It("sorts titles within indexed decades across a page boundary", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "Alpha", OrderTitle: "alpha", Year: 1992},
			model.MediaFile{ID: "b", Title: "Beta", OrderTitle: "beta", Year: 1992},
			model.MediaFile{ID: "z", Title: "Zulu", OrderTitle: "zulu", Year: 2001})

		page := tracks("sections=year:decade&index=year:decade&sort=-title&offset=1&limit=2")
		Expect(ids(page)).To(Equal([]string{"a", "z"}))
		Expect(*page.Sections).To(HaveExactElements(HaveField("Key", "1990"), HaveField("Key", "2000")))
	})

	It("puts only tracks without visible performers in the empty section", func() {
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: "ada", Name: "Ada"}, model.Artist{ID: "alias", Name: consts.UnknownArtist})
		hidden := model.Participant{ID: "alias", Name: consts.UnknownArtist}
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "duet", Participants: model.Participants{model.RolePerformer: {hidden, {ID: "ada", Name: "Ada"}}}},
			model.MediaFile{ID: "solo", Participants: model.Participants{model.RolePerformer: {hidden}}})

		page := tracks("sections=participants.performer&index=participants.performer")
		Expect(ids(page)).To(Equal([]string{"solo", "duet"}))
		Expect(page.Total).To(HaveValue(Equal(2)))
		Expect(*page.Sections).To(HaveExactElements(HaveField("Label", BeNil()), HaveField("Key", "ada")))
		Expect(page.Index.Buckets[1].Offset).To(HaveValue(Equal(1)))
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

	DescribeTable("orders artist groups by equivalent sort keys", func(query string) {
		for _, credit := range []model.Participant{{ID: "a", Name: "Ada"}, {ID: "b", Name: "Ben"}} {
			persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: credit.ID, Name: credit.Name})
			persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{
				ID: credit.ID, Artist: credit.Name, OrderArtistName: credit.Name,
				Participants: model.Participants{model.RoleArtist: {credit}, model.RoleAlbumArtist: {credit}},
			})
		}
		page := tracks(query)
		Expect(ids(page)).To(Equal([]string{"b", "a"}))
		Expect(page.Index.Buckets).To(HaveExactElements(HaveField("Label", HaveValue(Equal("Ben"))), HaveField("Label", HaveValue(Equal("Ada")))))
	},
		Entry("track artists", "sections=artists&index=artists&sort=-participants.artist.name"),
		Entry("release artists", "sections=participants.releaseartist&index=participants.releaseartist&sort=-releaseArtists.name"),
		Entry("display artist", "index=displayArtist&sort=-artists.name"),
	)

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
		Expect((*page.Facets)["year:decade"].Total).To(Equal(2))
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

	It("indexes titles by letter in both directions within the user's libraries", func() {
		track := func(id, title string, library int, missing bool) model.MediaFile {
			return model.MediaFile{ID: id, Title: title, OrderTitle: title, LibraryID: library, Missing: missing}
		}
		persistencetest.PutMediaFiles(ctx, realDS,
			track("empty", "", 1, false), track("digit", "1st", 1, false), track("symbol", "_x", 1, false),
			track("a", "alpha", 1, false), track("hidden", "beta", 2, false), track("missing", "cat", 1, true),
			track("Z", "Zed", 1, false), track("z", "zulu", 1, false), track("brace", "{", 1, false), track("accent", "éclair", 1, false))
		bucket := func(label *string, offset, count int) any {
			return SatisfyAll(HaveField("Label", Equal(label)), HaveField("Offset", HaveValue(Equal(offset))), HaveField("Count", count))
		}

		Expect(tracks("index=title:letter&limit=0").Index.Buckets).To(HaveExactElements(
			bucket(nil, 0, 1), bucket(new("#"), 1, 2), bucket(new("A"), 3, 1), bucket(new("B"), 4, 1), bucket(new("Z"), 5, 2), bucket(new("#"), 7, 2)))

		grant = defaultLibraryUserGrant(ctx, api)
		page := tracks("index=title:letter&sort=-title")
		Expect(ids(page)).To(Equal([]string{"accent", "brace", "z", "Z", "a", "symbol", "digit", "empty"}))
		Expect(page.Index.Buckets).To(HaveExactElements(
			bucket(new("#"), 0, 2), bucket(new("Z"), 2, 2), bucket(new("A"), 4, 1), bucket(new("#"), 5, 2), bucket(nil, 7, 1)))
	})

	It("counts only the composers and genres of the user's libraries", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "c1", Name: "Bach"}, model.Artist{ID: "c2", Name: "Holst"})
		for library, composer := range map[int]model.Participant{1: {ID: "c1", Name: "Bach"}, 2: {ID: "c2", Name: "Holst"}} {
			persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: composer.ID + "-track", LibraryID: library,
				Tags: model.Tags{"genre": {"By " + composer.Name}}, Participants: model.Participants{model.RoleComposer: {composer}}})
		}
		grant = defaultLibraryUserGrant(ctx, api)
		p := tracks("limit=0&facets=participants.composer,genres")
		Expect((*p.Facets)["participants.composer"].Buckets).To(HaveExactElements(SatisfyAll(HaveField("Key", "c1"), HaveField("Count", 1))))
		Expect((*p.Facets)["genres"].Buckets).To(HaveExactElements(SatisfyAll(HaveField("Label", HaveValue(Equal("By Bach"))), HaveField("Count", 1))))
	})

	It("indexes titles by their sort tag when the server prefers sort tags", func() {
		conf.Update(func(c *conf.Options) { c.PreferSortTags = true })
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "tagged", Title: "Alpha", OrderTitle: "alpha", SortTitle: "Zeta"},
			model.MediaFile{ID: "plain", Title: "Beta", OrderTitle: "beta"})
		Expect(tracks("index=title:letter&limit=0").Index.Buckets).To(HaveExactElements(
			HaveField("Label", HaveValue(Equal("B"))), HaveField("Label", HaveValue(Equal("Z")))))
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

	It("excludes missing tracks from unfiltered facets, multi-field stats, and covering-index jumps", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "c1", Name: "Bach"})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "Alpha", OrderTitle: "alpha", Year: 1995, Duration: 10, Size: 100, Codec: "flac", Channels: 2,
				Tags: model.Tags{"genre": {"Rock"}}, Participants: model.Participants{model.RoleComposer: {{ID: "c1", Name: "Bach"}}}},
			model.MediaFile{ID: "m", Title: "Missing", OrderTitle: "missing", Year: 1985, Duration: 90, Size: 900, Codec: "mp3", Channels: 6, Missing: true,
				Tags: model.Tags{"genre": {"Rock", "Ghost"}}, Participants: model.Participants{model.RoleComposer: {{ID: "c1", Name: "Bach"}}}},
		)
		p := tracks("limit=0&stats=duration,year,file.size&facets=genres,audio.codec,audio.channels,year:decade,participants.composer&index=title:letter")
		Expect(p.Total).To(HaveValue(Equal(1)))
		Expect((*p.Stats)["duration"].Sum).To(HaveValue(Equal(10.0)))
		Expect((*p.Stats)["year"].Min).To(Equal(1995.0))
		Expect((*p.Stats)["file.size"].Max).To(Equal(100.0))
		Expect((*p.Facets)["genres"].Total).To(Equal(1))
		Expect((*p.Facets)["genres"].Buckets).To(HaveExactElements(SatisfyAll(HaveField("Count", 1), HaveField("Label", HaveValue(Equal("Rock"))))))
		Expect((*p.Facets)["audio.codec"].Buckets).To(HaveExactElements(SatisfyAll(HaveField("Key", "flac"), HaveField("Count", 1))))
		Expect((*p.Facets)["audio.channels"].Buckets).To(HaveExactElements(SatisfyAll(HaveField("Key", "2"), HaveField("Count", 1))))
		Expect((*p.Facets)["year:decade"].Total).To(Equal(1))
		Expect((*p.Facets)["participants.composer"].Buckets).To(HaveExactElements(HaveField("Count", 1)))
		Expect(p.Index.Buckets).To(HaveExactElements(SatisfyAll(HaveField("Key", "A"), HaveField("Count", 1))))

		missing := tracks("limit=0&stats=duration&facets=audio.codec&filter=missing:true")
		Expect((*missing.Stats)["duration"].Sum).To(HaveValue(Equal(90.0)))
		Expect((*missing.Facets)["audio.codec"].Buckets).To(HaveExactElements(SatisfyAll(HaveField("Key", "mp3"), HaveField("Count", 1))))

		w := api.call(http.MethodGet, "/api/v1/tracks/facets/genres?offset=9", grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		Expect(bodyMap(w)).To(HaveKeyWithValue("total", 1.0))
	})

	It("reconstructs exact section counts and offsets on deep pages past offset 500", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "r1", Name: "Alpha"},
			model.Album{ID: "r2", Name: "Beta"},
			model.Album{ID: "r3", Name: "Gamma"})
		files := make(model.MediaFiles, 0, 507)
		for i := range 502 {
			files = append(files, model.MediaFile{ID: "a" + strconv.Itoa(i), AlbumID: "r1", Album: "Alpha", OrderAlbumName: "alpha", Title: "T", OrderTitle: "t"})
		}
		for i := range 3 {
			files = append(files, model.MediaFile{ID: "b" + strconv.Itoa(i), AlbumID: "r2", Album: "Beta", OrderAlbumName: "beta", Title: "T", OrderTitle: "t"})
		}
		for i := range 2 {
			files = append(files, model.MediaFile{ID: "c" + strconv.Itoa(i), AlbumID: "r3", Album: "Gamma", OrderAlbumName: "gamma", Title: "T", OrderTitle: "t"})
		}
		persistencetest.PutMediaFiles(ctx, realDS, files...)

		// Multi-section boundary page: crosses from r1 into r2.
		p := tracks("sections=release&offset=501&limit=3")
		Expect(p.Total).To(HaveValue(Equal(507)))
		Expect(p.Items).To(HaveLen(3))
		Expect(*p.Sections).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "r1"), HaveField("Offset", HaveValue(Equal(0))), HaveField("Count", 502)),
			SatisfyAll(HaveField("Key", "r2"), HaveField("Offset", HaveValue(Equal(502))), HaveField("Count", 3)),
		))

		// Single-section full page fallback: stays entirely within r1.
		within := tracks("sections=release&offset=501&limit=1")
		Expect(within.Total).To(HaveValue(Equal(507)))
		Expect(*within.Sections).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "r1"), HaveField("Offset", HaveValue(Equal(0))), HaveField("Count", 502)),
		))
	})

	It("stops streaming after 500 release index buckets while keeping sections and total accurate", func() {
		const releases = 510
		albums := make([]model.Album, releases)
		files := make(model.MediaFiles, releases)
		for i := range albums {
			name := "Album " + strconv.Itoa(1000+i)
			id := "r" + strconv.Itoa(i)
			albums[i] = model.Album{ID: id, Name: name}
			files[i] = model.MediaFile{ID: "t" + strconv.Itoa(i), AlbumID: id, Album: name, OrderAlbumName: name}
		}
		persistencetest.PutAlbums(ctx, realDS, albums...)
		persistencetest.PutMediaFiles(ctx, realDS, files...)

		rowsRead := 0
		api.router = New(persistencetest.Stub(realDS, persistencetest.Repos{
			MediaFile: func(repo model.MediaFileRepository) model.MediaFileRepository {
				return countingPositionRepo{MediaFileRepository: repo, rowsRead: &rowsRead}
			},
		}), nil)
		p := tracks("sections=release&index=release&limit=2")
		// The next release proves there are more buckets. One further row can establish the section boundary.
		Expect(rowsRead).To(BeElementOf(501, 502))
		Expect(p.Total).To(HaveValue(Equal(releases)))
		Expect(p.Index.HasMore).To(BeTrue())
		Expect(p.Index.Buckets).To(HaveLen(500))
		Expect(*p.Sections).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "r0"), HaveField("Offset", HaveValue(Equal(0))), HaveField("Count", 1)),
			SatisfyAll(HaveField("Key", "r1"), HaveField("Offset", HaveValue(Equal(1))), HaveField("Count", 1)),
		))
	})

	It("reuses complete letter index buckets for matching single-level sections", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "t1", Title: "1st", OrderTitle: "1st"},
			model.MediaFile{ID: "t2", Title: "Alpha", OrderTitle: "alpha"},
			model.MediaFile{ID: "t3", Title: "Beta", OrderTitle: "beta"},
			model.MediaFile{ID: "t4", Title: "静寂", OrderTitle: "静寂"},
		)
		p := tracks("sections=title:letter&index=title:letter&offset=1&limit=2")
		Expect(p.Total).To(HaveValue(Equal(4)))
		Expect(ids(p)).To(Equal([]string{"t2", "t3"}))
		Expect(p.Index.Buckets).To(HaveLen(4))
		Expect(*p.Sections).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "A"), HaveField("Offset", HaveValue(Equal(1))), HaveField("Count", 1)),
			SatisfyAll(HaveField("Key", "B"), HaveField("Offset", HaveValue(Equal(2))), HaveField("Count", 1)),
		))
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

type countingPositionRepo struct {
	model.MediaFileRepository
	rowsRead *int
}

func (r countingPositionRepo) PositionsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.GroupField) (criteria.Positions, error) {
	positions, err := r.MediaFileRepository.PositionsByCriteria(ctx, c, fields)
	if err != nil {
		return positions, err
	}
	rows := positions.Rows
	positions.Rows = func(yield func(criteria.Position, error) bool) {
		rows(func(row criteria.Position, err error) bool {
			*r.rowsRead++
			return yield(row, err)
		})
	}
	return positions, nil
}
