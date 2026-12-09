package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func bodyMap(w *httptest.ResponseRecorder) map[string]any {
	var m map[string]any
	decodeJSON(w, &m)
	return m
}

// trackItem returns the track a single-track response wraps under "item".
func trackItem(w *httptest.ResponseRecorder) map[string]any {
	GinkgoHelper()
	b := bodyMap(w)
	Expect(b).To(HaveLen(1))
	Expect(b).To(HaveKey("item"))
	return b["item"].(map[string]any)
}

func defaultLibraryUserGrant(ctx context.Context, api testClient) string {
	u := model.User{UserName: "user", Name: "user", NewPassword: "pw"}
	ExpectWithOffset(1, realDS.User().Put(ctx, &u)).To(Succeed())
	ExpectWithOffset(1, realDS.User().SetUserLibraries(ctx, u.ID, []int{model.DefaultLibraryID})).To(Succeed())
	return api.loginWith(creds("user", "pw")).Secret
}

func expectValidationError(w *httptest.ResponseRecorder, field string) {
	GinkgoHelper()
	Expect(w.Code).To(Equal(http.StatusBadRequest), w.Body.String())
	p := decodeProblem(w)
	Expect(p.Code).To(Equal(ProblemCodeValidation))
	Expect((*p.Errors)[0].Field).To(Equal(field))
}

var _ = Describe("GET /tracks/{id}", func() {
	var ctx context.Context
	var api testClient
	var grant, lib2Path string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		lib2Path = GinkgoT().TempDir()
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), lib2Path)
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
		b := trackItem(w)
		Expect(b).To(HaveKeyWithValue("id", "t1"))
		Expect(b).To(HaveKeyWithValue("title", "Song One"))
		Expect(b).To(HaveKeyWithValue("release", BeNil()))
		Expect(b).To(HaveKeyWithValue("artists", []any{map[string]any{"id": "ar1", "name": "Artist One"}}))
		for _, extra := range []string{"tags", "participants", "file", "audio", "library", "genres", "discSubtitle", "displayReleaseArtist", "explicitStatus"} {
			Expect(b).ToNot(HaveKey(extra))
		}
	})

	It("adds requested extras", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=participants,tags.mood,file.path", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := trackItem(w)
		Expect(b).To(HaveKeyWithValue("participants", map[string]any{
			"artist": []any{map[string]any{"id": "ar1", "name": "Artist One", "subRole": nil}},
		}))
		Expect(b).To(HaveKeyWithValue("tags", map[string]any{"mood": []any{"happy"}}))
		Expect(b).To(HaveKeyWithValue("file", map[string]any{"path": "t1.mp3"}))
		Expect(b).ToNot(HaveKey("audio"))
	})

	It("adds the library extra, with its id as a string", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t3?include=library", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(trackItem(w)).To(HaveKeyWithValue("library", map[string]any{"id": "2", "name": "Library 2", "path": lib2Path}))

		w = api.call(http.MethodGet, "/api/v1/tracks/t3?include=library.name", grant, nil)
		Expect(trackItem(w)).To(HaveKeyWithValue("library", map[string]any{"name": "Library 2"}))
	})

	It("sends null for an asked extra the file lacks, and leaves out members not asked", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=displayReleaseArtist,discSubtitle,explicitStatus,releaseArtists,audio.bitRate,file.size,participants.composer", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := trackItem(w)
		Expect(b).To(HaveKeyWithValue("displayReleaseArtist", BeNil()))
		Expect(b).To(HaveKeyWithValue("discSubtitle", BeNil()))
		Expect(b).To(HaveKeyWithValue("explicitStatus", BeNil()))
		Expect(b).To(HaveKeyWithValue("releaseArtists", []any{}))
		Expect(b).To(HaveKeyWithValue("audio", map[string]any{"bitRate": nil}))
		Expect(b).To(HaveKeyWithValue("file", map[string]any{"size": 0.0}))
		Expect(b).To(HaveKeyWithValue("participants", map[string]any{"composer": []any{}}))
	})

	It("adds the replayGain, musicBrainz, audio and dates extras, with null for values the file lacks", func() {
		for _, a := range []model.Artist{{ID: "ar1", Name: "Artist One", MbzArtistID: "mb-1"}, {ID: "ar2", Name: "No Mbid"}, {ID: "ar3", Name: "Composer", MbzArtistID: "mb-3"}} {
			Expect(realDS.Artist().Put(ctx, &a)).To(Succeed())
			Expect(realDS.Library().AddArtist(ctx, model.DefaultLibraryID, a.ID)).To(Succeed())
		}
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{
			ID: "t4", Title: "Detailed",
			RGTrackGain: new(-6.5), RGAlbumPeak: new(0.9),
			MbzRecordingID: "rec-1",
			Participants: model.Participants{
				model.RoleArtist:      {{ID: "ar1", Name: "Artist One"}},
				model.RoleAlbumArtist: {{ID: "ar2", Name: "No Mbid"}},
				model.RoleComposer:    {{ID: "ar3", Name: "Composer"}},
			},
			Codec: "flac", SampleRate: 44100, BitDepth: new(0),
			Date: "2001-02", ReleaseDate: "2003",
		})
		w := api.call(http.MethodGet, "/api/v1/tracks/t4?include=replayGain,musicBrainz,audio,dates", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := trackItem(w)
		Expect(b).To(HaveKeyWithValue("replayGain", map[string]any{
			"trackGain": -6.5, "trackPeak": nil, "albumGain": nil, "albumPeak": 0.9,
		}))
		Expect(b).To(HaveKeyWithValue("musicBrainz", map[string]any{
			"recordingId": "rec-1", "releaseTrackId": nil, "albumId": nil,
			"releaseGroupId": nil, "artistIds": map[string]any{"ar1": "mb-1", "ar3": "mb-3"},
		}))
		Expect(b).To(HaveKeyWithValue("audio", map[string]any{
			"codec": "flac", "bitRate": nil, "sampleRate": 44100.0, "bitDepth": nil, "channels": nil,
		}))
		Expect(b).To(HaveKeyWithValue("dates", map[string]any{
			"recordingDate": "2001-02", "originalDate": nil, "releaseDate": "2003",
		}))
	})

	It("returns the whole tag map when tags and tags.mood are both asked", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=tags,tags.mood", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(trackItem(w)).To(HaveKeyWithValue("tags", map[string]any{"mood": []any{"happy"}, "genre": []any{"Rock"}}))
	})

	It("returns [] for a configured tag the track does not have", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=tags.grouping", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(trackItem(w)).To(HaveKeyWithValue("tags", map[string]any{"grouping": []any{}}))
	})

	DescribeTable("rejects bad include values with a 400 on field include",
		func(q string) {
			expectValidationError(api.call(http.MethodGet, "/api/v1/tracks/t1?include="+q, grant, nil), "include")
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
		userGrant := defaultLibraryUserGrant(ctx, api)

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

var _ = Describe("GET /tracks", func() {
	var ctx context.Context
	var api testClient
	var grant string

	list := func(query string) TrackList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tl TrackList
		decodeJSON(w, &tl)
		return tl
	}
	trackIDs := func(items []Track) []string {
		return slice.Map(items, func(t Track) string { return t.Id })
	}
	expectInvalid := func(query, field string) {
		GinkgoHelper()
		expectValidationError(api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil), field)
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		albums := []string{"Alpha", "beta", "Gamma"}
		var mfs []model.MediaFile
		for i := 25; i >= 1; i-- {
			id := fmt.Sprintf("t%02d", i)
			title := "Song " + id
			if i == 5 || i == 12 || i == 20 {
				title = "Same"
			}
			album := albums[i%3]
			mf := model.MediaFile{
				ID: id, Title: title, OrderTitle: strings.ToLower(title),
				Album: album, AlbumID: "al-" + album, OrderAlbumName: strings.ToLower(album),
			}
			if i%2 == 0 {
				mf.Tags = model.Tags{"mood": {"calm"}}
			}
			mfs = append(mfs, mf)
		}
		persistencetest.PutMediaFiles(ctx, realDS, mfs...)
	})

	It("pages with total, breaking ties in insertion order", func() {
		first := list("sort=title&limit=2")
		Expect(first.Total).To(Equal(25))
		Expect(first.Offset).To(Equal(0))
		Expect(first.Limit).To(Equal(2))
		Expect(trackIDs(first.Items)).To(Equal([]string{"t20", "t12"}))
		next := list("sort=title&limit=2&offset=2")
		Expect(next.Total).To(Equal(25))
		Expect(trackIDs(next.Items)).To(Equal([]string{"t05", "t01"}))
	})

	It("defaults to title order and a page of 100", func() {
		tl := list("")
		Expect(tl.Limit).To(Equal(100))
		Expect(tl.Items).To(HaveLen(25))
		Expect(trackIDs(tl.Items)[:4]).To(Equal([]string{"t20", "t12", "t05", "t01"}))
	})

	It("returns a seed for random and the same order when it is sent back", func() {
		first := list("sort=random&limit=10")
		Expect(first.Seed).ToNot(BeNil())
		Expect(*first.Seed).To(MatchRegexp(`^[A-Za-z0-9_-]{1,64}$`))

		again := list("sort=random&limit=10&seed=" + *first.Seed)
		Expect(trackIDs(again.Items)).To(Equal(trackIDs(first.Items)))
		Expect(again.Seed).To(Equal(first.Seed))

		rest := list("sort=random&limit=20&offset=10&seed=" + *first.Seed)
		Expect(rest.Items).To(HaveLen(15))
		Expect(append(trackIDs(first.Items), trackIDs(rest.Items)...)).To(ConsistOf(trackIDs(list("limit=25").Items)))

		other := list("sort=random&limit=10&seed=other")
		Expect(trackIDs(other.Items)).ToNot(Equal(trackIDs(first.Items)))
	})

	It("omits seed for non-random sorts, even when one is sent", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks?sort=year&seed=abc", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(bodyMap(w)).ToNot(HaveKey("seed"))
	})

	It("restricts to ids, once each", func() {
		tl := list("ids=t01,t01,t03,nosuch")
		Expect(trackIDs(tl.Items)).To(ConsistOf("t01", "t03"))
		Expect(tl.Total).To(Equal(2))
	})

	It("rejects more than 200 ids", func() {
		ids := make([]string, 201)
		for i := range ids {
			ids[i] = fmt.Sprintf("x%d", i)
		}
		expectInvalid("ids="+strings.Join(ids, ","), "ids")
	})

	It("rejects an invalid seed", func() {
		expectInvalid("sort=random&seed=a%20b", "seed")
	})

	// Ranks 0..2 go to s2, s3, s1: an order unlike id and insertion (s1, s2, s3) and title (s3, s1, s2),
	// and every other column ties, so a key that maps to the wrong column or to none fails.
	DescribeTable("sorts by each sortable key",
		func(key string, set func(mf *model.MediaFile, rank int)) {
			titles := map[string]string{"s1": "b", "s2": "c", "s3": "a"}
			ranks := map[string]int{"s2": 0, "s3": 1, "s1": 2}
			stamp := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
			for _, id := range []string{"s1", "s2", "s3"} {
				mf := model.MediaFile{ID: id, Title: titles[id], OrderTitle: titles[id], CreatedAt: stamp, UpdatedAt: stamp}
				set(&mf, ranks[id])
				persistencetest.PutMediaFiles(ctx, realDS, mf)
			}
			Expect(trackIDs(list("ids=s1,s2,s3&sort=" + key).Items)).To(Equal([]string{"s2", "s3", "s1"}))
			Expect(trackIDs(list("ids=s1,s2,s3&sort=-" + key).Items)).To(Equal([]string{"s1", "s3", "s2"}))
		},
		Entry("title", "title", func(mf *model.MediaFile, r int) {
			mf.Title = []string{"x", "y", "z"}[r]
			mf.OrderTitle = mf.Title
		}),
		Entry("release.name", "release.name", func(mf *model.MediaFile, r int) {
			mf.Album = []string{"x", "y", "z"}[r]
			mf.OrderAlbumName = mf.Album
		}),
		Entry("displayArtist", "displayArtist", func(mf *model.MediaFile, r int) {
			mf.Artist = []string{"x", "y", "z"}[r]
			mf.OrderArtistName = mf.Artist
		}),
		Entry("displayReleaseArtist", "displayReleaseArtist", func(mf *model.MediaFile, r int) {
			mf.AlbumArtist = []string{"x", "y", "z"}[r]
			mf.OrderAlbumArtistName = mf.AlbumArtist
		}),
		Entry("trackNumber", "trackNumber", func(mf *model.MediaFile, r int) { mf.TrackNumber = r + 1 }),
		Entry("discNumber", "discNumber", func(mf *model.MediaFile, r int) { mf.DiscNumber = r + 1 }),
		Entry("year", "year", func(mf *model.MediaFile, r int) { mf.Year = 2000 + r }),
		Entry("duration", "duration", func(mf *model.MediaFile, r int) { mf.Duration = float32(100 + r) }),
		Entry("audio.bitRate", "audio.bitRate", func(mf *model.MediaFile, r int) { mf.BitRate = 128 + r }),
		Entry("file.size", "file.size", func(mf *model.MediaFile, r int) { mf.Size = int64(1000 + r) }),
		Entry("file.suffix", "file.suffix", func(mf *model.MediaFile, r int) { mf.Suffix = []string{"aac", "flac", "mp3"}[r] }),
		Entry("addedAt", "addedAt", func(mf *model.MediaFile, r int) {
			mf.CreatedAt = time.Date(2020, 1, 1+r, 0, 0, 0, 0, time.UTC)
		}),
		Entry("updatedAt", "updatedAt", func(mf *model.MediaFile, r int) {
			mf.UpdatedAt = time.Date(2020, 1, 1+r, 0, 0, 0, 0, time.UTC)
		}),
		Entry("tags.mood", "tags.mood", func(mf *model.MediaFile, r int) {
			mf.Tags = model.Tags{"mood": {[]string{"x", "y", "z"}[r]}}
		}),
	)

	It("rejects a bad sort with a 400 on field sort", func() {
		expectInvalid("sort=nosuch", "sort")
	})

	It("rejects a bad include with a 400 on field include", func() {
		expectInvalid("include=lyrics", "include")
	})

	It("excludes missing files and inaccessible libraries", func() {
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "gone", Title: "Gone", Missing: true},
			model.MediaFile{ID: "other", Title: "Elsewhere", LibraryID: 2},
		)
		admin := list("limit=100")
		Expect(admin.Total).To(Equal(26))
		Expect(trackIDs(admin.Items)).To(ContainElement("other"))
		Expect(trackIDs(admin.Items)).ToNot(ContainElement("gone"))

		grant = defaultLibraryUserGrant(ctx, api)
		user := list("limit=100&ids=t01,other,gone")
		Expect(trackIDs(user.Items)).To(Equal([]string{"t01"}))
		Expect(user.Total).To(Equal(1))
		Expect(list("limit=100").Total).To(Equal(25))
	})

	It("adds requested extras to every item", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks?include=tags.mood&limit=4", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		items := bodyMap(w)["items"].([]any)
		Expect(items).To(HaveLen(4))
		Expect(items).To(HaveEach(HaveKey("tags")))
		Expect(items[0]).To(HaveKeyWithValue("tags", map[string]any{"mood": []any{"calm"}})) // t20
		Expect(items[2]).To(HaveKeyWithValue("tags", map[string]any{"mood": []any{}}))       // t05
	})
})
