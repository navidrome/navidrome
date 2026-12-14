package apiv1

import (
	"context"
	"net/http"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("GET /tags/{name}", func() {
	var ctx context.Context
	var api testClient
	var grant string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		Expect(realDS.Tag().SyncBrowsableTags(ctx)).To(Succeed())
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
	})

	list := func(path, bearer string) TagValueList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/tags/"+path, bearer, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var page TagValueList
		decodeJSON(w, &page)
		return page
	}

	It("returns the genre references a client can use to filter tracks", func() {
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, model.NewTag("genre", "Jazz"), model.NewTag("genre", "Rock"))).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{"genre": {"Jazz", "Rock"}}},
			model.MediaFile{ID: "b", Tags: model.Tags{"genre": {"Rock"}}},
		)

		page := list("genre", grant)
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

	It("applies ids and descending order before paging custom tag values", func() {
		tags := model.Tags{"mood": {"bright", "calm", "dreamy", "quiet"}}
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, tags.FlattenAll()...)).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "a", Tags: tags})

		bright, calm, quiet := model.NewTag("mood", "bright"), model.NewTag("mood", "calm"), model.NewTag("mood", "quiet")
		page := list("mood?ids="+bright.ID+","+calm.ID+","+quiet.ID+"&sort=-name&limit=1&offset=2", grant)
		Expect(page).To(Equal(TagValueList{
			Items: []EntityRef{{Id: bright.ID, Name: "bright"}}, Total: 3, Limit: 1, Offset: 2,
		}))
	})

	It("filters values that contain the text, ignoring case and treating wildcards literally", func() {
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "a", Tags: model.Tags{
			"mood": {"Calm", "becalmed", "happy", "50% off", "50 off", "a_b", "axb"},
		}})

		page := list("mood?q=CALM", grant)
		Expect(page.Items).To(ConsistOf(HaveField("Name", "becalmed"), HaveField("Name", "Calm")))
		Expect(page.Total).To(Equal(2))
		Expect(list("mood?q=0%25", grant).Items).To(ConsistOf(HaveField("Name", "50% off")))
		Expect(list("mood?q=_", grant).Items).To(ConsistOf(HaveField("Name", "a_b")))
	})

	It("returns distinct ids for case variants of a custom tag", func() {
		tags := model.Tags{"mood": {"calm", "CALM"}}
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, tags.FlattenAll()...)).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Tags: model.Tags{"mood": {"calm"}}},
			model.MediaFile{ID: "b", Tags: model.Tags{"mood": {"CALM"}}},
		)

		page := list("mood", grant)
		Expect(page.Items).To(ConsistOf(HaveField("Name", "calm"), HaveField("Name", "CALM")))
		Expect(page.Items[0].Id < page.Items[1].Id).To(BeTrue())
		for _, value := range page.Items {
			Expect(list("mood?ids="+value.Id, grant).Items).To(ConsistOf(value))
		}
	})

	It("shows an empty page for a supported tag with no values in the caller's libraries", func() {
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		Expect(realDS.Tag().Add(ctx, 2, model.NewTag("grouping", "Private"))).To(Succeed())
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "b", LibraryID: 2, Tags: model.Tags{"grouping": {"Private"}}})
		Expect(list("grouping", grant).Items).To(ConsistOf(HaveField("Name", "Private")))
		page := list("grouping", defaultLibraryUserGrant(ctx, api))
		Expect(page.Items).To(Equal([]EntityRef{}))
		Expect(page.Total).To(BeZero())
	})

	It("keeps a non-browsable tag in track metadata, filters and sorts", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "a", Title: "A", Tags: model.Tags{"isrc": {"US002"}}},
			model.MediaFile{ID: "b", Title: "B", Tags: model.Tags{"isrc": {"US001"}}},
			model.MediaFile{ID: "c", Title: "C", Tags: model.Tags{"isrc": {"GB001"}}},
		)
		expectValidationError(api.call(http.MethodGet, "/api/v1/tags/isrc", grant, nil), "name")
		w := api.call(http.MethodGet, "/api/v1/tracks?include=tags&filter=tags.isrc:startsWith:US&sort=tags.isrc", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tracks TrackList
		decodeJSON(w, &tracks)
		Expect(tracks.Items).To(HaveExactElements(HaveField("Id", "b"), HaveField("Id", "a")))
		Expect(*tracks.Items[0].Tags).To(HaveKeyWithValue("isrc", []string{"US001"}))
	})

	It("rejects unsupported names, including fields stored outside tags", func() {
		for _, name := range []string{"nosuchtag", "title", "Mood", "tags.mood"} {
			expectValidationError(api.call(http.MethodGet, "/api/v1/tags/"+name, grant, nil), "name")
		}
	})

	It("lists genre even when its tag mapping is ignored", func() {
		mappings := model.TagMappings()
		genre := mappings[model.TagGenre]
		DeferCleanup(func() { mappings[model.TagGenre] = genre })
		delete(mappings, model.TagGenre)
		api.router = New(realDS)

		Expect(list("genre", grant).Items).To(BeEmpty())
	})

	It("requires the read scope even for genre", func() {
		w := api.call(http.MethodGet, "/api/v1/tags/genre", api.login([]string{}).Secret, nil)
		Expect(w.Code).To(Equal(http.StatusForbidden))
		Expect(list("genre", api.login([]string{"read"}).Secret).Items).To(BeEmpty())
	})
})
