package apiv1

import (
	"context"
	"net/http"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("GET /genres", func() {
	var ctx context.Context
	var api testClient
	var grant string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS, nil)}
		grant = api.setup().Secret
	})

	list := func(query, bearer string) GenreList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/genres"+query, bearer, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var page GenreList
		decodeJSON(w, &page)
		return page
	}

	putGenres := func(genres ...string) {
		GinkgoHelper()
		tags := model.Tags{"genre": genres}
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, tags.FlattenAll()...)).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "a", Tags: tags})
	}

	It("returns the genre references a client can use to filter tracks", func() {
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, model.NewTag("genre", "Jazz"), model.NewTag("genre", "Rock"))).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{"genre": {"Jazz", "Rock"}}},
			model.MediaFile{ID: "b", Tags: model.Tags{"genre": {"Rock"}}},
		)

		page := list("", grant)
		Expect(page.Items).To(HaveLen(2))
		Expect(page.Items[0].Name).To(Equal("Jazz"))
		Expect(page.Limit).To(Equal(100))
		w := api.call(http.MethodGet, "/api/v1/tracks?include=genres&filter=genres.id:"+page.Items[0].Id, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK))
		var tracks TrackList
		decodeJSON(w, &tracks)
		Expect(tracks.Items).To(ConsistOf(HaveField("Id", "a")))
		Expect(*tracks.Items[0].Genres).To(Equal(page.Items))
	})

	It("filters tracks by genre name ignoring case", func() {
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, model.NewTag("genre", "Rock"))).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{"genre": {"Rock"}}},
			model.MediaFile{ID: "b", Tags: model.Tags{"genre": {"rock"}}},
			model.MediaFile{ID: "c", Tags: model.Tags{"genre": {"Jazz"}}},
		)
		w := api.call(http.MethodGet, "/api/v1/tracks?filter=genres.name:ROCK", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tracks TrackList
		decodeJSON(w, &tracks)
		Expect(tracks.Items).To(ConsistOf(HaveField("Id", "a"), HaveField("Id", "b")))
	})

	It("applies q, ids and descending order before paging", func() {
		putGenres("Acid Rock", "Hard Rock", "Jazz", "Rock")
		acid, hard, jazz := model.NewTag("genre", "Acid Rock"), model.NewTag("genre", "Hard Rock"), model.NewTag("genre", "Jazz")
		page := list("?q=ROCK&ids="+acid.ID+","+hard.ID+","+jazz.ID+"&sort=-name&limit=1&offset=1", grant)
		Expect(page).To(Equal(GenreList{
			Items: []EntityRef{{Id: acid.ID, Name: "Acid Rock"}}, Total: 2, Limit: 1, Offset: 1,
		}))
	})

	It("lists genres even when the genre tag mapping is ignored", func() {
		putGenres("Jazz")
		mappings := model.TagMappings()
		genre := mappings[model.TagGenre]
		DeferCleanup(func() { mappings[model.TagGenre] = genre })
		delete(mappings, model.TagGenre)
		api.router = New(realDS, nil)

		Expect(list("", grant).Items).To(ConsistOf(HaveField("Name", "Jazz")))
	})

	It("requires the read scope", func() {
		w := api.call(http.MethodGet, "/api/v1/genres", api.login([]string{}).Secret, nil)
		Expect(w.Code).To(Equal(http.StatusForbidden))
		Expect(list("", api.login([]string{"read"}).Secret).Items).To(BeEmpty())
	})
})
