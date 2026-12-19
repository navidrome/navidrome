package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
			model.Album{ID: "r2", Name: "Bare"},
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
			"trackCount": 5.0, "duration": 2766.5, "compilation": true, "explicitStatus": "clean",
			"addedAt": "2026-01-02T03:04:05.678Z", "updatedAt": "2025-01-01T00:00:00.000Z",
		}))

		b = releaseItem(api.call(http.MethodGet, "/api/v1/releases/r2", grant, nil))
		Expect(b).To(ContainMap(map[string]any{
			"displayArtist": BeNil(), "artists": BeEmpty(), "year": BeNil(), "explicitStatus": BeNil(),
		}))
	})

	It("sends genres as an empty list when asked and the release has none", func() {
		Expect(releaseItem(api.call(http.MethodGet, "/api/v1/releases/r2?include=genres", grant, nil))).To(HaveKeyWithValue("genres", BeEmpty()))
	})

	It("sends addedAt by the timestamp RecentlyAddedBy picks", func() {
		conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByModTime })
		Expect(releaseItem(api.call(http.MethodGet, "/api/v1/releases/r1", grant, nil))).To(HaveKeyWithValue("addedAt", "2025-01-01T00:00:00.000Z"))
	})

	It("adds each requested extra", func() {
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID,
			model.Artist{ID: "ann", Name: "Ann", MbzArtistID: "mbz-ann"}, model.Artist{ID: "dan", Name: "Dan", MbzArtistID: "mbz-dan"})
		w := api.call(http.MethodGet, "/api/v1/releases/r1?include=genres,participants,tags,musicBrainz,replayGain,dates,library,size,missing", grant, nil)
		Expect(releaseItem(w)).To(ContainMap(map[string]any{
			"genres": []any{map[string]any{"id": model.NewTag("genre", "Jazz").ID, "name": "Jazz"}},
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

	It("returns a missing release only from a list with a missing filter, within the caller's libraries", func() {
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "gone", Name: "Gone", Missing: true, LibraryID: 2})
		Expect(api.call(http.MethodGet, "/api/v1/releases/gone", grant, nil).Code).To(Equal(http.StatusNotFound))
		Expect(api.call(http.MethodGet, "/api/v1/releases/gone?include=missing", grant, nil).Code).To(Equal(http.StatusNotFound))
		const listed = "/api/v1/releases?ids=gone&filter=missing:true"
		var rl ReleaseList
		decodeJSON(api.call(http.MethodGet, listed, grant, nil), &rl)
		Expect(releaseIDs(rl.Items)).To(Equal([]string{"gone"}))
		userGrant := defaultLibraryUserGrant(ctx, api)
		w := api.call(http.MethodGet, listed, userGrant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		rl = ReleaseList{}
		decodeJSON(w, &rl)
		Expect(rl.Items).To(BeEmpty())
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

	It("filters by text with q, in the list's order and within the filters", func() {
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "x1", Name: "A Lovesick Dawn", MaxYear: 2000}, model.Album{ID: "x2", Name: "Love", MaxYear: 1990})
		Expect(releaseIDs(list("q=love").Items)).To(Equal([]string{"x1", "x2"}))
		Expect(releaseIDs(list("q=love&filter=year:2000").Items)).To(Equal([]string{"x1"}))
	})

	It("indexes releases by letter", func() {
		index := list("index=name:letter&sort=name&limit=1").Index
		Expect(index).ToNot(BeNil())
		Expect(slice.Map(index.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{"A", "S"}))
		Expect(slice.Map(index.Buckets, func(b Bucket) int { return b.Count })).To(Equal([]int{10, 2}))
		Expect(slice.Map(index.Buckets, func(b Bucket) int { return *b.Offset })).To(Equal([]int{0, 10}))
	})

	It("counts releases per facet value, leaving out [Unknown Album]", func() {
		letters := (*list("facets=name:letter&limit=0").Facets)["name:letter"]
		Expect(slice.Map(letters.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{"A", "S"}))
		Expect(slice.Map(letters.Buckets, func(b Bucket) int { return b.Count })).To(Equal([]int{10, 2}))
	})

	It("returns a selected name whose sort form drops its article, past the top N and with no match", func() {
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "beatles", Name: "The Beatles", OrderAlbumName: "beatles"})
		names := (*list("facetLimit=1&filter=name:The%20Beatles&facets=name&limit=0").Facets)["name"]
		Expect(slice.Map(names.Buckets, func(b Bucket) string { return *b.Label })).To(Equal([]string{"Same", "The Beatles"}))
		Expect(names.Buckets[1].Selected).To(HaveValue(BeTrue()))

		none := (*list("filter=name:The%20Beatles&filter=year:1990&facets=name&limit=0").Facets)["name"]
		Expect(none.Buckets).To(HaveLen(1))
		Expect(none.Buckets[0]).To(And(HaveField("Label", HaveValue(Equal("The Beatles"))), HaveField("Count", 0),
			HaveField("Selected", HaveValue(BeTrue()))))
	})

	It("pages by name with total, breaking ties in insertion order, leaving out [Unknown Album]", func() {
		first := list("limit=3")
		Expect(first.Total).To(HaveValue(Equal(12)))
		Expect(first.Limit).To(Equal(3))
		Expect(releaseIDs(first.Items)).To(Equal([]string{"a01", "a02", "a04"}))
		last := list("limit=3&offset=9")
		Expect(last.Total).To(HaveValue(Equal(12)))
		Expect(releaseIDs(last.Items)).To(Equal([]string{"a12", "a07", "a03"}))
		past := list("limit=3&offset=20")
		Expect(past.Total).To(HaveValue(Equal(12)))
		Expect(past.Items).To(BeEmpty())
		Expect(list("").Limit).To(Equal(100))
		Expect(releaseIDs(list("ids=unknown,a01").Items)).To(Equal([]string{"a01"}))
		Expect(list("limit=3&total=false").Total).To(BeNil())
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
		Expect(rl.Total).To(HaveValue(Equal(2)))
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
		Entry("dates.recordingDate", "dates.recordingDate", func(al *model.Album, r int) {
			al.Date = []string{"", "1999", "1999-05-01"}[r]
		}),
		Entry("dates.originalDate", "dates.originalDate", func(al *model.Album, r int) {
			al.OriginalDate = []string{"", "1999", "1999-05-01"}[r]
		}),
		Entry("dates.releaseDate", "dates.releaseDate", func(al *model.Album, r int) {
			al.ReleaseDate = []string{"", "1999", "1999-05-01"}[r]
		}),
		Entry("trackCount", "trackCount", func(al *model.Album, r int) { al.SongCount = 3 + r }),
		Entry("duration", "duration", func(al *model.Album, r int) { al.Duration = float32(100 + r) }),
		Entry("size", "size", func(al *model.Album, r int) { al.Size = int64(1000 + r) }),
		Entry("addedAt", "addedAt", func(al *model.Album, r int) { al.CreatedAt = time.Date(2020, 1, 1+r, 0, 0, 0, 0, time.UTC) }),
		Entry("updatedAt", "updatedAt", func(al *model.Album, r int) { al.UpdatedAt = time.Date(2020, 1, 1+r, 0, 0, 0, 0, time.UTC) }),
		Entry("first genre", "genres.name", func(al *model.Album, r int) {
			al.Tags = model.Tags{"genre": {[]string{"Jazz", "Pop", "Rock"}[r], []string{"Soul", "Folk", "Blues"}[r]}}
		}),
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
		Expect(admin.Total).To(HaveValue(Equal(13)))
		Expect(releaseIDs(admin.Items)).To(ContainElement("other"))
		Expect(releaseIDs(admin.Items)).ToNot(ContainElement("gone"))

		grant = defaultLibraryUserGrant(ctx, api)
		user := list("ids=a01,other,gone")
		Expect(releaseIDs(user.Items)).To(Equal([]string{"a01"}))
		Expect(user.Total).To(HaveValue(Equal(1)))
		Expect(list("").Total).To(HaveValue(Equal(12)))
	})

	It("adds requested extras to every item", func() {
		w := api.call(http.MethodGet, "/api/v1/releases?include=size&limit=4", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		items := bodyMap(w)["items"].([]any)
		Expect(items).To(HaveLen(4))
		Expect(items).To(HaveEach(HaveKeyWithValue("size", 0.0)))
	})
})

var _ = Describe("GET /releases filters", func() {
	ann := model.Participant{ID: "ann", Name: "Ann"}
	bob := model.Participant{ID: "bob", Name: "Bob"}
	var ctx context.Context
	var api testClient
	var grant string

	filtered := func(filters ...string) []string {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/releases?"+url.Values{"filter": filters}.Encode(), grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var rl ReleaseList
		decodeJSON(w, &rl)
		Expect(rl.Total).To(HaveValue(Equal(len(rl.Items))))
		return releaseIDs(rl.Items)
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, model.NewTag("genre", "Rock"), model.NewTag("genre", "Jazz"))).To(Succeed())
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID, ann.Artist, bob.Artist,
			model.Artist{ID: consts.UnknownArtistID, Name: consts.UnknownArtist})
	})

	// Each entry gives x2 the value its filter matches and x1, x3 other values, so a field that maps to the wrong
	// column, or to none, fails.
	DescribeTable("filters by each filterable field",
		func(filter string, set func(al *model.Album, i int)) {
			for i, id := range []string{"x1", "x2", "x3"} {
				al := model.Album{ID: id, Name: []string{"a", "b", "c"}[i]}
				set(&al, i)
				persistencetest.PutAlbums(ctx, realDS, al)
			}
			Expect(filtered(filter)).To(Equal([]string{"x2"}))
		},
		Entry("name", "name:b", func(*model.Album, int) {}),
		Entry("artist id", "artists.id:ann", func(al *model.Album, i int) {
			al.Participants = model.Participants{model.RoleAlbumArtist: {[]model.Participant{bob, ann, bob}[i]}}
		}),
		Entry("artist name", "artists.name:Ann", func(al *model.Album, i int) {
			al.Participants = model.Participants{model.RoleAlbumArtist: {[]model.Participant{bob, ann, bob}[i]}}
		}),
		Entry("genre id", "genres.id:"+model.NewTag("genre", "Jazz").ID, func(al *model.Album, i int) {
			al.Tags = model.Tags{"genre": {[]string{"Rock", "Jazz", "Rock"}[i]}}
		}),
		Entry("genre name", "genres.name:Jazz", func(al *model.Album, i int) {
			al.Tags = model.Tags{"genre": {[]string{"Rock", "Jazz", "Rock"}[i]}}
		}),
		Entry("year", "year:2000", func(al *model.Album, i int) { al.MaxYear = 1990 + 10*i; al.MinYear = 2000 - 10*i }),
		Entry("trackCount", "trackCount:2", func(al *model.Album, i int) { al.SongCount = i + 1 }),
		Entry("duration", "duration:20.5", func(al *model.Album, i int) { al.Duration = []float32{10, 20.5, 30}[i] }),
		Entry("compilation", "compilation:true", func(al *model.Album, i int) { al.Compilation = i == 1 }),
		Entry("explicitStatus", "explicitStatus:explicit", func(al *model.Album, i int) { al.ExplicitStatus = []string{"c", "e", ""}[i] }),
		Entry("size", "size:200", func(al *model.Album, i int) { al.Size = int64(100 * (i + 1)) }),
		Entry("missing", "missing:true", func(al *model.Album, i int) { al.Missing = i == 1 }),
		Entry("library", "library.id:2", func(al *model.Album, i int) { al.LibraryID = []int{1, 2, 1}[i] }),
		Entry("MusicBrainz album id", "musicBrainz.albumId:0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", func(al *model.Album, i int) {
			al.MbzAlbumID = []string{"", "0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", ""}[i]
			al.MbzReleaseGroupID = []string{"0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", "", ""}[i]
		}),
		Entry("MusicBrainz release group id", "musicBrainz.releaseGroupId:0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", func(al *model.Album, i int) {
			al.MbzReleaseGroupID = []string{"", "0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", ""}[i]
			al.MbzAlbumID = []string{"0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", "", ""}[i]
		}),
		Entry("album gain of zero, a real value", "replayGain.albumGain:0", func(al *model.Album, i int) {
			al.RGAlbumGain = []*float64{nil, new(0.0), new(-3.0)}[i]
		}),
		Entry("album peak", "replayGain.albumPeak:0.5", func(al *model.Album, i int) {
			al.RGAlbumPeak = []*float64{new(0.25), new(0.5), nil}[i]
			al.RGAlbumGain = []*float64{nil, nil, new(0.5)}[i]
		}),
		Entry("recording date", "dates.recordingDate:2002", func(al *model.Album, i int) {
			al.Date = []string{"2001", "2002", "2003"}[i]
			al.ReleaseDate = []string{"2002", "", ""}[i]
		}),
		Entry("original date", "dates.originalDate:2002", func(al *model.Album, i int) {
			al.OriginalDate = []string{"2001", "2002", "2003"}[i]
			al.Date = []string{"2002", "", ""}[i]
		}),
		Entry("release date", "dates.releaseDate:2002", func(al *model.Album, i int) {
			al.ReleaseDate = []string{"2001", "2002", "2003"}[i]
			al.OriginalDate = []string{"2002", "", ""}[i]
		}),
		Entry("addedAt", "addedAt:between:2020-01-04,2020-01-06", func(al *model.Album, i int) {
			al.CreatedAt = time.Date(2020, 1, 1+4*i, 0, 0, 0, 0, time.UTC)
			al.UpdatedAt = time.Date(2020, 1, 5-4*i, 0, 0, 0, 0, time.UTC)
		}),
		Entry("updatedAt", "updatedAt:between:2020-01-04,2020-01-06", func(al *model.Album, i int) {
			al.UpdatedAt = time.Date(2020, 1, 1+4*i, 0, 0, 0, 0, time.UTC)
			al.CreatedAt = time.Date(2020, 1, 5-4*i, 0, 0, 0, 0, time.UTC)
		}),
		Entry("release-level tag", "tags.releasetype:live", func(al *model.Album, i int) {
			al.Tags = model.Tags{"releasetype": {[]string{"album", "live", "album"}[i]}}
		}),
		Entry("release-level tag, ignoring case", "tags.releasetype:LIVE", func(al *model.Album, i int) {
			al.Tags = model.Tags{"releasetype": {[]string{"album", "Live", "album"}[i]}}
		}),
		Entry("release-level tag id", "tags.releasetype.id:"+model.NewTag("releasetype", "live").ID, func(al *model.Album, i int) {
			al.Tags = model.Tags{"releasetype": {[]string{"album", "Live", "album"}[i]}}
		}),
		Entry("genre name, ignoring case", "genres.name:JAZZ", func(al *model.Album, i int) {
			al.Tags = model.Tags{"genre": {[]string{"Rock", "Jazz", "Rock"}[i]}}
		}),
		Entry("participant id", "participants.composer.id:ann", func(al *model.Album, i int) {
			al.Participants = model.Participants{
				model.RoleComposer:    {[]model.Participant{bob, ann, bob}[i]},
				model.RoleAlbumArtist: {[]model.Participant{ann, bob, bob}[i]},
			}
		}),
		Entry("participant name", "participants.composer.name:Ann", func(al *model.Album, i int) {
			al.Participants = model.Participants{
				model.RoleComposer:    {[]model.Participant{bob, ann, bob}[i]},
				model.RoleAlbumArtist: {[]model.Participant{ann, bob, bob}[i]},
			}
		}),
	)

	It("filters release artist sub-roles independently of other credits and skips unknown artists", func() {
		guitar := model.Participant{Artist: ann.Artist, SubRole: "Guitar"}
		voice := model.Participant{Artist: bob.Artist, SubRole: "Vocals"}
		unknown := model.Participant{ID: consts.UnknownArtistID, Name: consts.UnknownArtist, SubRole: "Guitar"}
		alias := model.Participant{ID: "alias", Name: consts.UnknownArtist, SubRole: "Guitar"}
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID, alias.Artist)
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "x1", Name: "A", Participants: model.Participants{model.RoleArtist: {guitar}}},
			model.Album{ID: "x2", Name: "B", Participants: model.Participants{model.RoleAlbumArtist: {voice, guitar}, model.RoleArtist: {voice}}},
			model.Album{ID: "x3", Name: "C", Participants: model.Participants{model.RoleAlbumArtist: {unknown}, model.RoleArtist: {alias}}})
		Expect(filtered("participants.releaseartist.subRole:in:Drums,Guitar")).To(Equal([]string{"x2"}))
		Expect(filtered("participants.releaseartist.subRole:ne:Guitar")).To(Equal([]string{"x1", "x3"}))
		Expect(filtered("participants.artist.subRole:startsWith:gui", "participants.artist.subRole:endsWith:als")).To(Equal([]string{"x1", "x2"}))
	})

	It("scopes release MusicBrainz ID matches and totals to the caller's visible artists", func() {
		const visible = "ac32e59e-5674-4ee0-9f4d-cba20193ce12"
		const private = "b1356cbb-10e6-4df5-8d38-ad0eff63465c"
		guest := model.Artist{ID: "guest", Name: "Guest", MbzArtistID: visible}
		other := model.Artist{ID: "other", Name: "Other", MbzArtistID: private}
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID, guest)
		persistencetest.PutArtists(ctx, realDS, 2, other)
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "x1", Name: "A", Participants: model.Participants{model.RoleAlbumArtist: {{Artist: other}}}},
			model.Album{ID: "x2", Name: "B", Participants: model.Participants{model.RoleArtist: {ann}, model.RoleComposer: {{Artist: guest}}}},
			model.Album{ID: "x3", Name: "C"})
		Expect(filtered("musicBrainz.artistIds:" + private)).To(Equal([]string{"x1"}))
		grant = defaultLibraryUserGrant(ctx, api)
		Expect(filtered("musicBrainz.artistIds:notIn:" + private + "," + visible)).To(Equal([]string{"x1", "x3"}))
		w := api.call(http.MethodGet, "/api/v1/releases?filter=musicBrainz.artistIds:in:"+private+","+visible+"&include=musicBrainz.artistIds&limit=1", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var rl ReleaseList
		decodeJSON(w, &rl)
		Expect(rl.Total).To(HaveValue(Equal(1)))
		Expect(releaseIDs(rl.Items)).To(Equal([]string{"x2"}))
		Expect(rl.Items[0].MusicBrainz.ArtistIds).To(HaveValue(Equal(map[string]string{"guest": visible})))
	})

	It("filters the [Unknown Artist] placeholder, which the response hides, as no artist", func() {
		unknown := model.ParticipantList{{ID: consts.UnknownArtistID, Name: consts.UnknownArtist}}
		mixed := model.ParticipantList{ann, unknown[0]}
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "known", Name: "Known", Participants: model.Participants{
				model.RoleAlbumArtist: {ann}, model.RoleArtist: {ann}}},
			model.Album{ID: "anon", Name: "Anon", Participants: model.Participants{model.RoleAlbumArtist: unknown, model.RoleArtist: unknown}},
			model.Album{ID: "mixed", Name: "Mixed", Participants: model.Participants{model.RoleAlbumArtist: mixed, model.RoleArtist: mixed}},
			model.Album{ID: "unknown", Name: consts.UnknownAlbum},
		)
		Expect(filtered("name:ne:x")).To(ConsistOf("known", "anon", "mixed"))
		Expect(filtered("artists.name:ne:Bob")).To(ConsistOf("known", "anon", "mixed"))
		Expect(filtered("artists.id:ne:ann")).To(ConsistOf("anon"))
		Expect(filtered("artists.id:ann")).To(ConsistOf("known", "mixed"))
		Expect(filtered("participants.artist.name:Ann")).To(ConsistOf("known", "mixed"))
		Expect(filtered("participants.releaseartist.name:Ann")).To(ConsistOf("known", "mixed"))
		Expect(filtered("artists.id:" + consts.UnknownArtistID)).To(BeEmpty())
		Expect(filtered("artists.name:contains:unknown")).To(BeEmpty())
		Expect(filtered("artists.name:Bob", "artists.name:"+consts.UnknownArtist)).To(BeEmpty())
		Expect(filtered("participants.artist.name:" + consts.UnknownArtist)).To(BeEmpty())
		Expect(filtered("participants.releaseartist.id:" + consts.UnknownArtistID)).To(BeEmpty())
	})

	It("never matches a year the response sends as null", func() {
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "dated", Name: "Dated", MaxYear: 2000},
			model.Album{ID: "undated", Name: "Undated"})
		Expect(filtered("year:ne:2000")).To(BeEmpty())
	})

	It("never returns releases from libraries the user cannot access", func() {
		persistencetest.PutAlbums(ctx, realDS, model.Album{ID: "mine", Name: "Mine"},
			model.Album{ID: "other", Name: "Other", LibraryID: 2})
		grant = defaultLibraryUserGrant(ctx, api)
		Expect(filtered("library.id:2")).To(BeEmpty())
		Expect(filtered("name:ne:x")).To(Equal([]string{"mine"}))
	})

	DescribeTable("rejects a bad filter with a 400 on field filter",
		func(filter, message string) {
			w := api.call(http.MethodGet, "/api/v1/releases?"+url.Values{"filter": {filter}}.Encode(), grant, nil)
			expectValidationError(w, "filter")
			Expect((*decodeProblem(w).Errors)[0].Message).To(ContainSubstring(message))
		},
		Entry("a track field", "title:x", "unknown field"),
		Entry("a track extra", "audio.codec:mp3", "unknown field"),
		Entry("sortable but not filterable", "displayArtist:Ann", "unknown field"),
		Entry("a track-level tag", "tags.musicbrainz_workid:0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", "unknown field"),
		Entry("the criteria name", "album:x", "unknown field"),
		Entry("operator the field's mark leaves out", "artists.id:contains:a", "artists.id does not allow contains"),
		Entry("role no release has", "participants.maincredit.name:x", "unknown field"),
	)
})
