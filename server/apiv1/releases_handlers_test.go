package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func releaseItem(w *httptest.ResponseRecorder) map[string]any {
	GinkgoHelper()
	Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
	b := bodyMap(w)
	Expect(b).To(HaveLen(1))
	return b["item"].(map[string]any)
}

func releaseIDs(items []Release) []string {
	return slice.Map(items, func(r Release) string { return r.Id })
}

var _ = Describe("GET /releases/{id}", func() {
	var ctx context.Context
	var api testClient
	var grant, lib1Path string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		lib1Path = GinkgoT().TempDir()
		persistencetest.SetLibraries(ctx, realDS, lib1Path, GinkgoT().TempDir())
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{
				ID: "r1", Name: "Blue", AlbumArtist: "Ann & Bob", MaxYear: 1959, SongCount: 5, Duration: 2766.5,
				Size: 1234, Compilation: true, ExplicitStatus: "c",
				CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 678_000_000, time.UTC), UpdatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
				Participants: model.Participants{
					model.RoleAlbumArtist: {{ID: "ann", Name: "Ann"}, {ID: "bob", Name: "Bob"}},
					model.RoleArtist:      {{ID: "cat", Name: "Cat"}},
					model.RoleComposer:    {{ID: "dan", Name: "Dan"}},
				},
				Tags:       model.Tags{"genre": {"Jazz"}, "releasetype": {"album"}, "recordlabel": {"Columbia"}},
				MbzAlbumID: "mbz-album", RGAlbumGain: new(-7.5),
				Date: "1959-03", OriginalDate: "1959-08-17",
			},
			model.Album{ID: "r2", Name: "Bare", Missing: true},
			model.Album{ID: "r3", Name: "Elsewhere", LibraryID: 2},
			model.Album{ID: "unknown", Name: consts.UnknownAlbum},
		)
	})

	It("returns the base fields, with null for absent values and no extras", func() {
		b := releaseItem(api.call(http.MethodGet, "/api/v1/releases/r1", grant, nil))
		Expect(b).To(Equal(map[string]any{
			"id": "r1", "name": "Blue", "displayArtist": "Ann & Bob",
			"artists":    []any{map[string]any{"id": "ann", "name": "Ann"}, map[string]any{"id": "bob", "name": "Bob"}},
			"year":       1959.0,
			"genres":     []any{map[string]any{"id": model.NewTag("genre", "Jazz").ID, "name": "Jazz"}},
			"trackCount": 5.0, "duration": 2766.5, "compilation": true, "explicitStatus": "clean",
			"addedAt": "2026-01-02T03:04:05.678Z", "updatedAt": "2025-01-01T00:00:00.000Z",
		}))

		b = releaseItem(api.call(http.MethodGet, "/api/v1/releases/r2", grant, nil))
		Expect(b).To(ContainMap(map[string]any{
			"displayArtist": BeNil(), "artists": BeEmpty(), "year": BeNil(), "genres": BeEmpty(), "explicitStatus": BeNil(),
		}))
	})

	It("sends addedAt by the timestamp RecentlyAddedBy picks", func() {
		conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByModTime })
		Expect(releaseItem(api.call(http.MethodGet, "/api/v1/releases/r1", grant, nil))).To(HaveKeyWithValue("addedAt", "2025-01-01T00:00:00.000Z"))
	})

	It("adds each requested extra", func() {
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID,
			model.Artist{ID: "ann", Name: "Ann", MbzArtistID: "mbz-ann"}, model.Artist{ID: "dan", Name: "Dan", MbzArtistID: "mbz-dan"})
		w := api.call(http.MethodGet, "/api/v1/releases/r1?include=participants,tags,musicBrainz,replayGain,dates,library,size,missing", grant, nil)
		Expect(releaseItem(w)).To(ContainMap(map[string]any{
			"participants": map[string]any{
				"releaseartist": []any{map[string]any{"id": "ann", "name": "Ann", "subRole": nil}, map[string]any{"id": "bob", "name": "Bob", "subRole": nil}},
				"artist":        []any{map[string]any{"id": "cat", "name": "Cat", "subRole": nil}},
				"composer":      []any{map[string]any{"id": "dan", "name": "Dan", "subRole": nil}},
			},
			"tags": map[string]any{"genre": []any{"Jazz"}, "releasetype": []any{"album"}, "recordlabel": []any{"Columbia"}},
			"musicBrainz": map[string]any{
				"albumId": "mbz-album", "releaseGroupId": nil, "artistIds": map[string]any{"ann": "mbz-ann", "dan": "mbz-dan"},
			},
			"replayGain": map[string]any{"albumGain": -7.5, "albumPeak": nil},
			"dates":      map[string]any{"recordingDate": "1959-03", "originalDate": "1959-08-17", "releaseDate": nil},
			"library":    map[string]any{"id": "1", "name": "Music Library", "path": lib1Path},
			"size":       1234.0,
			"missing":    false,
		}))
	})

	It("sends only the members and tags asked", func() {
		w := api.call(http.MethodGet, "/api/v1/releases/r1?include=dates.originalDate,tags.recordlabel,tags.mood,participants.composer,library.name", grant, nil)
		b := releaseItem(w)
		Expect(b).To(ContainMap(map[string]any{
			"dates":        map[string]any{"originalDate": "1959-08-17"},
			"tags":         map[string]any{"recordlabel": []any{"Columbia"}, "mood": []any{}},
			"participants": map[string]any{"composer": []any{map[string]any{"id": "dan", "name": "Dan", "subRole": nil}}},
			"library":      map[string]any{"name": "Music Library"},
		}))
		Expect(b).ToNot(HaveKey("size"))
	})

	DescribeTable("rejects bad include values with a 400 on field include",
		func(q string) {
			expectValidationError(api.call(http.MethodGet, "/api/v1/releases/r1?include="+q, grant, nil), "include")
		},
		Entry("track extra", "audio"),
		Entry("base field", "name"),
		Entry("track-level tag", "tags.musicbrainz_workid"),
		Entry("unknown member", "dates.nosuch"),
		Entry("role no release has", "participants.maincredit"),
	)

	It("returns a missing release, which include=missing flags", func() {
		Expect(releaseItem(api.call(http.MethodGet, "/api/v1/releases/r2?include=missing", grant, nil))).To(HaveKeyWithValue("missing", true))
	})

	It("hides the library's server path from a regular user", func() {
		userGrant := defaultLibraryUserGrant(ctx, api)
		w := api.call(http.MethodGet, "/api/v1/releases/r1?include=library", userGrant, nil)
		Expect(releaseItem(w)).To(HaveKeyWithValue("library", map[string]any{"id": "1", "name": "Music Library"}))

		w = api.call(http.MethodGet, "/api/v1/releases?include=library.path", userGrant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(bodyMap(w)["items"]).To(HaveEach(HaveKeyWithValue("library", BeEmpty())))
	})

	It("answers 404 for a release in a library the user cannot access", func() {
		userGrant := defaultLibraryUserGrant(ctx, api)
		Expect(api.call(http.MethodGet, "/api/v1/releases/r1", userGrant, nil).Code).To(Equal(http.StatusOK))
		w := api.call(http.MethodGet, "/api/v1/releases/r3", userGrant, nil)
		Expect(w.Code).To(Equal(http.StatusNotFound), w.Body.String())
		Expect(api.call(http.MethodGet, "/api/v1/releases/r3", grant, nil).Code).To(Equal(http.StatusOK))
	})

	It("answers 404 for the [Unknown Album] placeholder and an unknown id", func() {
		Expect(api.call(http.MethodGet, "/api/v1/releases/unknown", grant, nil).Code).To(Equal(http.StatusNotFound))
		Expect(api.call(http.MethodGet, "/api/v1/releases/nosuch", grant, nil).Code).To(Equal(http.StatusNotFound))
	})
})

var _ = Describe("GET /releases", func() {
	var ctx context.Context
	var api testClient
	var grant string

	list := func(query string) ReleaseList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/releases?"+query, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var rl ReleaseList
		decodeJSON(w, &rl)
		return rl
	}
	expectInvalid := func(query, field string) {
		GinkgoHelper()
		expectValidationError(api.call(http.MethodGet, "/api/v1/releases?"+query, grant, nil), field)
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		var albums []model.Album
		for i := 12; i >= 1; i-- {
			name := fmt.Sprintf("Album %02d", i)
			if i == 3 || i == 7 {
				name = "Same"
			}
			albums = append(albums, model.Album{ID: fmt.Sprintf("a%02d", i), Name: name})
		}
		albums = append(albums, model.Album{ID: "unknown", Name: consts.UnknownAlbum})
		persistencetest.PutAlbums(ctx, realDS, albums...)
	})

	It("pages by name with total, breaking ties in insertion order, leaving out [Unknown Album]", func() {
		first := list("limit=3")
		Expect(first.Total).To(Equal(12))
		Expect(first.Limit).To(Equal(3))
		Expect(releaseIDs(first.Items)).To(Equal([]string{"a01", "a02", "a04"}))
		last := list("limit=3&offset=9")
		Expect(last.Total).To(Equal(12))
		Expect(releaseIDs(last.Items)).To(Equal([]string{"a12", "a07", "a03"}))
		past := list("limit=3&offset=20")
		Expect(past.Total).To(Equal(12))
		Expect(past.Items).To(BeEmpty())
		Expect(list("").Limit).To(Equal(100))
		Expect(releaseIDs(list("ids=unknown,a01").Items)).To(Equal([]string{"a01"}))
	})

	It("returns a seed for random and the same order when it is sent back", func() {
		first := list("sort=random&limit=5")
		Expect(first.Seed).ToNot(BeNil())
		again := list("sort=random&limit=5&seed=" + *first.Seed)
		Expect(releaseIDs(again.Items)).To(Equal(releaseIDs(first.Items)))
		rest := list("sort=random&limit=10&offset=5&seed=" + *first.Seed)
		Expect(append(releaseIDs(first.Items), releaseIDs(rest.Items)...)).To(ConsistOf(releaseIDs(list("").Items)))
		Expect(releaseIDs(list("sort=random&limit=5&seed=other").Items)).ToNot(Equal(releaseIDs(first.Items)))
		Expect(list("sort=year&seed=abc").Seed).To(BeNil())
	})

	It("restricts to ids, once each", func() {
		rl := list("ids=a01,a01,a03,nosuch")
		Expect(releaseIDs(rl.Items)).To(ConsistOf("a01", "a03"))
		Expect(rl.Total).To(Equal(2))
	})

	// Ranks 0..2 go to s2, s3, s1: an order unlike id and insertion (s1, s2, s3) and name (s3, s1, s2),
	// and every other column ties, so a key that maps to the wrong column or to none fails.
	DescribeTable("sorts by each sortable key",
		func(key string, set func(al *model.Album, rank int)) {
			names := map[string]string{"s1": "b", "s2": "c", "s3": "a"}
			ranks := map[string]int{"s2": 0, "s3": 1, "s1": 2}
			stamp := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
			for _, id := range []string{"s1", "s2", "s3"} {
				al := model.Album{ID: id, Name: names[id], CreatedAt: stamp, UpdatedAt: stamp}
				set(&al, ranks[id])
				persistencetest.PutAlbums(ctx, realDS, al)
			}
			Expect(releaseIDs(list("ids=s1,s2,s3&sort=" + key).Items)).To(Equal([]string{"s2", "s3", "s1"}))
			Expect(releaseIDs(list("ids=s1,s2,s3&sort=-" + key).Items)).To(Equal([]string{"s1", "s3", "s2"}))
		},
		Entry("name", "name", func(al *model.Album, r int) { al.Name = []string{"x", "y", "z"}[r] }),
		Entry("displayArtist", "displayArtist", func(al *model.Album, r int) {
			al.OrderAlbumArtistName = []string{"x", "y", "z"}[r]
		}),
		Entry("artists.name", "artists.name", func(al *model.Album, r int) {
			al.OrderAlbumArtistName = []string{"x", "y", "z"}[r]
		}),
		Entry("year", "year", func(al *model.Album, r int) { al.MaxYear = 2000 + r }),
		Entry("trackCount", "trackCount", func(al *model.Album, r int) { al.SongCount = 3 + r }),
		Entry("duration", "duration", func(al *model.Album, r int) { al.Duration = float32(100 + r) }),
		Entry("size", "size", func(al *model.Album, r int) { al.Size = int64(1000 + r) }),
		Entry("addedAt", "addedAt", func(al *model.Album, r int) { al.CreatedAt = time.Date(2020, 1, 1+r, 0, 0, 0, 0, time.UTC) }),
		Entry("updatedAt", "updatedAt", func(al *model.Album, r int) { al.UpdatedAt = time.Date(2020, 1, 1+r, 0, 0, 0, 0, time.UTC) }),
		Entry("tags.releasetype", "tags.releasetype", func(al *model.Album, r int) {
			al.Tags = model.Tags{"releasetype": {[]string{"x", "y", "z"}[r]}}
		}),
		Entry("participants.composer.name", "participants.composer.name", func(al *model.Album, r int) {
			al.Participants = model.Participants{model.RoleComposer: {{ID: "c", Name: []string{"x", "y", "z"}[r]}}}
		}),
	)

	DescribeTable("rejects a bad sort with a 400 on field sort",
		func(sort string) { expectInvalid("sort="+sort, "sort") },
		Entry("track key", "title"),
		Entry("internal name", "album"),
		Entry("track-level tag", "tags.musicbrainz_workid"),
		Entry("random mixed", "random,name"),
	)

	It("rejects a bad include with a 400 on field include", func() {
		expectInvalid("include=audio", "include")
	})

	It("excludes missing releases and inaccessible libraries", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "gone", Name: "Gone", Missing: true},
			model.Album{ID: "other", Name: "Elsewhere", LibraryID: 2},
		)
		admin := list("")
		Expect(admin.Total).To(Equal(13))
		Expect(releaseIDs(admin.Items)).To(ContainElement("other"))
		Expect(releaseIDs(admin.Items)).ToNot(ContainElement("gone"))

		grant = defaultLibraryUserGrant(ctx, api)
		user := list("ids=a01,other,gone")
		Expect(releaseIDs(user.Items)).To(Equal([]string{"a01"}))
		Expect(user.Total).To(Equal(1))
		Expect(list("").Total).To(Equal(12))
	})

	It("adds requested extras to every item", func() {
		w := api.call(http.MethodGet, "/api/v1/releases?include=size&limit=4", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		items := bodyMap(w)["items"].([]any)
		Expect(items).To(HaveLen(4))
		Expect(items).To(HaveEach(HaveKeyWithValue("size", 0.0)))
	})
})
