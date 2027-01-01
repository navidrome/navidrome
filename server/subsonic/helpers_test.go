package subsonic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"time"

	"github.com/go-chi/jwtauth/v5"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/server/subsonic/responses"
	"github.com/navidrome/navidrome/utils/req"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("helpers", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		auth.TokenAuth = jwtauth.New("HS256", []byte("test secret"), nil)
		auth.PublicTokenAuth = jwtauth.New("HS256", []byte("test public secret"), nil)
	})

	Describe("fakePath", func() {
		var mf model.MediaFile
		BeforeEach(func() {
			mf = model.MediaFile{AlbumArtist: "Brock Berrigan", Album: "Point Pleasant", Title: "Split Decision", Suffix: "flac"}
		})
		When("TrackNumber is not available", func() {
			It("does not add any number to the filename", func() {
				Expect(fakePath(mf)).To(Equal("Brock Berrigan/Point Pleasant/Split Decision.flac"))
			})
		})
		When("TrackNumber is available", func() {
			It("adds the trackNumber to the path", func() {
				mf.TrackNumber = 4
				Expect(fakePath(mf)).To(Equal("Brock Berrigan/Point Pleasant/04 - Split Decision.flac"))
			})
		})
		When("TrackNumber and DiscNumber are available", func() {
			It("adds the trackNumber to the path", func() {
				mf.TrackNumber = 4
				mf.DiscNumber = 1
				Expect(fakePath(mf)).To(Equal("Brock Berrigan/Point Pleasant/01-04 - Split Decision.flac"))
			})
		})
	})

	Describe("lastFmURLOrEmpty", func() {
		It("keeps Last.fm artist and album pages", func() {
			Expect(lastFmURLOrEmpty("https://www.last.fm/music/Radiohead")).To(Equal("https://www.last.fm/music/Radiohead"))
			Expect(lastFmURLOrEmpty("http://last.fm/music/Radiohead/OK+Computer")).To(Equal("http://last.fm/music/Radiohead/OK+Computer"))
		})
		It("omits URLs from other sites", func() {
			Expect(lastFmURLOrEmpty("https://www.radiohead.com/")).To(BeEmpty())
			Expect(lastFmURLOrEmpty("https://www.deezer.com/artist/399")).To(BeEmpty())
			Expect(lastFmURLOrEmpty("https://evil.example/last.fm/music/Radiohead")).To(BeEmpty())
			Expect(lastFmURLOrEmpty("https://notlast.fm/music/Radiohead")).To(BeEmpty())
			Expect(lastFmURLOrEmpty("https://www.last.fm/user/someone")).To(BeEmpty())
			Expect(lastFmURLOrEmpty("javascript:alert(1)//last.fm/music/")).To(BeEmpty())
			Expect(lastFmURLOrEmpty("")).To(BeEmpty())
		})
	})

	DescribeTable("sortName",
		func(preferSortTags bool, sort, order, expected string) {
			conf.Update(func(c *conf.Options) { c.PreferSortTags = preferSortTags })
			Expect(sortName(sort, order)).To(Equal(expected))
		},
		Entry("ignores the sort name when PreferSortTags is false", false, "Sort", "Order", "Order"),
		Entry("uses the sort name when PreferSortTags is true", true, "Sort", "Order", "Sort"),
		Entry("falls back to the order name when sort name is empty", true, "", "Order", "Order"),
		Entry("returns empty when both are empty", true, "", "", ""),
	)

	Describe("buildDiscTitles", func() {
		It("should return nil when album has no discs", func() {
			album := model.Album{}
			Expect(buildDiscSubtitles(album)).To(BeNil())
		})

		It("should return nil when album has only one disc without title", func() {
			album := model.Album{
				Discs: map[int]string{
					1: "",
				},
			}
			Expect(buildDiscSubtitles(album)).To(BeNil())
		})

		It("should return the disc title with cover art for a single disc", func() {
			updatedAt := time.Now().Truncate(time.Second)
			album := model.Album{
				ID:        "album1",
				UpdatedAt: updatedAt,
				Discs: map[int]string{
					1: "Special Edition",
				},
			}
			result := buildDiscSubtitles(album)
			Expect(result).To(HaveLen(1))
			Expect(result[0].Disc).To(Equal(int32(1)))
			Expect(result[0].Title).To(Equal("Special Edition"))
			expectedArtID := model.NewArtworkID(model.KindDiscArtwork, "album1:1", &updatedAt)
			Expect(result[0].CoverArt).To(Equal(expectedArtID.String()))
		})

		It("should return correct disc titles with cover art when album has multiple discs", func() {
			updatedAt := time.Now().Truncate(time.Second)
			album := model.Album{
				ID:        "album1",
				UpdatedAt: updatedAt,
				Discs: map[int]string{
					1: "Disc 1",
					2: "Disc 2",
				},
			}
			result := buildDiscSubtitles(album)
			Expect(result).To(HaveLen(2))
			Expect(result[0].Disc).To(Equal(int32(1)))
			Expect(result[0].Title).To(Equal("Disc 1"))
			expectedArtID1 := model.NewArtworkID(model.KindDiscArtwork, "album1:1", &updatedAt)
			Expect(result[0].CoverArt).To(Equal(expectedArtID1.String()))
			Expect(result[1].Disc).To(Equal(int32(2)))
			Expect(result[1].Title).To(Equal("Disc 2"))
			expectedArtID2 := model.NewArtworkID(model.KindDiscArtwork, "album1:2", &updatedAt)
			Expect(result[1].CoverArt).To(Equal(expectedArtID2.String()))
		})
	})

	DescribeTable("toItemDate",
		func(date string, expected responses.ItemDate) {
			Expect(toItemDate(date)).To(Equal(expected))
		},
		Entry("1994-02-04", "1994-02-04", responses.ItemDate{Year: 1994, Month: 2, Day: 4}),
		Entry("1994-02", "1994-02", responses.ItemDate{Year: 1994, Month: 2}),
		Entry("1994", "1994", responses.ItemDate{Year: 1994}),
		Entry("19940201", "", responses.ItemDate{}),
		Entry("", "", responses.ItemDate{}),
	)

	DescribeTable("mapExplicitStatus",
		func(explicitStatus string, expected string) {
			Expect(mapExplicitStatus(explicitStatus)).To(Equal(expected))
		},
		Entry("returns \"clean\" when the db value is \"c\"", "c", "clean"),
		Entry("returns \"explicit\" when the db value is \"e\"", "e", "explicit"),
		Entry("returns an empty string when the db value is \"\"", "", ""),
		Entry("returns an empty string when there are unexpected values on the db", "abc", ""))

	Describe("getArtistAlbumCount", func() {
		artist := model.Artist{
			Stats: map[model.Role]model.ArtistStats{
				model.RoleAlbumArtist: {
					AlbumCount: 3,
				},
				model.RoleMainCredit: {
					AlbumCount: 4,
				},
			},
		}

		It("Handles album count without artist participations", func() {
			conf.Update(func(c *conf.Options) { c.Subsonic.ArtistParticipations = false })
			result := getArtistAlbumCount(&artist)
			Expect(result).To(Equal(int32(3)))
		})

		It("Handles album count without with participations", func() {
			conf.Update(func(c *conf.Options) { c.Subsonic.ArtistParticipations = true })
			result := getArtistAlbumCount(&artist)
			Expect(result).To(Equal(int32(4)))
		})
	})

	DescribeTable("isClientInList",
		func(list, client string, expected bool) {
			Expect(isClientInList(list, client)).To(Equal(expected))
		},
		Entry("returns false when clientList is empty", "", "some-client", false),
		Entry("returns false when client is empty", "client1,client2", "", false),
		Entry("returns false when both are empty", "", "", false),
		Entry("returns true when client matches single entry", "my-client", "my-client", true),
		Entry("returns true when client matches first in list", "client1,client2,client3", "client1", true),
		Entry("returns true when client matches middle in list", "client1,client2,client3", "client2", true),
		Entry("returns true when client matches last in list", "client1,client2,client3", "client3", true),
		Entry("returns false when client does not match", "client1,client2", "client3", false),
		Entry("trims whitespace from client list entries", "client1, client2 , client3", "client2", true),
		Entry("does not trim the client parameter", "client1,client2", " client1", false),
	)

	Describe("childFromMediaFile", func() {
		var mf model.MediaFile

		BeforeEach(func() {
			mf = model.MediaFile{
				ID:          "mf-1",
				Title:       "Test Song",
				Album:       "Test Album",
				AlbumID:     "album-1",
				Artist:      "Test Artist",
				ArtistID:    "artist-1",
				Year:        2023,
				Genre:       "Rock",
				TrackNumber: 5,
				Duration:    180.5,
				Size:        5000000,
				Suffix:      "mp3",
				BitRate:     320,
			}
		})

		Context("with minimal client", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.MinimalClients = "minimal-client" })
				player := model.Player{Client: "minimal-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("returns only basic fields", func() {
				child := childFromMediaFile(ctx, mf)
				Expect(child.Id).To(Equal("mf-1"))
				Expect(child.Title).To(Equal("Test Song"))
				Expect(child.IsDir).To(BeFalse())

				// These should not be set
				Expect(child.Album).To(BeEmpty())
				Expect(child.Artist).To(BeEmpty())
				Expect(child.Parent).To(BeEmpty())
				Expect(child.Year).To(BeZero())
				Expect(child.Genre).To(BeEmpty())
				Expect(child.Track).To(BeZero())
				Expect(child.Duration).To(BeZero())
				Expect(child.Size).To(BeZero())
				Expect(child.Suffix).To(BeEmpty())
				Expect(child.BitRate).To(BeZero())
				Expect(child.CoverArt).To(BeEmpty())
				Expect(child.ContentType).To(BeEmpty())
				Expect(child.Path).To(BeEmpty())
			})

			It("does not include OpenSubsonic extension", func() {
				child := childFromMediaFile(ctx, mf)
				Expect(child.OpenSubsonicChild).To(BeNil())
			})
		})

		Context("with non-minimal client", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.MinimalClients = "minimal-client" })
				player := model.Player{Client: "regular-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("returns all fields", func() {
				child := childFromMediaFile(ctx, mf)
				Expect(child.Id).To(Equal("mf-1"))
				Expect(child.Title).To(Equal("Test Song"))
				Expect(child.IsDir).To(BeFalse())
				Expect(child.Album).To(Equal("Test Album"))
				Expect(child.Artist).To(Equal("Test Artist"))
				Expect(child.Parent).To(Equal("album-1"))
				Expect(child.Year).To(Equal(int32(2023)))
				Expect(child.Genre).To(Equal("Rock"))
				Expect(child.Track).To(Equal(int32(5)))
				Expect(child.Duration).To(Equal(int32(180)))
				Expect(child.Size).To(Equal(int64(5000000)))
				Expect(child.Suffix).To(Equal("mp3"))
				Expect(child.BitRate).To(Equal(int32(320)))
			})
		})

		Context("when no player in context", func() {
			It("returns all fields", func() {
				child := childFromMediaFile(ctx, mf)
				Expect(child.Album).To(Equal("Test Album"))
				Expect(child.Artist).To(Equal("Test Artist"))
			})
		})

		DescribeTable("reports the real path only when allowed",
			func(enabled, isAdmin, reportRealPath bool, expected string) {
				conf.Update(func(c *conf.Options) { c.EnableReportRealPaths = enabled })
				mf.LibraryPath = "/music"
				mf.Path = "artist/album/song.mp3"
				ctx = request.WithUser(ctx, model.User{ID: "u1", IsAdmin: isAdmin})
				ctx = request.WithPlayer(ctx, model.Player{Client: "client", ReportRealPath: reportRealPath})

				Expect(childFromMediaFile(ctx, mf).Path).To(Equal(expected))
			},
			Entry("regular user, enabled, player opted in", true, false, true, filepath.FromSlash("/music/artist/album/song.mp3")),
			Entry("regular user, disabled, player opted in", false, false, true, "/Test Album/05 - Test Song.mp3"),
			Entry("admin, disabled, player opted in", false, true, true, filepath.FromSlash("/music/artist/album/song.mp3")),
			Entry("admin, enabled, player not opted in", true, true, false, "/Test Album/05 - Test Song.mp3"),
		)

		It("reports the real path to plugins even when disabled", func() {
			conf.Update(func(c *conf.Options) { c.EnableReportRealPaths = false })
			mf.LibraryPath = "/music"
			mf.Path = "artist/album/song.mp3"
			ctx = request.WithInternalAuth(ctx, "u1")
			ctx = request.WithUser(ctx, model.User{ID: "u1"})
			ctx = request.WithPlayer(ctx, model.Player{Client: "my-plugin", ReportRealPath: true})

			Expect(childFromMediaFile(ctx, mf).Path).To(Equal(filepath.FromSlash("/music/artist/album/song.mp3")))
		})
	})

	Describe("artwork coverArt emission", func() {
		const hash = "0123456789abcdef"

		DescribeTable("coverArtOrEmpty",
			func(id model.ArtworkID, absent bool, expected string) {
				Expect(coverArtOrEmpty(id, absent)).To(Equal(expected))
			},
			Entry("emits the bare id when unresolved", model.ArtworkID{Kind: model.KindAlbumArtwork, ID: "1"}, false, "al-1"),
			Entry("emits the hash-suffixed id when resolved", model.ArtworkID{Kind: model.KindAlbumArtwork, ID: "1", Hash: hash}, false, "al-1_"+hash),
			Entry("omits (empty) when known absent", model.ArtworkID{Kind: model.KindAlbumArtwork, ID: "1", Hash: hash}, true, ""),
		)

		Describe("childFromAlbum", func() {
			It("suffixes coverArt with the content hash when resolved", func() {
				al := model.Album{ID: "al-1", ImageHash: hash}
				Expect(childFromAlbum(ctx, al).CoverArt).To(Equal("al-al-1_" + hash))
			})
			It("omits coverArt when known absent", func() {
				al := model.Album{ID: "al-1", ImageAbsent: true}
				Expect(childFromAlbum(ctx, al).CoverArt).To(BeEmpty())
			})
		})

		Describe("childFromMediaFile", func() {
			// An al- id must carry the album's hash (AlbumImage), never the track's own.
			It("suffixes coverArt with the album's content hash when resolved", func() {
				mf := model.MediaFile{ID: "mf-1", AlbumID: "al-1", AlbumImage: model.ItemImage{ImageHash: hash}}
				Expect(childFromMediaFile(ctx, mf).CoverArt).To(Equal("al-al-1_" + hash))
			})

			It("does not stamp a track's own art hash onto the album id", func() {
				mf := model.MediaFile{ID: "mf-1", AlbumID: "al-1",
					ImageHash:  "0000ownarthash00",
					AlbumImage: model.ItemImage{ImageHash: hash}}
				Expect(childFromMediaFile(ctx, mf).CoverArt).To(Equal("al-al-1_" + hash))
			})
			It("omits coverArt when known absent", func() {
				mf := model.MediaFile{ID: "mf-1", AlbumID: "al-1", ImageAbsent: true}
				Expect(childFromMediaFile(ctx, mf).CoverArt).To(BeEmpty())
			})
		})

		Describe("toArtist / toArtistID3", func() {
			var r *http.Request
			BeforeEach(func() {
				r = httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
			})
			It("emits both coverArt and imageUrl when resolved", func() {
				a := model.Artist{ID: "ar-1", ImageHash: hash}
				artist := toArtist(r, a)
				Expect(artist.CoverArt).To(Equal("ar-ar-1_" + hash))
				Expect(artist.ArtistImageUrl).ToNot(BeEmpty())
			})
			It("omits coverArt and imageUrl when known absent", func() {
				a := model.Artist{ID: "ar-1", ImageAbsent: true}
				artist := toArtist(r, a)
				Expect(artist.CoverArt).To(BeEmpty())
				Expect(artist.ArtistImageUrl).To(BeEmpty())

				id3 := toArtistID3(r, a)
				Expect(id3.CoverArt).To(BeEmpty())
				Expect(id3.ArtistImageUrl).To(BeEmpty())
			})
			It("emits an imageUrl when unresolved", func() {
				a := model.Artist{ID: "ar-1"}
				Expect(toArtist(r, a).ArtistImageUrl).ToNot(BeEmpty())
			})
		})
	})

	Describe("osChildFromMediaFile", func() {
		var mf model.MediaFile

		BeforeEach(func() {
			mf = model.MediaFile{
				ID:      "mf-1",
				Title:   "Test Song",
				Artist:  "Test Artist",
				Comment: "Test Comment",
			}
		})

		Context("with legacy client", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.LegacyClients = "legacy-client" })
				player := model.Player{Client: "legacy-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("returns nil", func() {
				osChild := osChildFromMediaFile(ctx, mf)
				Expect(osChild).To(BeNil())
			})
		})

		Context("with non-legacy client", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.LegacyClients = "legacy-client" })
				player := model.Player{Client: "regular-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("returns OpenSubsonic child fields", func() {
				osChild := osChildFromMediaFile(ctx, mf)
				Expect(osChild).ToNot(BeNil())
				Expect(osChild.Comment).To(Equal("Test Comment"))
			})

			It("populates works and movements from tags", func() {
				mf.Tags = model.Tags{
					model.TagWork:              {"Symphony No. 5"},
					model.TagMusicBrainzWorkID: {"abc-123"},
					model.TagMovementName:      {"I. Allegro"},
					model.TagMovementNumber:    {"1"},
					model.TagMovementTotal:     {"4"},
				}
				osChild := osChildFromMediaFile(ctx, mf)
				Expect(osChild).ToNot(BeNil())
				Expect(osChild.Works).To(Equal(responses.Array[responses.Work]{
					{Name: "Symphony No. 5", MusicBrainzId: "abc-123"},
				}))
				Expect(osChild.Movements).To(Equal(responses.Array[responses.Movement]{
					{Name: "I. Allegro", Number: 1, Count: 4},
				}))
			})
		})

		Context("when no player in context", func() {
			It("returns OpenSubsonic child fields", func() {
				osChild := osChildFromMediaFile(ctx, mf)
				Expect(osChild).ToNot(BeNil())
			})
		})
	})

	Describe("selectedMusicFolderIds", func() {
		var user model.User

		BeforeEach(func() {
			user = model.User{
				ID: "test-user",
				Libraries: []model.Library{
					{ID: 1, Name: "Library 1"},
					{ID: 2, Name: "Library 2"},
					{ID: 3, Name: "Library 3"},
				},
			}
			ctx = request.WithUser(ctx, user)
		})

		Context("when musicFolderId parameter is provided", func() {
			It("should return the specified musicFolderId values", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test?musicFolderId=1&musicFolderId=3", nil)
				r = r.WithContext(ctx)

				ids, err := selectedMusicFolderIds(r, false)
				Expect(err).ToNot(HaveOccurred())
				Expect(ids).To(Equal([]int{1, 3}))
			})

			It("should ignore invalid musicFolderId parameter values", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test?musicFolderId=invalid&musicFolderId=2", nil)
				r = r.WithContext(ctx)

				ids, err := selectedMusicFolderIds(r, false)
				Expect(err).ToNot(HaveOccurred())
				Expect(ids).To(Equal([]int{2})) // Only valid ID is returned
			})

			It("should return error when any library ID is not accessible", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test?musicFolderId=1&musicFolderId=5&musicFolderId=2&musicFolderId=99", nil)
				r = r.WithContext(ctx)

				ids, err := selectedMusicFolderIds(r, false)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("Library 5 not found or not accessible"))
				Expect(ids).To(BeNil())
			})
		})

		Context("when musicFolderId parameter is not provided", func() {
			Context("and required is false", func() {
				It("should return all user's library IDs", func() {
					r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
					r = r.WithContext(ctx)

					ids, err := selectedMusicFolderIds(r, false)
					Expect(err).ToNot(HaveOccurred())
					Expect(ids).To(Equal([]int{1, 2, 3}))
				})

				It("should return empty slice when user has no libraries", func() {
					userWithoutLibs := model.User{ID: "no-libs-user", Libraries: []model.Library{}}
					ctxWithoutLibs := request.WithUser(ctx, userWithoutLibs)
					r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
					r = r.WithContext(ctxWithoutLibs)

					ids, err := selectedMusicFolderIds(r, false)
					Expect(err).ToNot(HaveOccurred())
					Expect(ids).To(Equal([]int{}))
				})
			})

			Context("and required is true", func() {
				It("should return ErrMissingParam error", func() {
					r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
					r = r.WithContext(ctx)

					ids, err := selectedMusicFolderIds(r, true)
					Expect(err).To(MatchError(req.ErrMissingParam))
					Expect(ids).To(BeNil())
				})
			})
		})

		Context("when musicFolderId parameter is empty", func() {
			It("should return all user's library IDs even when empty parameter is provided", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test?musicFolderId=", nil)
				r = r.WithContext(ctx)

				ids, err := selectedMusicFolderIds(r, false)
				Expect(err).ToNot(HaveOccurred())
				Expect(ids).To(Equal([]int{1, 2, 3}))
			})
		})

		Context("when all musicFolderId parameters are invalid", func() {
			It("should return all user libraries when all musicFolderId parameters are invalid", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test?musicFolderId=invalid&musicFolderId=notanumber", nil)
				r = r.WithContext(ctx)

				ids, err := selectedMusicFolderIds(r, false)
				Expect(err).ToNot(HaveOccurred())
				Expect(ids).To(Equal([]int{1, 2, 3})) // Falls back to all user libraries
			})
		})
	})

	Describe("AverageRating in responses", func() {
		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.Subsonic.EnableAverageRating = true })
		})

		Describe("childFromMediaFile", func() {
			It("includes averageRating when set", func() {
				mf := model.MediaFile{
					ID:            "mf-avg-1",
					Title:         "Test Song",
					AverageRating: 4.5,
				}
				child := childFromMediaFile(ctx, mf)
				Expect(child.AverageRating).To(Equal(4.5))
			})
		})

		Describe("childFromAlbum", func() {
			It("includes averageRating when set", func() {
				al := model.Album{
					ID:            "al-avg-1",
					Name:          "Test Album",
					AverageRating: 3.75,
				}
				child := childFromAlbum(ctx, al)
				Expect(child.AverageRating).To(Equal(3.75))
			})
		})

		Describe("toArtist / toArtistID3", func() {
			It("includes averageRating when set", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
				a := model.Artist{ID: "ar-avg-1", Name: "Test Artist", AverageRating: 5.0}
				Expect(toArtist(r, a).AverageRating).To(Equal(5.0))
				Expect(toArtistID3(r, a).AverageRating).To(Equal(5.0))
			})
		})

		Describe("Created field", func() {
			birth := time.Date(2018, 1, 2, 3, 4, 5, 0, time.UTC)
			created := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)

			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByBirth })
			})

			It("uses the album's recently-added timestamp", func() {
				al := model.Album{ID: "a1", Name: "A", BirthTime: birth, CreatedAt: created}
				Expect(buildAlbumID3(ctx, al).Created).To(Equal(birth))
				Expect(*childFromAlbum(ctx, al).Created).To(Equal(birth))
			})

			It("uses the song's recently-added timestamp", func() {
				mf := model.MediaFile{ID: "s1", BirthTime: birth, CreatedAt: created}
				Expect(*childFromMediaFile(ctx, mf).Created).To(Equal(birth))
			})
		})

		Describe("EnableAverageRating config", func() {
			It("excludes averageRating when disabled", func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.EnableAverageRating = false })

				mf := model.MediaFile{
					ID:            "mf-cfg-1",
					Title:         "Test Song",
					AverageRating: 4.5,
				}
				child := childFromMediaFile(ctx, mf)
				Expect(child.AverageRating).To(Equal(0.0))

				al := model.Album{
					ID:            "al-cfg-1",
					Name:          "Test Album",
					AverageRating: 3.75,
				}
				albumChild := childFromAlbum(ctx, al)
				Expect(albumChild.AverageRating).To(Equal(0.0))

				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
				a := model.Artist{
					ID:            "ar-cfg-1",
					Name:          "Test Artist",
					AverageRating: 5.0,
				}
				artist := toArtist(r, a)
				Expect(artist.AverageRating).To(Equal(0.0))

				artistID3 := toArtistID3(r, a)
				Expect(artistID3.AverageRating).To(Equal(0.0))
			})
		})
	})
})
