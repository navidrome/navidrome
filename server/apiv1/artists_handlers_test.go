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

	It("sends only base fields by default and adds the selected artist metadata", func() {
		base := get("ann")
		Expect(base).To(HaveLen(4))
		Expect(base).To(ContainMap(map[string]any{
			"id": "ann", "name": "The Ann Trio",
			"addedAt": MatchRegexp(`\.\d{3}Z$`), "updatedAt": MatchRegexp(`\.\d{3}Z$`),
		}))
		Expect(get("ann?include=sortName,biography,musicBrainz.artistId,missing")).To(ContainMap(map[string]any{
			"sortName": "Ann Trio, The", "biography": "Formed in 2001.",
			"musicBrainz": map[string]any{"artistId": mbid}, "missing": false,
		}))
	})

	It("sends nulls and an empty role list for requested metadata the artist lacks", func() {
		Expect(get("zoe?include=roles,sortName,biography,musicBrainz")).To(ContainMap(map[string]any{
			"roles": []any{}, "sortName": BeNil(), "biography": BeNil(), "musicBrainz": map[string]any{"artistId": nil},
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
		Expect(page.Total).To(Equal(2))
		Expect(ids(page)).To(Equal([]string{"ann"}))
		Expect(page.Items[0].Roles).To(HaveValue(Equal([]ArtistRole{"artist", "releaseartist"})))
		Expect(page.Items[0].TrackCount).To(BeNil())
		Expect(page.Items[0].ReleaseCount).To(BeNil())
		Expect(list("limit=1&offset=2").Total).To(Equal(2))
		Expect(ids(list("ids=ann,bob,zoe"))).To(Equal([]string{"ann", "zoe"}))
		Expect(list("filter=releaseCount:gt:1&offset=1").Total).To(BeZero())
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
		Expect(page.Total).To(Equal(1))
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
		Expect(page.Total).To(Equal(1))
		Expect(ids(page)).To(Equal([]string{"ann"}))
	})

	It("leaves missing artists out by default but returns them by id and explicit filter", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "gone", Name: "Gone", Missing: true})
		Expect(ids(list(""))).To(Equal([]string{"ann", "zoe"}))
		Expect(ids(list("filter=missing:true"))).To(Equal([]string{"gone"}))
		Expect(get("gone?include=missing")).To(HaveKeyWithValue("missing", true))
	})

	It("combines artist filters with ids and keeps null sort tags out of negative matches", func() {
		Expect(ids(list("filter=name:contains:Trio&filter=musicBrainz.artistId:" + mbid))).To(Equal([]string{"ann"}))
		Expect(ids(list("filter=name:startsWith:Z&filter=musicBrainz.artistId:" + mbid))).To(BeEmpty())
		Expect(ids(list("filter=sortName:ne:Zoe"))).To(Equal([]string{"ann"}))
		Expect(ids(list("ids=zoe,zoe,unknown&filter=name:contains:o"))).To(Equal([]string{"zoe"}))
	})

	It("uses the requested sort and offset and reports the unpaged count", func() {
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "bob", Name: "Bob", OrderArtistName: "bob"})
		page := list("sort=-name&limit=1&offset=2")
		Expect(ids(page)).To(Equal([]string{"ann"}))
		Expect(page.Offset).To(Equal(2))
		Expect(page.Limit).To(Equal(1))
		Expect(page.Total).To(Equal(3))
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
		expectValidationError(api.call(http.MethodGet, "/api/v1/artists/ann?include=musicBrainz.albumId", grant, nil), "include")
	})

	It("requires a read grant for both artist routes", func() {
		noRead := api.login([]string{}).Secret
		for _, path := range []string{"/api/v1/artists", "/api/v1/artists/ann"} {
			Expect(api.call(http.MethodGet, path, "", nil).Code).To(Equal(http.StatusUnauthorized))
			Expect(api.call(http.MethodGet, path, noRead, nil).Code).To(Equal(http.StatusForbidden))
		}
	})
})
