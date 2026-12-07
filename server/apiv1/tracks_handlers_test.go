package apiv1

import (
	"context"
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func bodyMap(w *httptest.ResponseRecorder) map[string]any {
	var m map[string]any
	decodeJSON(w, &m)
	return m
}

var _ = Describe("GET /tracks/{id}", func() {
	var ctx context.Context
	var api testClient
	var grant string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{
				ID: "t1", Title: "Song One", Album: consts.UnknownAlbum, AlbumID: "al0", Artist: "Artist One",
				Participants: model.Participants{model.RoleArtist: {{ID: "ar1", Name: "Artist One"}}},
				Tags:         model.Tags{"mood": {"happy"}, "genre": {"Rock"}},
			},
			model.MediaFile{ID: "t2", Title: "Gone", Missing: true},
			model.MediaFile{ID: "t3", Title: "Elsewhere", LibraryID: 2},
		)
	})

	It("returns the base fields and no extras", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := bodyMap(w)
		Expect(b).To(HaveKeyWithValue("id", "t1"))
		Expect(b).To(HaveKeyWithValue("title", "Song One"))
		Expect(b).To(HaveKeyWithValue("album", BeNil()))
		Expect(b).To(HaveKeyWithValue("artists", []any{map[string]any{"id": "ar1", "name": "Artist One"}}))
		Expect(b).ToNot(HaveKey("tags"))
		Expect(b).ToNot(HaveKey("participants"))
		Expect(b).ToNot(HaveKey("path"))
	})

	It("adds requested extras", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=participants,tags.mood,path", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := bodyMap(w)
		Expect(b).To(HaveKeyWithValue("participants", map[string]any{
			"artist": []any{map[string]any{"id": "ar1", "name": "Artist One", "subRole": nil}},
		}))
		Expect(b).To(HaveKeyWithValue("tags", map[string]any{"mood": []any{"happy"}}))
		Expect(b).To(HaveKeyWithValue("path", "t1.mp3"))
		Expect(b).ToNot(HaveKey("audio"))
	})

	It("adds the replayGain, musicBrainz, audio and dates extras, with null for values the file lacks", func() {
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{
			ID: "t4", Title: "Detailed",
			RGTrackGain: new(-6.5), RGAlbumPeak: new(0.9),
			MbzRecordingID: "rec-1", MbzAlbumArtistID: "aa-1",
			Codec: "flac", SampleRate: 44100, BitDepth: new(0),
			Date: "2001-02", ReleaseDate: "2003",
		})
		w := api.call(http.MethodGet, "/api/v1/tracks/t4?include=replayGain,musicBrainz,audio,dates", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := bodyMap(w)
		Expect(b).To(HaveKeyWithValue("replayGain", map[string]any{
			"trackGain": -6.5, "trackPeak": nil, "albumGain": nil, "albumPeak": 0.9,
		}))
		Expect(b).To(HaveKeyWithValue("musicBrainz", map[string]any{
			"recordingId": "rec-1", "releaseTrackId": nil, "albumId": nil,
			"releaseGroupId": nil, "artistId": nil, "albumArtistId": "aa-1",
		}))
		Expect(b).To(HaveKeyWithValue("audio", map[string]any{
			"codec": "flac", "sampleRate": 44100.0, "bitDepth": nil, "channels": nil,
		}))
		Expect(b).To(HaveKeyWithValue("dates", map[string]any{
			"date": "2001-02", "originalDate": nil, "releaseDate": "2003",
		}))
	})

	It("returns the whole tag map when tags and tags.mood are both asked", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=tags,tags.mood", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(bodyMap(w)).To(HaveKeyWithValue("tags", map[string]any{"mood": []any{"happy"}, "genre": []any{"Rock"}}))
	})

	It("returns [] for a configured tag the track does not have", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=tags.grouping", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(bodyMap(w)).To(HaveKeyWithValue("tags", map[string]any{"grouping": []any{}}))
	})

	DescribeTable("rejects bad include values with a 400 on field include",
		func(q string) {
			w := api.call(http.MethodGet, "/api/v1/tracks/t1?include="+q, grant, nil)
			Expect(w.Code).To(Equal(http.StatusBadRequest), w.Body.String())
			p := decodeProblem(w)
			Expect(p.Code).To(Equal(ProblemCodeValidation))
			Expect((*p.Errors)[0].Field).To(Equal("include"))
		},
		Entry("unknown extra", "lyrics"),
		Entry("base field", "title"),
		Entry("column under tags", "tags.comment"),
		Entry("wrong case", "tags.Mood"),
		Entry("empty tag", "tags."),
	)

	It("answers 404 for a missing file", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t2", grant, nil)
		Expect(w.Code).To(Equal(http.StatusNotFound), w.Body.String())
	})

	It("answers 404 for a track in a library the user cannot access", func() {
		u := model.User{UserName: "user", Name: "user", NewPassword: "pw"}
		Expect(realDS.User().Put(ctx, &u)).To(Succeed())
		Expect(realDS.User().SetUserLibraries(ctx, u.ID, []int{model.DefaultLibraryID})).To(Succeed())
		userGrant := api.loginAs("user", "pw").Secret

		Expect(api.call(http.MethodGet, "/api/v1/tracks/t1", userGrant, nil).Code).To(Equal(http.StatusOK))
		w := api.call(http.MethodGet, "/api/v1/tracks/t3", userGrant, nil)
		Expect(w.Code).To(Equal(http.StatusNotFound), w.Body.String())
		Expect(api.call(http.MethodGet, "/api/v1/tracks/t3", grant, nil).Code).To(Equal(http.StatusOK))
	})

	It("answers 404 for an unknown id", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/nosuch", grant, nil)
		Expect(w.Code).To(Equal(http.StatusNotFound), w.Body.String())
	})
})
