package apiv1

import (
	"context"
	"fmt"
	"net/http"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("GET /artists", func() {
	const mbid = "561d854a-6a28-4aa7-8c99-323e6ce46c2a"
	var ctx context.Context
	var api testClient
	var grant string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: "zoe", Name: "Zoe", OrderArtistName: "zoe"},
			model.Artist{ID: "ann", Name: "The Ann Trio", OrderArtistName: "ann trio", SortArtistName: "Ann Trio, The",
				MbzArtistID: mbid, Biography: "Formed in 2001."},
		)
	})

	get := func(path string) map[string]any {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/artists/"+path, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		return bodyMap(w)["item"].(map[string]any)
	}
	list := func(query string) ArtistList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/artists?"+query, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var page ArtistList
		decodeJSON(w, &page)
		return page
	}
	ids := func(page ArtistList) []string {
		return slice.Map(page.Items, func(a Artist) string { return a.Id })
	}

	It("filters by text with q, in the list's order", func() {
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: "x1", Name: "A Lovesick Dawn", OrderArtistName: "a lovesick dawn"},
			model.Artist{ID: "x2", Name: "Love", OrderArtistName: "love"})
		Expect(ids(list("q=love"))).To(Equal([]string{"x1", "x2"}))
		Expect(ids(list("q=love&sort=-name"))).To(Equal([]string{"x2", "x1"}))
	})

	It("indexes artists by letter", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "beatles", Name: "The Beatles", OrderArtistName: "beatles"})
		index := list("index=name:letter&sort=name").Index
		Expect(index).ToNot(BeNil())
		Expect(slice.Map(index.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{"A", "B", "Z"}))
		Expect(slice.Map(index.Buckets, func(b Bucket) int { return *b.Offset })).To(Equal([]int{0, 1, 2}))
	})

	It("counts artists per facet value", func() {
		letters := (*list("facets=name:letter").Facets)["name:letter"]
		Expect(slice.Map(letters.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{"A", "Z"}))
		Expect(letters.TotalValues).To(Equal(2))
	})

	It("sends only base fields by default and adds the selected artist metadata", func() {
		base := get("ann")
		Expect(base).To(HaveLen(4))
		Expect(base).To(ContainMap(map[string]any{
			"id": "ann", "name": "The Ann Trio",
			"addedAt": MatchRegexp(`\.\d{3}Z$`), "updatedAt": MatchRegexp(`\.\d{3}Z$`),
		}))
		Expect(get("ann?include=sortName,biography,musicBrainzId,missing")).To(ContainMap(map[string]any{
			"sortName": "Ann Trio, The", "biography": "Formed in 2001.",
			"musicBrainzId": mbid, "missing": false,
		}))
	})

	It("sends nulls and an empty role list for requested metadata the artist lacks", func() {
		Expect(get("zoe?include=roles,sortName,biography,musicBrainzId")).To(ContainMap(map[string]any{
			"roles": []any{}, "sortName": BeNil(), "biography": BeNil(), "musicBrainzId": BeNil(),
		}))
	})

	It("scopes the page, total, detail, roles and count filters to the caller's libraries", func() {
		persistencetest.PutArtists(ctx, realDS, 2, model.Artist{ID: "bob", Name: "Bob", OrderArtistName: "bob"})
		Expect(realDS.Library().AddArtist(ctx, 2, "ann")).To(Succeed())
		ann := model.Artist{ID: "ann", Name: "The Ann Trio"}
		credits := model.Participants{}
		credits.Add(model.RoleArtist, ann)
		credits.Add(model.RoleAlbumArtist, ann)
		credits.Add(model.RoleComposer, model.Artist{ID: "zoe", Name: "Zoe"})
		other := model.Participants{}
		other.Add(model.RoleComposer, ann)
		other.Add(model.RoleArtist, model.Artist{ID: "bob", Name: "Bob"})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "one", AlbumID: "a", Participants: credits},
			model.MediaFile{ID: "two", AlbumID: "a", Participants: credits},
			model.MediaFile{ID: "three", AlbumID: "b", LibraryID: 2, Participants: other})
		_, err := realDS.Artist().RefreshStats(ctx, true)
		Expect(err).ToNot(HaveOccurred())

		Expect(get("bob")).To(HaveKeyWithValue("name", "Bob"))
		Expect(get("ann?include=roles,trackCount,releaseCount")).To(ContainMap(map[string]any{
			"trackCount": 3.0, "releaseCount": 2.0, "roles": []any{"artist", "composer", "releaseartist"},
		}))
		page := list("filter=releaseCount:gt:1&limit=1&include=trackCount")
		Expect(ids(page)).To(Equal([]string{"ann"}))
		Expect(page.Items[0].TrackCount).To(HaveValue(Equal(3)))
		Expect(page.Items[0].ReleaseCount).To(BeNil())

		grant = defaultLibraryUserGrant(ctx, api)
		Expect(api.call(http.MethodGet, "/api/v1/artists/bob", grant, nil).Code).To(Equal(http.StatusNotFound))
		Expect(get("ann?include=roles,trackCount,releaseCount")).To(ContainMap(map[string]any{
			"trackCount": 2.0, "releaseCount": 1.0, "roles": []any{"artist", "releaseartist"},
		}))
		page = list("limit=1&include=roles&sort=-trackCount,name&filter=trackCount:gte:2")
		Expect(page.Total).To(HaveValue(Equal(2)))
		Expect(ids(page)).To(Equal([]string{"ann"}))
		Expect(page.Items[0].Roles).To(HaveValue(Equal([]ArtistRole{"artist", "releaseartist"})))
		Expect(page.Items[0].TrackCount).To(BeNil())
		Expect(page.Items[0].ReleaseCount).To(BeNil())
		Expect(list("limit=1&offset=2").Total).To(HaveValue(Equal(2)))
		Expect(ids(list("ids=ann,bob,zoe"))).To(Equal([]string{"ann", "zoe"}))
		Expect(list("filter=releaseCount:gt:1&offset=1").Total).To(HaveValue(BeZero()))
		Expect(list("limit=1&total=false").Total).To(BeNil())
	})

	Describe("artist credits", func() {
		BeforeEach(func() {
			ann, zoe := model.Artist{ID: "ann"}, model.Artist{ID: "zoe"}
			Expect(realDS.Library().AddArtist(ctx, 2, ann.ID)).To(Succeed())
			duet, solo, other := model.Participants{}, model.Participants{}, model.Participants{}
			duet.Add(model.RoleArtist, ann)
			duet.Add(model.RoleAlbumArtist, ann)
			duet.Add(model.RoleComposer, zoe)
			solo.Add(model.RoleArtist, ann)
			other.Add(model.RoleComposer, ann)
			other.Add(model.RoleProducer, ann)
			persistencetest.PutAlbums(ctx, realDS,
				model.Album{ID: "duet", Name: "Duet", Participants: duet},
				model.Album{ID: "solo", Name: consts.UnknownAlbum, Participants: solo},
				model.Album{ID: "other", Name: "Other", LibraryID: 2, Participants: other})
			persistencetest.PutMediaFiles(ctx, realDS,
				model.MediaFile{ID: "one", AlbumID: "duet", Participants: duet},
				model.MediaFile{ID: "two", AlbumID: "duet", Participants: duet},
				model.MediaFile{ID: "three", AlbumID: "solo", Album: consts.UnknownAlbum, Participants: solo},
				model.MediaFile{ID: "four", AlbumID: "other", LibraryID: 2, Participants: other})
			_, err := realDS.Artist().RefreshStats(ctx, true)
			Expect(err).ToNot(HaveOccurred())
		})

		It("ranks and filters composers using only their composition credits, even without include", func() {
			page := list("filter=roles:composer&sort=-trackCount&limit=1")
			Expect(page.Total).To(HaveValue(Equal(2)))
			Expect(ids(page)).To(Equal([]string{"zoe"}))
			Expect(page.Items[0].TrackCount).To(BeNil())
			page = list("filter=roles:composer&filter=trackCount:1&filter=releaseCount:1&limit=1&include=trackCount,releaseCount,roles")
			Expect(page.Total).To(HaveValue(Equal(1)))
			Expect(ids(page)).To(Equal([]string{"ann"}))
			Expect(page.Items[0].TrackCount).To(HaveValue(Equal(1)))
			Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(1)))
			Expect(page.Items[0].Roles).To(HaveValue(Equal([]ArtistRole{"composer", "producer"})))
		})

		It("counts overlapping credits once and excludes unnamed releases from the selected roles", func() {
			for _, filter := range []string{"roles:in:artist,releaseartist", "roles:artist&filter=roles:releaseartist"} {
				page := list("filter=" + filter + "&include=trackCount,releaseCount&filter=trackCount:3&sort=-releaseCount&limit=1")
				Expect(ids(page)).To(Equal([]string{"ann"}))
				Expect(page.Total).To(HaveValue(Equal(1)))
				Expect(page.Items[0].TrackCount).To(HaveValue(Equal(3)))
				Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(1)))
			}
			page := list("filter=roles:releaseartist&include=trackCount,releaseCount")
			Expect(ids(page)).To(Equal([]string{"ann"}))
			Expect(page.Items[0].TrackCount).To(HaveValue(Equal(2)))
			Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(1)))
		})

		It("excludes every unnamed release while preserving the original album counts", func() {
			credits := model.Participants{}
			credits.Add(model.RoleArtist, model.Artist{ID: "ann"})
			credits.Add(model.RoleComposer, model.Artist{ID: "ann"})
			persistencetest.PutAlbums(ctx, realDS,
				model.Album{ID: "untagged", Name: consts.UnknownAlbum, Participants: credits},
				model.Album{ID: "album-only", Name: consts.UnknownAlbum, Participants: credits})
			persistencetest.PutMediaFiles(ctx, realDS,
				model.MediaFile{ID: "five", AlbumID: "untagged", Album: consts.UnknownAlbum, Participants: credits})
			_, err := realDS.Artist().RefreshStats(ctx, true)
			Expect(err).NotTo(HaveOccurred())

			artist, err := realDS.Artist().Get(ctx, "ann")
			Expect(err).NotTo(HaveOccurred())
			Expect(artist.AlbumCount).To(Equal(4))
			Expect(artist.Stats[model.RoleArtist].AlbumCount).To(Equal(3))
			Expect(get("ann?include=releaseCount")).To(HaveKeyWithValue("releaseCount", 2.0))
			for _, roles := range []string{"artist", "in:artist,releaseartist", "in:artist,composer"} {
				page := list("filter=library.id:1&filter=roles:" + roles + "&filter=releaseCount:1&include=trackCount,releaseCount&ids=ann")
				Expect(ids(page)).To(Equal([]string{"ann"}), roles)
				Expect(page.Items[0].TrackCount).To(HaveValue(Equal(4)))
				Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(1)))
			}
		})

		It("limits libraries, counts and roles to the intersection of matching credits and access", func() {
			first := map[string]any{"id": "1", "name": "Music Library"}
			second := map[string]any{"id": "2", "name": "Library 2"}
			Expect(get("ann?include=libraries")["libraries"]).To(Equal([]any{first, second}))
			page := list("filter=library.id:2&filter=trackCount:1&include=libraries,trackCount,roles&limit=1")
			Expect(page.Total).To(HaveValue(Equal(1)))
			Expect(ids(page)).To(Equal([]string{"ann"}))
			Expect(page.Items[0].TrackCount).To(HaveValue(Equal(1)))
			Expect(page.Items[0].Roles).To(HaveValue(Equal([]ArtistRole{"composer", "producer"})))
			Expect(page.Items[0].Libraries).To(HaveValue(Equal([]EntityRef{{Id: "2", Name: "Library 2"}})))
			page = list("filter=roles:composer&include=libraries&ids=ann")
			Expect(page.Items).To(ConsistOf(HaveField("Libraries", HaveValue(Equal([]EntityRef{{Id: "2", Name: "Library 2"}})))))
			Expect(ids(list("filter=libraries.id:1&filter=roles:composer"))).To(Equal([]string{"zoe"}))
			grant = defaultLibraryUserGrant(ctx, api)
			Expect(get("ann?include=libraries")["libraries"]).To(Equal([]any{first}))
			Expect(list("filter=library.id:2&limit=1").Total).To(HaveValue(BeZero()))
			Expect(ids(list("filter=roles:composer&limit=1"))).To(Equal([]string{"zoe"}))
		})

		It("excludes an artist with a forbidden role in any selected library", func() {
			Expect(ids(list("filter=roles:ne:producer"))).To(Equal([]string{"zoe"}))
			Expect(ids(list("filter=roles:notIn:artist,composer"))).To(BeEmpty())
			Expect(ids(list("filter=roles:ne:composer&filter=library.id:1"))).To(Equal([]string{"ann"}))
		})

		It("combines a single matching role in one library with overlapping roles in another", func() {
			composed, produced := model.Participants{}, model.Participants{}
			composed.Add(model.RoleComposer, model.Artist{ID: "ann"})
			produced.Add(model.RoleProducer, model.Artist{ID: "ann"})
			persistencetest.PutAlbums(ctx, realDS,
				model.Album{ID: "score", Name: "Score", LibraryID: 2, Participants: composed},
				model.Album{ID: "mix", Name: "Mix", LibraryID: 2, Participants: produced},
				model.Album{ID: "album-only", Name: consts.UnknownAlbum, LibraryID: 2, Participants: produced})
			persistencetest.PutMediaFiles(ctx, realDS,
				model.MediaFile{ID: "five", AlbumID: "score", LibraryID: 2, Participants: composed},
				model.MediaFile{ID: "six", AlbumID: "mix", LibraryID: 2, Participants: produced})
			_, err := realDS.Artist().RefreshStats(ctx, true)
			Expect(err).NotTo(HaveOccurred())

			page := list("filter=roles:in:artist,composer,producer&filter=releaseCount:4&sort=-trackCount&include=trackCount,releaseCount&limit=1")
			Expect(page.Total).To(HaveValue(Equal(1)))
			Expect(ids(page)).To(Equal([]string{"ann"}))
			Expect(page.Items[0].TrackCount).To(HaveValue(Equal(6)))
			Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(4)))
		})

		It("counts all visible credits only when the negative role alternative matches", func() {
			query := "filter=roles:composer&filter=roles:ne:producer&sort=-trackCount&include=trackCount,releaseCount&limit=1"
			page := list(query + "&offset=1")
			Expect(ids(page)).To(Equal([]string{"ann"}))
			Expect(page.Items[0].TrackCount).To(HaveValue(Equal(1)))
			Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(1)))

			grant = defaultLibraryUserGrant(ctx, api)
			page = list(query)
			Expect(page.Total).To(HaveValue(Equal(2)))
			Expect(ids(page)).To(Equal([]string{"ann"}))
			Expect(page.Items[0].TrackCount).To(HaveValue(Equal(3)))
			Expect(page.Items[0].ReleaseCount).To(HaveValue(Equal(1)))
		})

		It("sorts by the first matching public role and keeps one row per artist", func() {
			Expect(ids(list("sort=-role"))).To(Equal([]string{"zoe", "ann"}))
			Expect(ids(list("sort=roles&filter=roles:in:releaseartist,composer&filter=library.id:1"))).To(Equal([]string{"zoe", "ann"}))
		})
	})

	It("sorts by the explicit sort tag independently of the display name", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "bob", Name: "Bob", OrderArtistName: "bob", SortArtistName: "A, Bob"})
		Expect(ids(list("ids=ann,bob&sort=sortName"))).To(Equal([]string{"bob", "ann"}))
	})

	It("rejects internal role names and a duplicate sort under its alias", func() {
		for _, role := range []string{"maincredit", "albumartist", "artist,total"} {
			expectValidationError(api.call(http.MethodGet, "/api/v1/artists?filter=roles:in:"+role, grant, nil), "filter")
		}
		expectValidationError(api.call(http.MethodGet, "/api/v1/artists?sort=role,-roles", grant, nil), "sort")
	})

	It("counts untagged tracks but excludes the unknown album from release counts, filters and order", func() {
		ann, zoe := model.Participants{}, model.Participants{}
		ann.Add(model.RoleArtist, model.Artist{ID: "ann"})
		ann.Add(model.RoleAlbumArtist, model.Artist{ID: "ann"})
		zoe.Add(model.RoleArtist, model.Artist{ID: "zoe"})
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "untagged", Name: consts.UnknownAlbum, Participants: ann},
			model.Album{ID: "real", Name: "Debut", Participants: zoe})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "one", AlbumID: "untagged", Album: consts.UnknownAlbum, Participants: ann},
			model.MediaFile{ID: "two", AlbumID: "untagged", Album: consts.UnknownAlbum, Participants: ann},
			model.MediaFile{ID: "three", AlbumID: "real", Album: "Debut", Participants: zoe})
		_, err := realDS.Artist().RefreshStats(ctx, true)
		Expect(err).ToNot(HaveOccurred())

		artist := get("ann?include=trackCount")
		Expect(artist).To(HaveKeyWithValue("trackCount", 2.0))
		Expect(artist).NotTo(HaveKey("releaseCount"))
		Expect(get("ann?include=roles,releaseCount")).To(HaveKeyWithValue("releaseCount", 0.0))
		page := list("filter=releaseCount:0&limit=1&include=releaseCount")
		Expect(ids(page)).To(Equal([]string{"ann"}))
		Expect(page.Items[0].ReleaseCount).To(HaveValue(BeZero()))
		Expect(page.Items[0].TrackCount).To(BeNil())
		Expect(page.Total).To(HaveValue(Equal(1)))
		page = list("sort=-releaseCount,name&limit=1")
		Expect(ids(page)).To(Equal([]string{"zoe"}))
		Expect(page.Items[0].ReleaseCount).To(BeNil())
	})

	It("keeps unknown artist placeholders out of lookups, batches and totals", func() {
		persistencetest.PutArtists(ctx, realDS, 1,
			model.Artist{ID: consts.UnknownArtistID, Name: consts.UnknownArtist},
			model.Artist{ID: "legacy", Name: consts.UnknownArtist})
		for _, id := range []string{consts.UnknownArtistID, "legacy", "nonexistent"} {
			Expect(api.call(http.MethodGet, "/api/v1/artists/"+id, grant, nil).Code).To(Equal(http.StatusNotFound))
		}
		page := list("ids=ann,legacy," + consts.UnknownArtistID + "&limit=1")
		Expect(page.Total).To(HaveValue(Equal(1)))
		Expect(ids(page)).To(Equal([]string{"ann"}))
	})

	It("returns a missing artist only from a list with a missing filter", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "gone", Name: "Gone", Missing: true})
		Expect(ids(list(""))).To(Equal([]string{"ann", "zoe"}))
		Expect(ids(list("filter=missing:true"))).To(Equal([]string{"gone"}))
		Expect(ids(list("ids=gone&filter=missing:true"))).To(Equal([]string{"gone"}))
		Expect(api.call(http.MethodGet, "/api/v1/artists/gone", grant, nil).Code).To(Equal(http.StatusNotFound))
		Expect(api.call(http.MethodGet, "/api/v1/artists/gone?include=missing", grant, nil).Code).To(Equal(http.StatusNotFound))
	})

	It("combines artist filters with ids and keeps null sort tags out of negative matches", func() {
		Expect(ids(list("filter=name:contains:Trio&filter=musicBrainzId:" + mbid))).To(Equal([]string{"ann"}))
		Expect(ids(list("filter=name:startsWith:Z&filter=musicBrainzId:" + mbid))).To(BeEmpty())
		Expect(ids(list("filter=sortName:ne:Zoe"))).To(Equal([]string{"ann"}))
		Expect(ids(list("ids=zoe,zoe,unknown&filter=name:contains:o"))).To(Equal([]string{"zoe"}))
	})

	It("uses the requested sort and offset and reports the unpaged count", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "bob", Name: "Bob", OrderArtistName: "bob"})
		page := list("sort=-name&limit=1&offset=2")
		Expect(ids(page)).To(Equal([]string{"ann"}))
		Expect(page.Offset).To(Equal(2))
		Expect(page.Limit).To(Equal(1))
		Expect(page.Total).To(HaveValue(Equal(3)))
		Expect(page.Seed).To(BeNil())
	})

	It("reuses a random seed across pages and changes the order for another seed", func() {
		for i := range 10 {
			id := fmt.Sprintf("a%d", i)
			persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: id, Name: id, OrderArtistName: id})
		}
		first := list("sort=random&limit=4")
		Expect(first.Seed).ToNot(BeNil())
		query := "sort=random&seed=" + *first.Seed
		Expect(append(ids(first), ids(list(query+"&offset=4"))...)).To(Equal(ids(list(query))))
		Expect(ids(list("sort=random&seed=alpha"))).ToNot(Equal(ids(list("sort=random&seed=beta"))))
	})

	It("rejects track-only and unknown fields on the corresponding query parameter", func() {
		expectValidationError(api.call(http.MethodGet, "/api/v1/artists?filter=tags.mood:calm", grant, nil), "filter")
		expectValidationError(api.call(http.MethodGet, "/api/v1/artists?sort=title", grant, nil), "sort")
		expectValidationError(api.call(http.MethodGet, "/api/v1/artists?include=participants", grant, nil), "include")
		expectValidationError(api.call(http.MethodGet, "/api/v1/artists/ann?include=musicBrainz", grant, nil), "include")
	})

	It("requires a read grant for both artist routes", func() {
		noRead := api.login([]string{}).Secret
		for _, path := range []string{"/api/v1/artists", "/api/v1/artists/ann"} {
			Expect(api.call(http.MethodGet, path, "", nil).Code).To(Equal(http.StatusUnauthorized))
			Expect(api.call(http.MethodGet, path, noRead, nil).Code).To(Equal(http.StatusForbidden))
		}
	})
})
