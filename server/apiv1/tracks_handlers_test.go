package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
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
		Expect(b).To(ContainMap(map[string]any{
			"id":      "t1",
			"title":   "Song One",
			"release": BeNil(),
			"artists": []any{map[string]any{"id": "ar1", "name": "Artist One"}},
		}))
		for _, extra := range []string{"tags", "participants", "file", "audio", "library", "genres", "discSubtitle", "displayReleaseArtist", "explicitStatus", "missing"} {
			Expect(b).ToNot(HaveKey(extra))
		}
	})

	It("adds requested extras", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=participants,tags.mood,file.path", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		b := trackItem(w)
		Expect(b).To(ContainMap(map[string]any{
			"participants": map[string]any{
				"artist": []any{map[string]any{"id": "ar1", "name": "Artist One", "subRole": nil}},
			},
			"tags": map[string]any{"mood": []any{"happy"}},
			"file": map[string]any{"path": "t1.mp3"},
		}))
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
		Expect(b).To(ContainMap(map[string]any{
			"displayReleaseArtist": BeNil(),
			"discSubtitle":         BeNil(),
			"explicitStatus":       BeNil(),
			"releaseArtists":       []any{},
			"audio":                map[string]any{"bitRate": nil},
			"file":                 map[string]any{"size": 0.0},
			"participants":         map[string]any{"composer": []any{}},
		}))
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
		Expect(b).To(ContainMap(map[string]any{
			"replayGain": map[string]any{
				"trackGain": -6.5, "trackPeak": nil, "albumGain": nil, "albumPeak": 0.9,
			},
			"musicBrainz": map[string]any{
				"recordingId": "rec-1", "releaseTrackId": nil, "albumId": nil,
				"releaseGroupId": nil, "artistIds": map[string]any{"ar1": "mb-1", "ar3": "mb-3"},
			},
			"audio": map[string]any{
				"codec": "flac", "bitRate": nil, "sampleRate": 44100.0, "bitDepth": nil, "channels": nil,
			},
			"dates": map[string]any{
				"recordingDate": "2001-02", "originalDate": nil, "releaseDate": "2003",
			},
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

	It("answers 404 for a missing track, which a list with a missing filter returns", func() {
		for _, query := range []string{"", "?include=missing"} {
			w := api.call(http.MethodGet, "/api/v1/tracks/t2"+query, grant, nil)
			Expect(w.Code).To(Equal(http.StatusNotFound), "query %q", query)
			Expect(decodeProblem(w).Code).To(Equal(ProblemCodeNotFound))
		}

		var tl TrackList
		decodeJSON(api.call(http.MethodGet, "/api/v1/tracks?ids=t2&filter=missing:true&include=missing", grant, nil), &tl)
		Expect(tl.Items).To(HaveLen(1))
		Expect(tl.Items[0].Id).To(Equal("t2"))
		Expect(tl.Items[0].Missing).To(HaveValue(BeTrue()))

		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=missing", grant, nil)
		Expect(trackItem(w)).To(HaveKeyWithValue("missing", false))
	})

	It("hides the library's server path from a regular user", func() {
		userGrant := defaultLibraryUserGrant(ctx, api)

		w := api.call(http.MethodGet, "/api/v1/tracks/t1?include=library", userGrant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(trackItem(w)).To(HaveKeyWithValue("library", map[string]any{"id": "1", "name": "Music Library"}))

		w = api.call(http.MethodGet, "/api/v1/tracks?include=library.path", userGrant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(bodyMap(w)["items"]).To(HaveEach(HaveKeyWithValue("library", BeEmpty())))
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
		Expect(first.Total).To(HaveValue(Equal(25)))
		Expect(first.Offset).To(Equal(0))
		Expect(first.Limit).To(Equal(2))
		Expect(trackIDs(first.Items)).To(Equal([]string{"t20", "t12"}))
		next := list("sort=title&limit=2&offset=2")
		Expect(next.Total).To(HaveValue(Equal(25)))
		Expect(trackIDs(next.Items)).To(Equal([]string{"t05", "t01"}))
		last := list("sort=title&limit=2&offset=24")
		Expect(last.Total).To(HaveValue(Equal(25)))
		Expect(last.Items).To(HaveLen(1))
		past := list("sort=title&limit=2&offset=30")
		Expect(past.Total).To(HaveValue(Equal(25)))
		Expect(past.Items).To(BeEmpty())
	})

	It("leaves total null with total=false, on full and short pages", func() {
		full := list("sort=title&limit=2&total=false")
		Expect(full.Total).To(BeNil())
		Expect(trackIDs(full.Items)).To(Equal([]string{"t20", "t12"}))
		short := list("sort=title&limit=2&offset=24&total=false")
		Expect(short.Total).To(BeNil())
		Expect(short.Items).To(HaveLen(1))
		Expect(list("limit=2&total=true").Total).To(HaveValue(Equal(25)))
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
		Expect(tl.Total).To(HaveValue(Equal(2)))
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
		Entry("artists.name", "artists.name", func(mf *model.MediaFile, r int) {
			mf.Artist = []string{"x", "y", "z"}[r]
			mf.OrderArtistName = mf.Artist
		}),
		Entry("releaseArtists.name", "releaseArtists.name", func(mf *model.MediaFile, r int) {
			mf.AlbumArtist = []string{"x", "y", "z"}[r]
			mf.OrderAlbumArtistName = mf.AlbumArtist
		}),
		Entry("trackNumber", "trackNumber", func(mf *model.MediaFile, r int) { mf.TrackNumber = r + 1 }),
		Entry("discNumber", "discNumber", func(mf *model.MediaFile, r int) { mf.DiscNumber = r + 1 }),
		Entry("year", "year", func(mf *model.MediaFile, r int) { mf.Year = 2000 + r }),
		Entry("duration", "duration", func(mf *model.MediaFile, r int) { mf.Duration = float32(100 + r) }),
		Entry("first genre", "genres.name", func(mf *model.MediaFile, r int) {
			mf.Tags = model.Tags{"genre": {[]string{"Jazz", "Pop", "Rock"}[r], []string{"Soul", "Folk", "Blues"}[r]}}
		}),
		Entry("audio.codec", "audio.codec", func(mf *model.MediaFile, r int) { mf.Codec = []string{"aac", "flac", "mp3"}[r] }),
		Entry("audio.bitRate", "audio.bitRate", func(mf *model.MediaFile, r int) { mf.BitRate = 128 + r }),
		Entry("audio.sampleRate", "audio.sampleRate", func(mf *model.MediaFile, r int) { mf.SampleRate = []int{8000, 44100, 96000}[r] }),
		Entry("audio.bitDepth", "audio.bitDepth", func(mf *model.MediaFile, r int) { mf.BitDepth = new([]int{8, 16, 24}[r]) }),
		Entry("audio.channels", "audio.channels", func(mf *model.MediaFile, r int) { mf.Channels = r + 1 }),
		Entry("file.path", "file.path", func(mf *model.MediaFile, r int) { mf.Path = []string{"a/z", "b/y", "c/x"}[r] + ".mp3" }),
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
		Expect(admin.Total).To(HaveValue(Equal(26)))
		Expect(trackIDs(admin.Items)).To(ContainElement("other"))
		Expect(trackIDs(admin.Items)).ToNot(ContainElement("gone"))

		grant = defaultLibraryUserGrant(ctx, api)
		user := list("limit=100&ids=t01,other,gone")
		Expect(trackIDs(user.Items)).To(Equal([]string{"t01"}))
		Expect(user.Total).To(HaveValue(Equal(1)))
		Expect(list("limit=100").Total).To(HaveValue(Equal(25)))
	})

	It("lists missing files when a filter names missing", func() {
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "gone", Title: "Gone", Missing: true})
		Expect(trackIDs(list("filter=missing:true").Items)).To(Equal([]string{"gone"}))
		Expect(list("filter=missing:false&limit=100").Total).To(HaveValue(Equal(25)))
		Expect(list("filter=missing:true&filter=missing:false&limit=100").Total).To(HaveValue(Equal(26)))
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

	Describe("release sorts", func() {
		const ids = "ids=gh1-A,gh1-B,gh2-A,gh2-B,ar-Because"

		BeforeEach(func() {
			persistencetest.PutAlbums(ctx, realDS,
				model.Album{ID: "al-gh1", Name: "Greatest Hits", MaxYear: 1981, CreatedAt: time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)},
				model.Album{ID: "al-gh2", Name: "Greatest Hits", MaxYear: 1977, CreatedAt: time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)},
				model.Album{ID: "al-ar", Name: "Abbey Road", MaxYear: 1969, CreatedAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)},
			)
			track := func(id, title, albumID, album string) model.MediaFile {
				return model.MediaFile{ID: id, Title: title, OrderTitle: strings.ToLower(title),
					AlbumID: albumID, Album: album, OrderAlbumName: strings.ToLower(album)}
			}
			persistencetest.PutMediaFiles(ctx, realDS,
				track("gh1-A", "A", "al-gh1", "Greatest Hits"), track("gh2-A", "A", "al-gh2", "Greatest Hits"),
				track("gh1-B", "B", "al-gh1", "Greatest Hits"), track("gh2-B", "B", "al-gh2", "Greatest Hits"),
				track("ar-Because", "Because", "al-ar", "Abbey Road"),
			)
		})

		It("sorts by a release's year through the release", func() {
			Expect(trackIDs(list(ids + "&sort=-release.year,title").Items)).
				To(Equal([]string{"gh1-A", "gh1-B", "gh2-A", "gh2-B", "ar-Because"}))
		})

		It("sorts by the time a release was added", func() {
			Expect(trackIDs(list(ids + "&sort=release.addedAt,title").Items)).
				To(Equal([]string{"gh2-A", "gh2-B", "ar-Because", "gh1-A", "gh1-B"}))
		})

		It("keeps same-name releases apart when release.name is not the last key", func() {
			Expect(trackIDs(list(ids + "&sort=release.name,title").Items)).
				To(Equal([]string{"ar-Because", "gh1-A", "gh1-B", "gh2-A", "gh2-B"}))
		})
	})

	// Inserted as Same, SAME, Same with one normalized value: the exact value groups them, binary "SAME" first.
	DescribeTable("keeps exact values together when they normalize the same",
		func(key string, set func(mf *model.MediaFile, value string)) {
			for i, value := range []string{"Same", "SAME", "Same"} {
				mf := model.MediaFile{ID: fmt.Sprintf("x%d", i+1), AlbumID: fmt.Sprintf("al-x%d", i+1)}
				set(&mf, value)
				persistencetest.PutMediaFiles(ctx, realDS, mf)
			}
			Expect(trackIDs(list("ids=x1,x2,x3&sort=" + key).Items)).To(Equal([]string{"x2", "x1", "x3"}))
		},
		Entry("title", "title", func(mf *model.MediaFile, v string) { mf.Title, mf.OrderTitle = v, "same" }),
		Entry("release.name", "release.name", func(mf *model.MediaFile, v string) { mf.Album, mf.OrderAlbumName = v, "same" }),
		Entry("displayArtist", "displayArtist", func(mf *model.MediaFile, v string) { mf.Artist, mf.OrderArtistName = v, "same" }),
		Entry("displayReleaseArtist", "displayReleaseArtist", func(mf *model.MediaFile, v string) {
			mf.AlbumArtist, mf.OrderAlbumArtistName = v, "same"
		}),
	)
})

var _ = Describe("GET /tracks filters", func() {
	var ctx context.Context
	var api testClient
	var grant string

	filtered := func(filters ...string) []string {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/tracks?"+url.Values{"filter": filters}.Encode(), grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tl TrackList
		decodeJSON(w, &tl)
		Expect(tl.Total).To(HaveValue(Equal(len(tl.Items))))
		return slice.Map(tl.Items, func(t Track) string { return t.Id })
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID, model.Artist{ID: "ann", Name: "Ann"}, model.Artist{ID: "bob", Name: "Bob"})
		// Custom tags, as a config would map them.
		mappings := model.TagMappings()
		mappings["apiv1rank"] = model.TagConf{Type: model.TagTypeInteger}
		mappings["apiv1day"] = model.TagConf{Type: model.TagTypeDate}
		DeferCleanup(func() { delete(mappings, "apiv1rank"); delete(mappings, "apiv1day") })
		criteria.AddNumericTags([]string{"apiv1rank"})
		criteria.AddTagNames([]string{"apiv1day"})
		Expect(realDS.Tag().Add(ctx, model.DefaultLibraryID, model.NewTag("genre", "Rock"), model.NewTag("genre", "Jazz"))).To(Succeed())
		ann := model.Participants{model.RoleArtist: {{ID: "ann", Name: "Ann"}}}
		day := func(d int) time.Time { return time.Date(2020, 1, d, 0, 0, 0, 0, time.UTC) }
		// Title order: f1, f4, f2, f3. f4 is in library 2.
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "f1", Title: "Alpha", OrderTitle: "alpha", Year: 1990, CreatedAt: day(1), AlbumID: "al1", Participants: ann,
				Tags: model.Tags{"mood": {"calm"}, "genre": {"Rock"}, "apiv1rank": {"1"}, "apiv1day": {"2001"},
					"musicbrainz_workid": {"0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e"}},
				MbzRecordingID: "0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e", ExplicitStatus: "e", RGTrackGain: new(0.0), ReleaseDate: "2001"},
			model.MediaFile{ID: "f2", Title: "Beta", OrderTitle: "beta", Year: 2000, CreatedAt: day(5), Compilation: true, AlbumID: "al2", Duration: 123.45,
				Participants: model.Participants{model.RoleArtist: {{ID: "bob", Name: "Bob"}}, model.RoleAlbumArtist: {{ID: "ann", Name: "Ann"}},
					model.RoleComposer: {{ID: "bob", Name: "Bob"}}},
				Tags:           model.Tags{"mood": {"happy"}, "genre": {"Jazz"}, "apiv1rank": {"3"}, "apiv1day": {"2001-05"}},
				ExplicitStatus: "c", RGTrackGain: new(-3.5), ReleaseDate: "2001-05"},
			model.MediaFile{ID: "f3", Title: "Gamma", OrderTitle: "gamma", Year: 2010, CreatedAt: day(9), AlbumID: "al1",
				Participants: model.Participants{model.RoleArtist: {{ID: "ann", Name: "Ann"}}, model.RoleComposer: {{ID: "ann", Name: "Ann"}}},
				Tags:         model.Tags{"mood": {"calm"}, "genre": {"Rock", "Jazz"}, "apiv1rank": {"5"}, "apiv1day": {"2001-05-12"}}},
			model.MediaFile{ID: "f4", Title: "Alphabet", OrderTitle: "alphabet", Year: 2000, CreatedAt: day(5), LibraryID: 2,
				Tags: model.Tags{"mood": {"calm"}, "apiv1rank": {"1", "5"}}},
		)
	})

	DescribeTable("filters by each operator of each type",
		func(filter string, want ...string) {
			Expect(filtered(filter)).To(Equal(want))
		},
		Entry("string eq, exact case", "title:eq:Alpha", "f1"),
		Entry("bare value is eq", "title:Alpha", "f1"),
		Entry("string ne", "title:ne:Alpha", "f4", "f2", "f3"),
		Entry("string contains", "title:contains:PHA", "f1", "f4"),
		Entry("string startsWith", "title:startsWith:al", "f1", "f4"),
		Entry("string endsWith", "title:endsWith:a", "f1", "f2", "f3"),
		Entry("string in", "title:in:Alpha,Gamma", "f1", "f3"),
		Entry("string notIn", "title:notIn:Alpha,Gamma", "f4", "f2"),
		Entry("number eq", "year:2000", "f4", "f2"),
		Entry("number ne", "year:ne:2000", "f1", "f3"),
		Entry("number gt", "year:gt:2000", "f3"),
		Entry("number gte", "year:gte:2000", "f4", "f2", "f3"),
		Entry("number lt", "year:lt:2000", "f1"),
		Entry("number lte", "year:lte:2000", "f1", "f4", "f2"),
		Entry("number in", "year:in:1990,2010", "f1", "f3"),
		Entry("number notIn", "year:notIn:1990,2010", "f4", "f2"),
		Entry("number between, both ends included", "year:between:1990,2000", "f1", "f4", "f2"),
		Entry("float eq matches the value the response shows", "duration:123.45", "f2"),
		Entry("float between includes its low end", "duration:between:123.45,200", "f2"),
		Entry("date before", "addedAt:before:2020-01-07", "f1", "f4", "f2"),
		Entry("date after, as a timestamp", "addedAt:after:2020-01-07T12:00:00Z", "f3"),
		Entry("date between", "addedAt:between:2020-01-02,2020-01-10", "f4", "f2", "f3"),
		Entry("boolean eq", "compilation:true", "f2"),
		Entry("boolean eq false", "compilation:eq:false", "f1", "f4", "f3"),
		Entry("tag", "tags.mood:calm", "f1", "f4", "f3"),
		Entry("tag ne: no value matches", "tags.mood:ne:calm", "f2"),
		Entry("numeric tag gte", "tags.apiv1rank:gte:3", "f4", "f2", "f3"),
		Entry("numeric tag between needs one value within both ends", "tags.apiv1rank:between:2,4", "f2"),
		Entry("date tag eq", "tags.apiv1day:2001-05", "f2"),
		Entry("date tag before, a shorter date first", "tags.apiv1day:before:2001-05-12", "f1", "f2"),
		Entry("date tag between", "tags.apiv1day:between:2001-05,2001-12", "f2", "f3"),
		Entry("uuid, in any case", "musicBrainz.recordingId:0B6A1F7E-5E4A-4C42-9C1E-6F1D2B3C4D5E", "f1"),
		Entry("explicit status, as the response sends it", "explicitStatus:explicit", "f1"),
		Entry("explicit status notIn, leaving out tracks with none", "explicitStatus:notIn:clean", "f1"),
		Entry("replay gain of zero, a real value", "replayGain.trackGain:0", "f1"),
		Entry("replay gain lt", "replayGain.trackGain:lt:0", "f2"),
		Entry("release date before", "dates.releaseDate:before:2001-05", "f1"),
		Entry("release date ne, leaving out tracks with none", "dates.releaseDate:ne:2001", "f2"),
		Entry("participant name", "participants.composer.name:Bob", "f2"),
		Entry("participant id", "participants.composer.id:ann", "f3"),
		Entry("participant id notIn", "participants.composer.id:notIn:bob", "f1", "f4", "f3"),
		Entry("release artist participant id", "participants.releaseartist.id:ann", "f2"),
		Entry("uuid tag, in any case", "tags.musicbrainz_workid:0B6A1F7E-5E4A-4C42-9C1E-6F1D2B3C4D5E", "f1"),
		Entry("genre in", "genres.name:in:Jazz", "f2", "f3"),
		Entry("artist name", "artists.name:Ann", "f1", "f3"),
		Entry("artist name contains", "artists.name:contains:o", "f2"),
		Entry("release id", "release.id:al1", "f1", "f3"),
		Entry("artist id", "artists.id:ann", "f1", "f3"),
		Entry("artist id notIn, keeping tracks with no artist", "artists.id:notIn:ann", "f4", "f2"),
		Entry("release artist id", "releaseArtists.id:ann", "f2"),
		Entry("genre id", "genres.id:"+model.NewTag("genre", "Jazz").ID, "f2", "f3"),
		Entry("genre id ne", "genres.id:ne:"+model.NewTag("genre", "Jazz").ID, "f1", "f4"),
		Entry("library", "library.id:2", "f4"),
	)

	It("matches any nonempty sub-role within the requested credit and negates the whole set", func() {
		ann := model.Artist{ID: "ann", Name: "Ann"}
		bob := model.Artist{ID: "bob", Name: "Bob"}
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "f5", Title: "Z", Participants: model.Participants{
				model.RolePerformer: {{Artist: ann}, {Artist: bob, SubRole: "Bass Guitar"}, {Artist: ann, SubRole: "Vocals"}}}},
			model.MediaFile{ID: "f6", Title: "Z", Participants: model.Participants{
				model.RolePerformer: {{Artist: bob}}, model.RoleAlbumArtist: {{Artist: ann, SubRole: "Bass Guitar"}}}})
		Expect(filtered("participants.performer.subRole:contains:guitar")).To(Equal([]string{"f5"}))
		Expect(filtered("participants.releaseartist.subRole:Bass Guitar")).To(Equal([]string{"f6"}))
		Expect(filtered("participants.performer.subRole:")).To(BeEmpty())
		Expect(filtered("participants.performer.subRole:ne:Vocals", "title:Z")).To(Equal([]string{"f6"}))
		Expect(filtered("participants.performer.subRole:notIn:Drums,Bass Guitar")).To(ConsistOf("f1", "f2", "f3", "f4", "f6"))
	})

	It("matches the visible participant MusicBrainz IDs returned for a track", func() {
		const visible = "ac32e59e-5674-4ee0-9f4d-cba20193ce12"
		const private = "b1356cbb-10e6-4df5-8d38-ad0eff63465c"
		const hidden = "c1356cbb-10e6-4df5-8d38-ad0eff63465c"
		guest := model.Artist{ID: "guest", Name: "Guest", MbzArtistID: strings.ToUpper(visible)}
		other := model.Artist{ID: "other", Name: "Other", MbzArtistID: private}
		byID := model.Artist{ID: consts.UnknownArtistID, Name: "Placeholder", MbzArtistID: hidden}
		byName := model.Artist{ID: "alias", Name: consts.UnknownArtist, MbzArtistID: hidden}
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID, guest, byID, byName)
		persistencetest.PutArtists(ctx, realDS, 2, other)
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "f5", Title: "Z", Participants: model.Participants{
				model.RoleArtist: {{Artist: byID}, {Artist: byName}, {Artist: other}}, model.RoleComposer: {{Artist: guest}}}},
			model.MediaFile{ID: "f6", Title: "Z", MbzArtistID: visible, Participants: model.Participants{model.RoleArtist: {{Artist: other}}}},
			model.MediaFile{ID: "f7", Title: "Z", LibraryID: 2, Participants: model.Participants{model.RoleArtist: {{Artist: guest}}}})
		Expect(filtered("musicBrainz.artistIds:" + private)).To(ConsistOf("f5", "f6"))
		Expect(filtered("musicBrainz.artistIds:" + hidden)).To(BeEmpty())
		grant = defaultLibraryUserGrant(ctx, api)
		Expect(filtered("musicBrainz.artistIds:" + private)).To(BeEmpty())
		Expect(filtered("musicBrainz.artistIds:ne:" + visible)).To(ConsistOf("f1", "f2", "f3", "f6"))
		w := api.call(http.MethodGet, "/api/v1/tracks?filter=musicBrainz.artistIds:in:"+private+","+visible+"&include=musicBrainz.artistIds&limit=1", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tl TrackList
		decodeJSON(w, &tl)
		Expect(tl.Total).To(HaveValue(Equal(1)))
		Expect(tl.Items).To(HaveLen(1))
		Expect(tl.Items[0].Id).To(Equal("f5"))
		Expect(tl.Items[0].MusicBrainz.ArtistIds).To(HaveValue(Equal(map[string]string{"guest": strings.ToUpper(visible)})))
	})

	It("never matches a field the track has no value for, as the response sends it null", func() {
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "f5", Title: "Zeta", OrderTitle: "zeta"})
		Expect(filtered("year:lt:1995")).To(Equal([]string{"f1"}))
		Expect(filtered("year:ne:2000")).To(Equal([]string{"f1", "f3"}))
		Expect(filtered("discSubtitle:ne:x")).To(BeEmpty())
	})

	It("filters addedAt by the timestamp RecentlyAddedBy picks, as the response does", func() {
		conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByModTime })
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "f5", Title: "Zeta", OrderTitle: "zeta",
			CreatedAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2020, 1, 20, 0, 0, 0, 0, time.UTC)})
		Expect(filtered("addedAt:after:2020-01-15")).To(Equal([]string{"f5"}))
	})

	It("filters after the addedAt the response sent, leaving out a track added earlier in the same second", func() {
		at := time.Date(2020, 1, 20, 0, 0, 0, 0, time.UTC)
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "f5", Title: "Zeta", OrderTitle: "zeta", CreatedAt: at.Add(200 * time.Millisecond)},
			model.MediaFile{ID: "f6", Title: "Eta", OrderTitle: "eta", CreatedAt: at.Add(700 * time.Millisecond)})
		w := api.call(http.MethodGet, "/api/v1/tracks/f5", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		Expect(filtered("addedAt:after:" + trackItem(w)["addedAt"].(string))).To(Equal([]string{"f6"}))
	})

	It("never matches the [Unknown Album] placeholder, and filters the [Unknown Artist] one as no artist", func() {
		unknownArtist := model.Artist{ID: consts.UnknownArtistID, Name: consts.UnknownArtist}
		persistencetest.PutArtists(ctx, realDS, model.DefaultLibraryID, unknownArtist)
		unknown := model.ParticipantList{{Artist: unknownArtist}}
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "f5", Title: "Zeta", OrderTitle: "zeta",
			Album: consts.UnknownAlbum, AlbumID: "unknown",
			Participants: model.Participants{model.RoleArtist: unknown, model.RoleAlbumArtist: unknown}})
		Expect(filtered("release.name:ne:Foo")).To(Equal([]string{"f1", "f4", "f2", "f3"}))
		Expect(filtered("release.id:unknown")).To(BeEmpty())
		Expect(filtered("artists.name:" + consts.UnknownArtist)).To(BeEmpty())
		Expect(filtered("releaseArtists.name:ne:Ann")).To(Equal([]string{"f1", "f4", "f3", "f5"}))
		Expect(filtered("participants.artist.name:" + consts.UnknownArtist)).To(BeEmpty())
		Expect(filtered("participants.releaseartist.id:" + consts.UnknownArtistID)).To(BeEmpty())
	})

	It("matches % and _ literally in contains, startsWith and endsWith", func() {
		Expect(filtered("title:contains:_")).To(BeEmpty())
		Expect(filtered("title:startsWith:Al%")).To(BeEmpty())
		Expect(filtered("title:endsWith:%a")).To(BeEmpty())
	})

	It("matches any filter on the same field, and all fields", func() {
		Expect(filtered("year:1990", "year:2010")).To(Equal([]string{"f1", "f3"}))
		Expect(filtered("tags.mood:calm", "year:gte:2000")).To(Equal([]string{"f4", "f3"}))
		Expect(filtered("title:startsWith:Al", "title:Gamma", "year:lt:2005")).To(Equal([]string{"f1", "f4"}))
	})

	It("matches a value with a comma, escaped in a list and as is in eq", func() {
		persistencetest.PutMediaFiles(ctx, realDS, model.MediaFile{ID: "f5", Title: "cold outside, warm room", OrderTitle: "cold outside, warm room"})
		Expect(filtered("title:cold outside, warm room")).To(Equal([]string{"f5"}))
		Expect(filtered(`title:in:cold outside\, warm room,Alpha`)).To(Equal([]string{"f1", "f5"}))
		Expect(filtered(`title:notIn:cold outside\, warm room,Alpha`)).To(Equal([]string{"f4", "f2", "f3"}))
	})

	It("sorts by the first artist in a role", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks?filter=participants.composer.id:in:ann,bob&sort=participants.composer.name", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tl TrackList
		decodeJSON(w, &tl)
		Expect(slice.Map(tl.Items, func(t Track) string { return t.Id })).To(Equal([]string{"f3", "f2"}))
	})

	It("composes with ids, sort and paging", func() {
		w := api.call(http.MethodGet, "/api/v1/tracks?ids=f1,f2,f3&filter=year:gte:2000&sort=-title&limit=1", grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tl TrackList
		decodeJSON(w, &tl)
		Expect(tl.Total).To(HaveValue(Equal(2)))
		Expect(slice.Map(tl.Items, func(t Track) string { return t.Id })).To(Equal([]string{"f3"}))
	})

	It("never returns tracks from libraries the user cannot access", func() {
		grant = defaultLibraryUserGrant(ctx, api)
		Expect(filtered("title:startsWith:Al")).To(Equal([]string{"f1"}))
		Expect(filtered("library.id:2")).To(BeEmpty())
		Expect(filtered("library.id:ne:1")).To(BeEmpty())
	})

	DescribeTable("rejects a bad filter with a 400 on field filter",
		func(filter, message string) {
			w := api.call(http.MethodGet, "/api/v1/tracks?"+url.Values{"filter": {filter}}.Encode(), grant, nil)
			expectValidationError(w, "filter")
			Expect((*decodeProblem(w).Errors)[0].Message).To(ContainSubstring(message))
		},
		Entry("no operator or value", "title", "expected field:operator:value"),
		Entry("unknown field", "nosuch:1", "unknown field"),
		Entry("sortable but not filterable", "displayArtist:Ann", "unknown field"),
		Entry("column under tags", "tags.comment:x", "unknown field"),
		Entry("model name", "album:x", "unknown field"),
		Entry("unknown operator", "year:within:1990", `unknown operator "within"`),
		Entry("between without two values", "year:between:1990", "two values"),
		Entry("between on text", "title:between:a,b", "title does not allow between"),
		Entry("between on an id", "release.id:between:a,b", "release.id does not allow between"),
		Entry("operator the type does not allow", "title:gt:a", "title does not allow gt"),
		Entry("eq on a date", "addedAt:2020-01-01", "addedAt does not allow eq"),
		Entry("operator the field's mark leaves out", "library.id:contains:1", "library.id does not allow contains"),
		Entry("bad number", "duration:abc", "not a number"),
		Entry("decimal for an integer", "year:2000.5", "not an integer"),
		Entry("stored explicit status", "explicitStatus:e", "not explicit or clean"),
		Entry("stored explicit status in a list", "explicitStatus:in:explicit,c", "not explicit or clean"),
		Entry("role no track has", "participants.maincredit.name:x", "unknown field"),
		Entry("sub-role of an unknown role", "participants.maincredit.subRole:x", "unknown field"),
		Entry("invalid UUID among participant IDs", "musicBrainz.artistIds:in:0b6a1f7e-5e4a-4c42-9c1e-6f1d2b3c4d5e,bad", "not a UUID"),
		Entry("participant id contains", "participants.composer.id:contains:a", "does not allow contains"),
		Entry("bad uuid", "musicBrainz.recordingId:rec-1", "not a UUID"),
		Entry("bad date", "tags.apiv1day:2001-13", "not a date, as YYYY"),
		Entry("bad number in a list", "year:in:1990,x", "not an integer"),
		Entry("backslash before another character", `title:in:a\b`, `\ must come before`),
		Entry("backslash at the end", `title:in:a\`, `\ must come before`),
		Entry("bad boolean", "compilation:yes", "not true or false"),
		Entry("bad timestamp", "addedAt:after:yesterday", "not a date or an RFC 3339 timestamp"),
	)

	It("rejects more than 32 filters", func() {
		filters := make([]string, 33)
		for i := range filters {
			filters[i] = "year:2000"
		}
		expectValidationError(api.call(http.MethodGet, "/api/v1/tracks?"+url.Values{"filter": filters}.Encode(), grant, nil), "filter")
	})
})

var _ = Describe("GET /tracks?q", func() {
	const mbid = "6a1f0e2b-8c4d-4e5f-9a0b-1c2d3e4f5a6b"
	var ctx context.Context
	var api testClient
	var grant string

	get := func(query string) TrackList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var tl TrackList
		decodeJSON(w, &tl)
		return tl
	}
	list := func(query string) []string {
		GinkgoHelper()
		return slice.Map(get(query).Items, func(t Track) string { return t.Id })
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir())
		// Title order: s1, s2, s3.
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "s1", Title: "A Lovesick Dawn", OrderTitle: "a lovesick dawn", Year: 2000},
			model.MediaFile{ID: "s2", Title: "Love", OrderTitle: "love", Year: 1990},
			model.MediaFile{ID: "s3", Title: "Other", OrderTitle: "other", Year: 2000, MbzRecordingID: mbid},
		)
	})

	It("keeps the matches in the list's order", func() {
		Expect(list("q=love")).To(Equal([]string{"s1", "s2"}))
		Expect(list("q=love&sort=-title")).To(Equal([]string{"s2", "s1"}))
	})

	It("keeps only the matches that also pass the filters", func() {
		Expect(list("q=love&filter=year:2000")).To(Equal([]string{"s1"}))
	})

	It("counts every match in the total", func() {
		tl := get("q=love&limit=1")
		Expect(tl.Items).To(ConsistOf(HaveField("Id", "s1")))
		Expect(tl.Total).To(HaveValue(Equal(2)))
	})

	It("does not match a MusicBrainz id, which the musicBrainz filters cover", func() {
		Expect(list("q=" + mbid)).To(BeEmpty())
	})

	It("filters by a q of one letter", func() {
		Expect(list("q=l")).To(Equal([]string{"s1", "s2"}))
	})

	DescribeTable("treats a run of stars as one",
		func(query string) {
			Expect(list(query)).To(Equal([]string{"s1", "s2"}))
		},
		Entry("stars", "q=love***"),
		Entry("stars split by a quote", "q=love*%22**"),
	)

	DescribeTable("ignores a q with no text",
		func(query string) {
			Expect(list(query)).To(Equal([]string{"s1", "s2", "s3"}))
		},
		Entry("blank", "q=%20%20"),
		Entry("a lone wildcard", "q=*"),
		Entry("empty quotes", "q=%22%22"),
		Entry("a lone quote", "q=%22"),
	)
})
