package persistence

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// rawColumn returns a column exactly as stored, bypassing go-sqlite3's decoding of
// `datetime` columns into time.Time.
func rawColumn(ctx context.Context, r sqlRepository, id, column string) string {
	var res struct{ Value string }
	sel := squirrel.Select("cast(" + column + " as text) as value").
		From(r.tableName).Where(squirrel.Eq{"id": id})
	ExpectWithOffset(1, r.queryOne(ctx, sel, &res)).To(Succeed())
	return res.Value
}

var _ = Describe("AlbumRepository", func() {
	var albumRepo *albumRepository
	var ctx context.Context

	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "userid", UserName: "johndoe"})
		albumRepo = NewAlbumRepository(GetDBXBuilder()).(*albumRepository)
	})

	Describe("natural sorting", func() {
		var ids []string

		BeforeEach(func() {
			ids = nil
			for _, n := range []string{"foo 1", "foo 10", "foo 2", "foo 20", "foo 3"} {
				aid := "nat-" + n
				ids = append(ids, aid)
				Expect(albumRepo.Put(ctx, &model.Album{
					ID: aid, LibraryID: 1, Name: n, OrderAlbumName: n,
				})).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": ids}))
			})
		})

		DescribeTable("sorts albums by name",
			func(naturalSorting, preferSortTags bool, expected []string) {
				conf.Update(func(c *conf.Options) {
					c.EnableNaturalSorting = naturalSorting
					c.PreferSortTags = preferSortTags
				})
				albumRepo = NewAlbumRepository(GetDBXBuilder()).(*albumRepository)
				albums, err := albumRepo.GetAll(ctx, model.QueryOptions{
					Sort: "name", Filters: squirrel.Eq{"album.id": ids},
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(slice.Map(albums, func(a model.Album) string { return a.Name })).To(Equal(expected))
			},
			Entry("lexicographically by default", false, false,
				[]string{"foo 1", "foo 10", "foo 2", "foo 20", "foo 3"}),
			Entry("by number value when natural sorting is enabled", true, false,
				[]string{"foo 1", "foo 2", "foo 3", "foo 10", "foo 20"}),
			Entry("by number value with sort tags preferred too", true, true,
				[]string{"foo 1", "foo 2", "foo 3", "foo 10", "foo 20"}),
		)
	})

	Describe("Get", func() {
		var Get = func(id string) (*model.Album, error) {
			album, err := albumRepo.Get(ctx, id)
			if album != nil {
				album.ImportedAt = time.Time{}
				album.CreatedAt = time.Time{}
				album.BirthTime = time.Time{}
			}
			return album, err
		}
		It("returns an existent album", func() {
			Expect(Get("103")).To(Equal(&albumRadioactivity))
		})
		It("returns ErrNotFound when the album does not exist", func() {
			_, err := Get("666")
			Expect(err).To(MatchError(model.ErrNotFound))
		})
	})

	Describe("Put", func() {
		BeforeEach(func() {
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": "put-new"}))
			})
		})

		It("stamps a new album without track timestamps with its import time", func() {
			Expect(albumRepo.Put(ctx, &model.Album{ID: "put-new", Name: "new", LibraryID: 1})).To(Succeed())
			got, err := albumRepo.Get(ctx, "put-new")
			Expect(err).ToNot(HaveOccurred())
			Expect(got.CreatedAt).To(BeTemporally("~", got.ImportedAt, time.Millisecond))
			Expect(got.BirthTime).To(BeTemporally("~", got.ImportedAt, time.Millisecond))
		})

		It("keeps the first created_at and birth_time on later saves", func() {
			first := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			Expect(albumRepo.Put(ctx, &model.Album{ID: "put-new", Name: "new", LibraryID: 1, CreatedAt: first, BirthTime: first})).To(Succeed())
			Expect(albumRepo.Put(ctx, &model.Album{ID: "put-new", Name: "new", LibraryID: 1})).To(Succeed())
			got, err := albumRepo.Get(ctx, "put-new")
			Expect(err).ToNot(HaveOccurred())
			Expect(got.CreatedAt).To(BeTemporally("~", first, time.Second))
			Expect(got.BirthTime).To(BeTemporally("~", first, time.Second))
		})
	})

	Describe("CopyAttributes", func() {
		var srcTime, dstTime time.Time
		BeforeEach(func() {
			srcTime = time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			dstTime = time.Date(2024, 6, 7, 8, 9, 10, 0, time.UTC)
			Expect(albumRepo.Put(ctx, &model.Album{ID: "copy-src", Name: "src", LibraryID: 1, CreatedAt: srcTime})).To(Succeed())
			Expect(albumRepo.Put(ctx, &model.Album{ID: "copy-dst", Name: "dst", LibraryID: 1, CreatedAt: dstTime})).To(Succeed())
			Expect(albumRepo.Put(ctx, &model.Album{ID: "copy-zero", Name: "zero", LibraryID: 1})).To(Succeed())
			_, err := albumRepo.executeSQL(ctx, squirrel.Update("album").Where(squirrel.Eq{"id": "copy-zero"}).
				Set("created_at", "0001-01-01 00:00:00+00:00").Set("birth_time", "0000-00-00 00:00:00"))
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": []string{"copy-src", "copy-dst", "copy-zero"}}))
			})
		})
		It("copies a valid created_at from source to destination", func() {
			Expect(albumRepo.CopyAttributes(ctx, "copy-src", "copy-dst", "created_at")).To(Succeed())
			got, err := albumRepo.Get(ctx, "copy-dst")
			Expect(err).ToNot(HaveOccurred())
			Expect(got.CreatedAt).To(BeTemporally("~", srcTime, time.Second))
		})
		It("leaves destination untouched when source timestamps are zero", func() {
			Expect(albumRepo.CopyAttributes(ctx, "copy-zero", "copy-dst", "created_at", "birth_time")).To(Succeed())
			got, err := albumRepo.Get(ctx, "copy-dst")
			Expect(err).ToNot(HaveOccurred())
			Expect(got.CreatedAt).To(BeTemporally("~", dstTime, time.Second))
			Expect(got.BirthTime).To(BeTemporally("~", dstTime, time.Second))
		})
		It("returns not found and leaves destination untouched when source does not exist", func() {
			err := albumRepo.CopyAttributes(ctx, "copy-missing", "copy-dst", "created_at")
			Expect(errors.Is(err, model.ErrNotFound)).To(BeTrue())
			got, getErr := albumRepo.Get(ctx, "copy-dst")
			Expect(getErr).ToNot(HaveOccurred())
			Expect(got.CreatedAt).To(BeTemporally("~", dstTime, time.Second))
		})
		It("keeps the copied created_at in the driver's space-separated format", func() {
			// Copying through a Go string would rewrite it as RFC3339 ("2020-01-02T03:04:05Z"),
			// which string-sorts above every space-format timestamp and pins the album to the
			// top of "Recently Added".
			Expect(albumRepo.CopyAttributes(ctx, "copy-src", "copy-dst", "created_at")).To(Succeed())
			Expect(rawColumn(ctx, albumRepo.sqlRepository, "copy-dst", "created_at")).
				To(Equal(rawColumn(ctx, albumRepo.sqlRepository, "copy-src", "created_at")))
			Expect(rawColumn(ctx, albumRepo.sqlRepository, "copy-dst", "created_at")).ToNot(ContainSubstring("T"))
		})
	})

	Describe("GetCursor", func() {
		It("yields the same albums as GetAll", func() {
			opts := model.QueryOptions{Sort: "name"}
			want, err := albumRepo.GetAll(ctx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(collectCursor(albumRepo.GetCursor(ctx, opts))).To(Equal([]model.Album(want)))
		})

		It("honors Max/Offset like GetAll", func() {
			opts := model.QueryOptions{Sort: "name", Max: 2, Offset: 1}
			want, err := albumRepo.GetAll(ctx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(collectCursor(albumRepo.GetCursor(ctx, opts))).To(Equal([]model.Album(want)))
		})
	})

	Describe("getAllIDs", func() {
		It("returns the same id set as GetAll", func() {
			want, err := albumRepo.GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(want).ToNot(BeEmpty())
			ids, err := albumRepo.getAllIDs(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(ConsistOf(slice.Map(want, func(a model.Album) string { return a.ID })))
		})
	})

	Describe("GetSoleAlbumArtistIDsInSubtrees", func() {
		It("returns the sole album artists of albums with folders in the subtree", func() {
			folderRepo := newFolderRepository(GetDBXBuilder())
			lib, err := NewLibraryRepository(GetDBXBuilder()).Get(ctx, 1)
			Expect(err).ToNot(HaveOccurred())
			inTree := model.NewFolder(*lib, "SubtreeAlbums/Artist")
			outTree := model.NewFolder(*lib, "OtherTree/Artist")
			Expect(folderRepo.Put(ctx, inTree)).To(Succeed())
			Expect(folderRepo.Put(ctx, outTree)).To(Succeed())

			// album_artist_id is deliberately wrong: the artist must come from participants
			inAl := model.Album{ID: "subtree-in-al", Name: "In", LibraryID: 1, AlbumArtistID: "999", FolderIDs: []string{inTree.ID},
				Participants: model.Participants{model.RoleAlbumArtist: []model.Participant{{Artist: artistKraftwerk}}}}
			outAl := model.Album{ID: "subtree-out-al", Name: "Out", LibraryID: 1, AlbumArtistID: "3", FolderIDs: []string{outTree.ID},
				Participants: model.Participants{model.RoleAlbumArtist: []model.Participant{{Artist: artistBeatles}}}}
			duoAl := model.Album{ID: "subtree-duo-al", Name: "Duo", LibraryID: 1, AlbumArtistID: "5", FolderIDs: []string{inTree.ID},
				Participants: model.Participants{model.RoleAlbumArtist: []model.Participant{{Artist: artistPunctuation}, {Artist: artistBeatles}}}}
			for _, al := range []model.Album{inAl, outAl, duoAl} {
				Expect(albumRepo.Put(ctx, &al)).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = GetDBXBuilder().NewQuery("DELETE FROM album WHERE id LIKE 'subtree-%'").Execute()
				_, _ = GetDBXBuilder().NewQuery("DELETE FROM folder WHERE path LIKE 'SubtreeAlbums%' OR path LIKE 'OtherTree%'").Execute()
			})

			ids, err := albumRepo.GetSoleAlbumArtistIDsInSubtrees(ctx, *lib, "SubtreeAlbums")
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(ConsistOf("2")) // sole artist in the subtree; the duo and the outside album are excluded
		})

		It("stays under SQLite's expression tree depth limit with many paths", func() {
			lib, err := NewLibraryRepository(GetDBXBuilder()).Get(ctx, 1)
			Expect(err).ToNot(HaveOccurred())
			paths := make([]string, 200)
			for i := range paths {
				paths[i] = fmt.Sprintf("DepthProbe/Folder%d", i)
			}

			_, err = albumRepo.GetSoleAlbumArtistIDsInSubtrees(ctx, *lib, paths...)
			Expect(err).ToNot(HaveOccurred())
		})

		It("returns nothing when given no paths", func() {
			lib, err := NewLibraryRepository(GetDBXBuilder()).Get(ctx, 1)
			Expect(err).ToNot(HaveOccurred())
			ids, err := albumRepo.GetSoleAlbumArtistIDsInSubtrees(ctx, *lib)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(BeEmpty())
		})
	})

	Describe("SoleAlbumArtistFilter", func() {
		It("matches only albums where the artist is the sole album artist", func() {
			// album_artist_id is deliberately wrong: matching must come from participation
			sole := model.Album{ID: "sole-artist-al", Name: "Sole", LibraryID: 1, AlbumArtistID: "999",
				Participants: model.Participants{model.RoleAlbumArtist: []model.Participant{{Artist: artistKraftwerk}}}}
			duo := model.Album{ID: "duo-artist-al", Name: "Duo", LibraryID: 1, AlbumArtistID: "999",
				Participants: model.Participants{model.RoleAlbumArtist: []model.Participant{{Artist: artistKraftwerk}, {Artist: artistBeatles}}}}
			Expect(albumRepo.Put(ctx, &sole)).To(Succeed())
			Expect(albumRepo.Put(ctx, &duo)).To(Succeed())
			DeferCleanup(func() {
				_, _ = GetDBXBuilder().NewQuery("DELETE FROM album WHERE id IN ('sole-artist-al', 'duo-artist-al')").Execute()
			})

			als, err := albumRepo.GetAll(ctx, model.QueryOptions{Filters: SoleAlbumArtistFilter("2")})
			Expect(err).ToNot(HaveOccurred())
			Expect(als).To(HaveLen(1))
			Expect(als[0].ID).To(Equal(sole.ID))
		})
	})

	Describe("GetAll", func() {
		var GetAll = func(opts ...model.QueryOptions) (model.Albums, error) {
			albums, err := albumRepo.GetAll(ctx, opts...)
			for i := range albums {
				albums[i].ImportedAt = time.Time{}
				albums[i].CreatedAt = time.Time{}
				albums[i].BirthTime = time.Time{}
			}
			return albums, err
		}

		It("returns all records", func() {
			Expect(GetAll()).To(Equal(testAlbums))
		})

		It("returns all records sorted", func() {
			Expect(GetAll(model.QueryOptions{Sort: "name"})).To(Equal(model.Albums{
				albumAbbeyRoad,
				albumWithVersion,
				albumCJK,
				albumMultiDisc,
				albumRadioactivity,
				albumSgtPeppers,
				albumPunctuation,
			}))
		})

		It("returns all records sorted desc", func() {
			Expect(GetAll(model.QueryOptions{Sort: "name", Order: "desc"})).To(Equal(model.Albums{
				albumPunctuation,
				albumSgtPeppers,
				albumRadioactivity,
				albumMultiDisc,
				albumCJK,
				albumWithVersion,
				albumAbbeyRoad,
			}))
		})

		It("paginates the result", func() {
			Expect(GetAll(model.QueryOptions{Offset: 1, Max: 1})).To(Equal(model.Albums{
				albumAbbeyRoad,
			}))
		})
	})

	Describe("recently_added sort", func() {
		AfterEach(func() {
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").
				Where(squirrel.Like{"id": "ra-%"}))
		})

		// Sub-second precision must survive, and ties must break deterministically
		// so the order is independent of any filter (issue #5673).
		indexOf := func(albums model.Albums, id string) int {
			for i, a := range albums {
				if a.ID == id {
					return i
				}
			}
			return -1
		}

		It("orders by sub-second precision, not truncated to the second", func() {
			// Same second, different nanoseconds: datetime() would tie these.
			earlier := &model.Album{LibraryID: 1, ID: "ra-earlier", Name: "Earlier"}
			later := &model.Album{LibraryID: 1, ID: "ra-later", Name: "Later"}
			Expect(albumRepo.Put(ctx, earlier)).To(Succeed())
			Expect(albumRepo.Put(ctx, later)).To(Succeed())
			_, err := albumRepo.executeSQL(ctx, squirrel.Update("album").
				Set("created_at", "2024-01-15 10:00:00.100000000+00:00").
				Where(squirrel.Eq{"id": "ra-earlier"}))
			Expect(err).ToNot(HaveOccurred())
			_, err = albumRepo.executeSQL(ctx, squirrel.Update("album").
				Set("created_at", "2024-01-15 10:00:00.900000000+00:00").
				Where(squirrel.Eq{"id": "ra-later"}))
			Expect(err).ToNot(HaveOccurred())

			albums, err := albumRepo.GetAll(ctx, model.QueryOptions{Sort: "recently_added", Order: "desc"})
			Expect(err).ToNot(HaveOccurred())
			Expect(indexOf(albums, "ra-later")).To(BeNumerically("<", indexOf(albums, "ra-earlier")),
				".900 should sort before .100 in desc order")
		})

		It("breaks ties deterministically and consistently across filters", func() {
			// All sharing one created_at: the relative order of any subset must
			// match the unfiltered order (the inversion mechanism in #5673).
			ids := []string{"ra-t1", "ra-t2", "ra-t3", "ra-t4"}
			for _, aid := range ids {
				Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: aid, Name: aid})).To(Succeed())
			}
			_, err := albumRepo.executeSQL(ctx, squirrel.Update("album").
				Set("created_at", "2024-02-20 12:00:00+00:00").
				Where(squirrel.Eq{"id": ids}))
			Expect(err).ToNot(HaveOccurred())

			all, err := albumRepo.GetAll(ctx, model.QueryOptions{Sort: "recently_added", Order: "desc"})
			Expect(err).ToNot(HaveOccurred())

			subset, err := albumRepo.GetAll(ctx, model.QueryOptions{
				Sort: "recently_added", Order: "desc",
				Filters: squirrel.Eq{"album.id": []string{"ra-t1", "ra-t3"}}})
			Expect(err).ToNot(HaveOccurred())

			Expect(indexOf(all, "ra-t1") < indexOf(all, "ra-t3")).
				To(Equal(indexOf(subset, "ra-t1") < indexOf(subset, "ra-t3")),
					"tied albums must keep the same relative order with and without a filter")
		})
	})

	Describe("release_date sort", func() {
		sortedIDs := func(opts model.QueryOptions) []string {
			opts.Filters = squirrel.Like{"album.id": "rd-%"}
			albums, err := albumRepo.GetAll(ctx, opts)
			Expect(err).ToNot(HaveOccurred())
			return slice.Map(albums, func(a model.Album) string { return a.ID })
		}

		BeforeEach(func() {
			for _, a := range []model.Album{
				{ID: "rd-full", Name: "Full", ReleaseDate: "2020-06-15", Date: "2020-06-15", MaxYear: 2020},
				{ID: "rd-year-2019", Name: "Year 2019", Date: "2019", MaxYear: 2019},
				{ID: "rd-year-2021", Name: "Year 2021", Date: "2021", MaxYear: 2021},
				{ID: "rd-mixed-dates", Name: "Mixed Dates", MaxYear: 2022},
				{ID: "rd-no-date", Name: "No Date"},
			} {
				a.LibraryID = 1
				Expect(albumRepo.Put(ctx, &a)).To(Succeed())
			}
		})

		AfterEach(func() {
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Like{"id": "rd-%"}))
		})

		It("falls back to the date and then the year when the release date is empty", func() {
			Expect(sortedIDs(model.QueryOptions{Sort: "releaseDate", Order: "desc"})).To(Equal(
				[]string{"rd-mixed-dates", "rd-year-2021", "rd-full", "rd-year-2019", "rd-no-date"}))
		})
	})

	Context("Filters", func() {
		var albumWithoutAnnotation model.Album

		BeforeEach(func() {
			// Create album without any annotation (no star, no rating)
			albumWithoutAnnotation = model.Album{ID: "no-annotation-album", Name: "No Annotation", LibraryID: 1}
			Expect(albumRepo.Put(ctx, &albumWithoutAnnotation)).To(Succeed())
		})

		AfterEach(func() {
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": albumWithoutAnnotation.ID}))
		})

		Describe("starred", func() {
			It("false includes items without annotations", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"starred": "false"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				var found bool
				for _, a := range albums {
					if a.ID == albumWithoutAnnotation.ID {
						found = true
						break
					}
				}
				Expect(found).To(BeTrue(), "Album without annotation should be included in starred=false filter")
			})

			It("true excludes items without annotations", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"starred": "true"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				for _, a := range albums {
					Expect(a.ID).ToNot(Equal(albumWithoutAnnotation.ID))
				}
			})
		})

		Describe("has_rating", func() {
			It("false includes items without annotations", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"has_rating": "false"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				var found bool
				for _, a := range albums {
					if a.ID == albumWithoutAnnotation.ID {
						found = true
						break
					}
				}
				Expect(found).To(BeTrue(), "Album without annotation should be included in has_rating=false filter")
			})

			It("true excludes items without annotations", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"has_rating": "true"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				for _, a := range albums {
					Expect(a.ID).ToNot(Equal(albumWithoutAnnotation.ID))
				}
			})
		})

		Describe("played", func() {
			var playedAlbum model.Album

			BeforeEach(func() {
				playedAlbum = model.Album{ID: "played-album", Name: "Played Album", LibraryID: 1, SongCount: 1}
				Expect(albumRepo.Put(ctx, &playedAlbum)).To(Succeed())
				Expect(albumRepo.IncPlayCount(ctx, playedAlbum.ID, time.Now())).To(Succeed())
			})

			AfterEach(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("annotation").Where(squirrel.Eq{"item_id": playedAlbum.ID}))
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": playedAlbum.ID}))
			})

			It("false includes items without annotations", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"played": "false"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				var found bool
				for _, a := range albums {
					if a.ID == albumWithoutAnnotation.ID {
						found = true
						break
					}
				}
				Expect(found).To(BeTrue(), "Album without annotation should be included in played=false filter")
			})

			It("true excludes items without annotations", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"played": "true"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				for _, a := range albums {
					Expect(a.ID).ToNot(Equal(albumWithoutAnnotation.ID))
				}
			})

			It("true includes items with play count", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"played": "true"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				var found bool
				for _, a := range albums {
					if a.ID == playedAlbum.ID {
						found = true
						Expect(a.PlayCount).To(BeNumerically(">", 0))
						break
					}
				}
				Expect(found).To(BeTrue(), "Album with play count should be included in played=true filter")
			})

			It("false excludes items with play count", func() {
				res, err := albumRepo.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"played": "false"},
				})
				Expect(err).ToNot(HaveOccurred())
				albums := res

				for _, a := range albums {
					Expect(a.ID).ToNot(Equal(playedAlbum.ID))
				}
			})
		})
	})

	Describe("Album.PlayCount", func() {
		// Implementation is in withAnnotation() method
		DescribeTable("normalizes play count when AlbumPlayCountMode is absolute",
			func(songCount, playCount, expected int) {
				conf.Update(func(c *conf.Options) { c.AlbumPlayCountMode = consts.AlbumPlayCountModeAbsolute })

				newID := id.NewRandom()
				Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "name", SongCount: songCount})).To(Succeed())
				for range playCount {
					Expect(albumRepo.IncPlayCount(ctx, newID, time.Now())).To(Succeed())
				}

				album, err := albumRepo.Get(ctx, newID)
				Expect(err).ToNot(HaveOccurred())
				Expect(album.PlayCount).To(Equal(int64(expected)))
			},
			Entry("1 song, 0 plays", 1, 0, 0),
			Entry("1 song, 4 plays", 1, 4, 4),
			Entry("3 songs, 6 plays", 3, 6, 6),
			Entry("10 songs, 6 plays", 10, 6, 6),
			Entry("70 songs, 70 plays", 70, 70, 70),
			Entry("10 songs, 50 plays", 10, 50, 50),
			Entry("120 songs, 121 plays", 120, 121, 121),
		)

		DescribeTable("normalizes play count when AlbumPlayCountMode is normalized",
			func(songCount, playCount, expected int) {
				conf.Update(func(c *conf.Options) { c.AlbumPlayCountMode = consts.AlbumPlayCountModeNormalized })

				newID := id.NewRandom()
				Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "name", SongCount: songCount})).To(Succeed())
				for range playCount {
					Expect(albumRepo.IncPlayCount(ctx, newID, time.Now())).To(Succeed())
				}

				album, err := albumRepo.Get(ctx, newID)
				Expect(err).ToNot(HaveOccurred())
				Expect(album.PlayCount).To(Equal(int64(expected)))
			},
			Entry("1 song, 0 plays", 1, 0, 0),
			Entry("1 song, 4 plays", 1, 4, 4),
			Entry("3 songs, 6 plays", 3, 6, 2),
			Entry("10 songs, 6 plays", 10, 6, 1),
			Entry("70 songs, 70 plays", 70, 70, 1),
			Entry("10 songs, 50 plays", 10, 50, 5),
			Entry("120 songs, 121 plays", 120, 121, 1),
		)
	})

	Describe("Album.AverageRating", func() {
		It("returns 0 when no ratings exist", func() {
			newID := id.NewRandom()
			Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "no ratings album"})).To(Succeed())

			album, err := albumRepo.Get(ctx, newID)
			Expect(err).ToNot(HaveOccurred())
			Expect(album.AverageRating).To(Equal(0.0))

			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": newID}))
		})

		It("returns the user's rating as average when only one user rated", func() {
			newID := id.NewRandom()
			Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "single rating album"})).To(Succeed())
			Expect(albumRepo.SetRating(ctx, 4, newID)).To(Succeed())

			album, err := albumRepo.Get(ctx, newID)
			Expect(err).ToNot(HaveOccurred())
			Expect(album.AverageRating).To(Equal(4.0))

			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("annotation").Where(squirrel.Eq{"item_id": newID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": newID}))
		})

		It("calculates average across multiple users", func() {
			newID := id.NewRandom()
			Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "multi rating album"})).To(Succeed())

			Expect(albumRepo.SetRating(ctx, 4, newID)).To(Succeed())

			user2Ctx := request.WithUser(GinkgoT().Context(), regularUser)
			Expect(albumRepo.SetRating(user2Ctx, 5, newID)).To(Succeed())

			album, err := albumRepo.Get(ctx, newID)
			Expect(err).ToNot(HaveOccurred())
			Expect(album.AverageRating).To(Equal(4.5))

			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("annotation").Where(squirrel.Eq{"item_id": newID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": newID}))
		})

		It("excludes zero ratings from average calculation", func() {
			newID := id.NewRandom()
			Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "zero rating excluded album"})).To(Succeed())
			Expect(albumRepo.SetRating(ctx, 3, newID)).To(Succeed())

			user2Ctx := request.WithUser(GinkgoT().Context(), regularUser)
			Expect(albumRepo.SetRating(user2Ctx, 0, newID)).To(Succeed())

			album, err := albumRepo.Get(ctx, newID)
			Expect(err).ToNot(HaveOccurred())
			Expect(album.AverageRating).To(Equal(3.0))

			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("annotation").Where(squirrel.Eq{"item_id": newID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": newID}))
		})

		It("rounds to 2 decimal places", func() {
			newID := id.NewRandom()
			Expect(albumRepo.Put(ctx, &model.Album{LibraryID: 1, ID: newID, Name: "rounding test album"})).To(Succeed())

			Expect(albumRepo.SetRating(ctx, 5, newID)).To(Succeed())

			user2Ctx := request.WithUser(GinkgoT().Context(), regularUser)
			Expect(albumRepo.SetRating(user2Ctx, 4, newID)).To(Succeed())

			user3Ctx := request.WithUser(GinkgoT().Context(), thirdUser)
			Expect(albumRepo.SetRating(user3Ctx, 4, newID)).To(Succeed())

			album, err := albumRepo.Get(ctx, newID)
			Expect(err).ToNot(HaveOccurred())
			Expect(album.AverageRating).To(Equal(4.33)) // (5 + 4 + 4) / 3 = 4.333...

			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("annotation").Where(squirrel.Eq{"item_id": newID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": newID}))
		})
	})

	Describe("dbAlbum mapping", func() {
		var (
			a    model.Album
			dba  *dbAlbum
			args map[string]any
		)

		BeforeEach(func() {
			a = al(model.Album{ID: "1", Name: "name"})
			dba = &dbAlbum{Album: &a, Participants: "{}"}
			args = make(map[string]any)
		})

		Describe("PostScan", func() {
			It("parses Discs correctly", func() {
				dba.Discs = `{"1":"disc1","2":"disc2"}`
				Expect(dba.PostScan()).To(Succeed())
				Expect(dba.Album.Discs).To(Equal(model.Discs{1: "disc1", 2: "disc2"}))
			})

			It("parses Participants correctly", func() {
				dba.Participants = `{"composer":[{"id":"1","name":"Composer 1"}],` +
					`"artist":[{"id":"2","name":"Artist 2"},{"id":"3","name":"Artist 3","subRole":"subRole"}]}`
				Expect(dba.PostScan()).To(Succeed())
				Expect(dba.Album.Participants).To(HaveLen(2))
				Expect(dba.Album.Participants).To(HaveKeyWithValue(
					model.RoleFromString("composer"),
					model.ParticipantList{{ID: "1", Name: "Composer 1"}},
				))
				Expect(dba.Album.Participants).To(HaveKeyWithValue(
					model.RoleFromString("artist"),
					model.ParticipantList{{ID: "2", Name: "Artist 2"}, {ID: "3", Name: "Artist 3", SubRole: "subRole"}},
				))
			})

			It("parses Tags correctly", func() {
				dba.Tags = `{"genre":[{"id":"1","value":"rock"},{"id":"2","value":"pop"}],"mood":[{"id":"3","value":"happy"}]}`
				Expect(dba.PostScan()).To(Succeed())
				Expect(dba.Album.Tags).To(HaveKeyWithValue(
					model.TagName("mood"), []string{"happy"},
				))
				Expect(dba.Album.Tags).To(HaveKeyWithValue(
					model.TagName("genre"), []string{"rock", "pop"},
				))
				Expect(dba.Album.Genre).To(Equal("rock"))
				Expect(dba.Album.Genres).To(HaveLen(2))
			})

			It("parses Paths correctly", func() {
				dba.FolderIDs = `["folder1","folder2"]`
				Expect(dba.PostScan()).To(Succeed())
				Expect(dba.Album.FolderIDs).To(Equal([]string{"folder1", "folder2"}))
			})
		})

		Describe("PostMapArgs", func() {
			It("maps full_text correctly", func() {
				Expect(dba.PostMapArgs(args)).To(Succeed())
				Expect(args).To(HaveKeyWithValue("full_text", " name"))
			})

			It("maps tags correctly", func() {
				dba.Album.Tags = model.Tags{"genre": {"rock", "pop"}, "mood": {"happy"}}
				Expect(dba.PostMapArgs(args)).To(Succeed())
				Expect(args).To(HaveKeyWithValue("tags",
					`{"genre":[{"id":"5qDZoz1FBC36K73YeoJ2lF","value":"rock"},{"id":"4H0KjnlS2ob9nKLL0zHOqB",`+
						`"value":"pop"}],"mood":[{"id":"1F4tmb516DIlHKFT1KzE1Z","value":"happy"}]}`,
				))
			})

			It("maps participants correctly", func() {
				dba.Album.Participants = model.Participants{
					model.RoleAlbumArtist: model.ParticipantList{_p("AA1", "AlbumArtist1")},
					model.RoleComposer:    model.ParticipantList{{ID: "C1", Name: "Composer1", SubRole: "composer"}},
				}
				Expect(dba.PostMapArgs(args)).To(Succeed())
				Expect(args).To(HaveKeyWithValue(
					"participants",
					`{"albumartist":[{"id":"AA1","name":"AlbumArtist1"}],`+
						`"composer":[{"id":"C1","name":"Composer1","subRole":"composer"}]}`,
				))
			})

			It("maps discs correctly", func() {
				dba.Album.Discs = model.Discs{1: "disc1", 2: "disc2"}
				Expect(dba.PostMapArgs(args)).To(Succeed())
				Expect(args).To(HaveKeyWithValue("discs", `{"1":"disc1","2":"disc2"}`))
			})

			It("maps paths correctly", func() {
				dba.Album.FolderIDs = []string{"folder1", "folder2"}
				Expect(dba.PostMapArgs(args)).To(Succeed())
				Expect(args).To(HaveKeyWithValue("folder_ids", `["folder1","folder2"]`))
			})
		})
	})

	Describe("dbAlbums.toModels", func() {
		It("converts dbAlbums to model.Albums", func() {
			dba := dbAlbums{
				{Album: &model.Album{ID: "1", Name: "name", SongCount: 2, PlayCount: 4}},
				{Album: &model.Album{ID: "2", Name: "name2", SongCount: 3, PlayCount: 6}},
			}
			albums := dba.toModels()
			for i := range dba {
				Expect(albums[i].ID).To(Equal(dba[i].ID))
				Expect(albums[i].Name).To(Equal(dba[i].Name))
				Expect(albums[i].SongCount).To(Equal(dba[i].SongCount))
				Expect(albums[i].PlayCount).To(Equal(dba[i].PlayCount))
			}
		})
	})

	Describe("artistRoleFilter", func() {
		DescribeTable("creates correct SQL expressions for artist roles",
			func(filterName, artistID, expectedRole string) {
				sqlizer := artistRoleFilter(filterName, artistID)
				sql, args, err := sqlizer.ToSql()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(Equal("album.id IN (SELECT album_id FROM album_artists WHERE artist_id = ? AND role IN (?))"))
				Expect(args).To(Equal([]any{artistID, expectedRole}))
			},
			Entry("artist role", "role_artist_id", "123", "artist"),
			Entry("albumartist role", "role_albumartist_id", "456", "albumartist"),
			Entry("composer role", "role_composer_id", "789", "composer"),
		)

		It("works with the actual filter map", func() {
			filters := albumFilters()

			for roleName := range model.AllRoles {
				filterName := "role_" + roleName + "_id"
				filterFunc, exists := filters[filterName]
				Expect(exists).To(BeTrue(), fmt.Sprintf("Filter %s should exist", filterName))

				sqlizer := filterFunc(filterName, "test-id")
				sql, args, err := sqlizer.ToSql()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(Equal("album.id IN (SELECT album_id FROM album_artists WHERE artist_id = ? AND role IN (?))"))
				Expect(args).To(Equal([]any{"test-id", roleName}))
			}
		})

		It("rejects invalid roles", func() {
			sqlizer := artistRoleFilter("role_invalid_id", "123")
			_, _, err := sqlizer.ToSql()
			Expect(err).To(HaveOccurred())
		})

		It("rejects invalid filter names", func() {
			sqlizer := artistRoleFilter("invalid_name", "123")
			_, _, err := sqlizer.ToSql()
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("Participant Foreign Key Handling", func() {
		// albumArtistRecord represents a record in the album_artists table
		type albumArtistRecord struct {
			ArtistID string `db:"artist_id"`
			Role     string `db:"role"`
			SubRole  string `db:"sub_role"`
		}

		var artistRepo *artistRepository
		var artistCtx context.Context

		BeforeEach(func() {
			artistCtx = request.WithUser(ctx, adminUser)
			artistRepo = NewArtistRepository(GetDBXBuilder()).(*artistRepository)
		})

		// Helper to verify album_artists records
		verifyAlbumArtists := func(albumID string, expected []albumArtistRecord) {
			GinkgoHelper()
			var actual []albumArtistRecord
			sq := squirrel.Select("artist_id", "role", "sub_role").
				From("album_artists").
				Where(squirrel.Eq{"album_id": albumID}).
				OrderBy("role", "artist_id", "sub_role")

			err := albumRepo.queryAll(ctx, sq, &actual)
			Expect(err).ToNot(HaveOccurred())
			Expect(actual).To(Equal(expected))
		}

		It("verifies that participant records are actually inserted into database", func() {
			// Create a real artist in the database first
			artist := &model.Artist{
				ID:              "real-artist-1",
				Name:            "Real Artist",
				OrderArtistName: "real artist",
				SortArtistName:  "Artist, Real",
			}
			err := createArtistWithLibrary(artistCtx, artistRepo, artist, 1)
			Expect(err).ToNot(HaveOccurred())

			// Create an album with participants that reference the real artist
			album := &model.Album{
				LibraryID:     1,
				ID:            "test-album-db-insert",
				Name:          "Test Album DB Insert",
				AlbumArtistID: "real-artist-1",
				AlbumArtist:   "Real Artist",
				Participants: model.Participants{
					model.RoleArtist: {
						{ID: "real-artist-1", Name: "Real Artist"},
					},
					model.RoleComposer: {
						{ID: "real-artist-1", Name: "Real Artist", SubRole: "primary"},
					},
				},
			}

			// Insert the album
			err = albumRepo.Put(ctx, album)
			Expect(err).ToNot(HaveOccurred())

			// Verify that participant records were actually inserted into album_artists table
			expected := []albumArtistRecord{
				{ArtistID: "real-artist-1", Role: "artist", SubRole: ""},
				{ArtistID: "real-artist-1", Role: "composer", SubRole: "primary"},
			}
			verifyAlbumArtists(album.ID, expected)

			// Clean up the test artist and album created for this test
			_, _ = artistRepo.executeSQL(artistCtx, squirrel.Delete("artist").Where(squirrel.Eq{"id": artist.ID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
		})

		It("finds albums through the participant-based filters", func() {
			artist := &model.Artist{ID: "filter-artist-1", Name: "Filter Artist", OrderArtistName: "filter artist"}
			Expect(createArtistWithLibrary(artistCtx, artistRepo, artist, 1)).To(Succeed())

			album := &model.Album{
				LibraryID:     1,
				ID:            "filter-album-1",
				Name:          "Filter Album",
				AlbumArtistID: artist.ID,
				AlbumArtist:   artist.Name,
				Participants: model.Participants{
					model.RoleAlbumArtist: {{ID: artist.ID, Name: artist.Name}},
					model.RoleComposer:    {{ID: artist.ID, Name: artist.Name}},
				},
			}
			Expect(albumRepo.Put(ctx, album)).To(Succeed())

			byArtist, err := albumRepo.GetAll(ctx, model.QueryOptions{Filters: artistFilter("artist_id", artist.ID)})
			Expect(err).ToNot(HaveOccurred())
			Expect(byArtist).To(HaveLen(1))
			Expect(byArtist[0].ID).To(Equal(album.ID))

			byComposer, err := albumRepo.GetAll(ctx, model.QueryOptions{Filters: artistRoleFilter("role_composer_id", artist.ID)})
			Expect(err).ToNot(HaveOccurred())
			Expect(byComposer).To(HaveLen(1))

			byLyricist, err := albumRepo.GetAll(ctx, model.QueryOptions{Filters: artistRoleFilter("role_lyricist_id", artist.ID)})
			Expect(err).ToNot(HaveOccurred())
			Expect(byLyricist).To(BeEmpty())

			byAnyRole, err := albumRepo.GetAll(ctx, model.QueryOptions{Filters: allRolesFilter("role_total_id", artist.ID)})
			Expect(err).ToNot(HaveOccurred())
			Expect(byAnyRole).To(HaveLen(1))

			count, err := albumRepo.CountAll(ctx, model.QueryOptions{Filters: artistFilter("artist_id", artist.ID)})
			Expect(err).ToNot(HaveOccurred())
			Expect(count).To(Equal(int64(1)))

			_, _ = artistRepo.executeSQL(artistCtx, squirrel.Delete("artist").Where(squirrel.Eq{"id": artist.ID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
		})

		It("clears album_artists rows when saved with empty participants", func() {
			artist := &model.Artist{ID: "clear-artist-1", Name: "Clear Artist", OrderArtistName: "clear artist"}
			Expect(createArtistWithLibrary(artistCtx, artistRepo, artist, 1)).To(Succeed())

			album := &model.Album{
				LibraryID:     1,
				ID:            "clear-album-1",
				Name:          "Clear Album",
				AlbumArtistID: artist.ID,
				AlbumArtist:   artist.Name,
				Participants: model.Participants{
					model.RoleAlbumArtist: {{ID: artist.ID, Name: artist.Name}},
				},
			}
			DeferCleanup(func() {
				_, _ = artistRepo.executeSQL(artistCtx, squirrel.Delete("artist").Where(squirrel.Eq{"id": artist.ID}))
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
			})
			Expect(albumRepo.Put(ctx, album)).To(Succeed())
			verifyAlbumArtists(album.ID, []albumArtistRecord{{ArtistID: artist.ID, Role: "albumartist", SubRole: ""}})

			album.Participants = model.Participants{}
			Expect(albumRepo.Put(ctx, album)).To(Succeed())
			verifyAlbumArtists(album.ID, []albumArtistRecord{})
		})

		It("filters out invalid artist IDs leaving only valid participants in database", func() {
			// Create two real artists in the database
			artist1 := &model.Artist{
				ID:              "real-artist-mix-1",
				Name:            "Real Artist 1",
				OrderArtistName: "real artist 1",
			}
			artist2 := &model.Artist{
				ID:              "real-artist-mix-2",
				Name:            "Real Artist 2",
				OrderArtistName: "real artist 2",
			}
			err := createArtistWithLibrary(artistCtx, artistRepo, artist1, 1)
			Expect(err).ToNot(HaveOccurred())
			err = createArtistWithLibrary(artistCtx, artistRepo, artist2, 1)
			Expect(err).ToNot(HaveOccurred())

			// Create an album with mix of valid and invalid artist IDs
			album := &model.Album{
				LibraryID:     1,
				ID:            "test-album-mixed-validity",
				Name:          "Test Album Mixed Validity",
				AlbumArtistID: "real-artist-mix-1",
				AlbumArtist:   "Real Artist 1",
				Participants: model.Participants{
					model.RoleArtist: {
						{ID: "real-artist-mix-1", Name: "Real Artist 1"},
						{ID: "non-existent-mix-1", Name: "Non Existent 1"},
						{ID: "real-artist-mix-2", Name: "Real Artist 2"},
					},
					model.RoleComposer: {
						{ID: "non-existent-mix-2", Name: "Non Existent 2"},
						{ID: "real-artist-mix-1", Name: "Real Artist 1"},
					},
				},
			}

			// This should not fail - only valid artists should be inserted
			err = albumRepo.Put(ctx, album)
			Expect(err).ToNot(HaveOccurred())

			// Verify that only valid artist IDs were inserted into album_artists table
			// Non-existent artists should be filtered out by the INNER JOIN
			expected := []albumArtistRecord{
				{ArtistID: "real-artist-mix-1", Role: "artist", SubRole: ""},
				{ArtistID: "real-artist-mix-2", Role: "artist", SubRole: ""},
				{ArtistID: "real-artist-mix-1", Role: "composer", SubRole: ""},
			}
			verifyAlbumArtists(album.ID, expected)

			// Clean up the test artists and album created for this test
			artistIDs := []string{artist1.ID, artist2.ID}
			_, _ = artistRepo.executeSQL(artistCtx, squirrel.Delete("artist").Where(squirrel.Eq{"id": artistIDs}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
		})

		It("handles complex nested JSON with multiple roles and sub-roles", func() {
			// Create 4 artists for this test
			artists := []*model.Artist{
				{ID: "complex-artist-1", Name: "Lead Vocalist", OrderArtistName: "lead vocalist"},
				{ID: "complex-artist-2", Name: "Guitarist", OrderArtistName: "guitarist"},
				{ID: "complex-artist-3", Name: "Producer", OrderArtistName: "producer"},
				{ID: "complex-artist-4", Name: "Engineer", OrderArtistName: "engineer"},
			}

			for _, artist := range artists {
				err := createArtistWithLibrary(artistCtx, artistRepo, artist, 1)
				Expect(err).ToNot(HaveOccurred())
			}

			// Create album with complex participant structure
			album := &model.Album{
				LibraryID:     1,
				ID:            "test-album-complex-json",
				Name:          "Test Album Complex JSON",
				AlbumArtistID: "complex-artist-1",
				AlbumArtist:   "Lead Vocalist",
				Participants: model.Participants{
					model.RoleArtist: {
						{ID: "complex-artist-1", Name: "Lead Vocalist"},
						{ID: "complex-artist-2", Name: "Guitarist", SubRole: "lead guitar"},
						{ID: "complex-artist-2", Name: "Guitarist", SubRole: "rhythm guitar"},
					},
					model.RoleProducer: {
						{ID: "complex-artist-3", Name: "Producer", SubRole: "executive"},
					},
					model.RoleEngineer: {
						{ID: "complex-artist-4", Name: "Engineer", SubRole: "mixing"},
						{ID: "complex-artist-4", Name: "Engineer", SubRole: "mastering"},
					},
				},
			}

			err := albumRepo.Put(ctx, album)
			Expect(err).ToNot(HaveOccurred())

			// Verify complex JSON structure was correctly parsed and inserted
			expected := []albumArtistRecord{
				{ArtistID: "complex-artist-1", Role: "artist", SubRole: ""},
				{ArtistID: "complex-artist-2", Role: "artist", SubRole: "lead guitar"},
				{ArtistID: "complex-artist-2", Role: "artist", SubRole: "rhythm guitar"},
				{ArtistID: "complex-artist-4", Role: "engineer", SubRole: "mastering"},
				{ArtistID: "complex-artist-4", Role: "engineer", SubRole: "mixing"},
				{ArtistID: "complex-artist-3", Role: "producer", SubRole: "executive"},
			}
			verifyAlbumArtists(album.ID, expected)

			// Clean up the test artists and album created for this test
			artistIDs := make([]string, len(artists))
			for i, artist := range artists {
				artistIDs[i] = artist.ID
			}
			_, _ = artistRepo.executeSQL(artistCtx, squirrel.Delete("artist").Where(squirrel.Eq{"id": artistIDs}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
		})

		It("handles albums with non-existent artist IDs without constraint errors", func() {
			// Regression test for foreign key constraint error when album participants
			// contain artist IDs that don't exist in the artist table

			// Create an album with participants that reference non-existent artist IDs
			album := &model.Album{
				LibraryID:     1,
				ID:            "test-album-fk-constraints",
				Name:          "Test Album with Invalid Artist References",
				AlbumArtistID: "non-existent-artist-1",
				AlbumArtist:   "Non Existent Album Artist",
				Participants: model.Participants{
					model.RoleArtist: {
						{ID: "non-existent-artist-1", Name: "Non Existent Artist 1"},
						{ID: "non-existent-artist-2", Name: "Non Existent Artist 2"},
					},
					model.RoleComposer: {
						{ID: "non-existent-composer-1", Name: "Non Existent Composer 1"},
						{ID: "non-existent-composer-2", Name: "Non Existent Composer 2"},
					},
					model.RoleAlbumArtist: {
						{ID: "non-existent-album-artist-1", Name: "Non Existent Album Artist 1"},
					},
				},
			}

			// This should not fail with foreign key constraint error
			// The updateParticipants method should handle non-existent artist IDs gracefully
			err := albumRepo.Put(ctx, album)
			Expect(err).ToNot(HaveOccurred())

			// Verify that no participant records were inserted since all artist IDs were invalid
			// The INNER JOIN with the artist table should filter out all non-existent artists
			verifyAlbumArtists(album.ID, []albumArtistRecord{})

			// Clean up the test album created for this test
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
		})

		It("removes stale role associations when artist role changes", func() {
			// Regression test for issue #4242: Composers displayed in albumartist list
			// This happens when an artist's role changes (e.g., was both albumartist and composer,
			// now only composer) and the old role association isn't properly removed.

			// Create an artist that will have changing roles
			artist := &model.Artist{
				ID:              "role-change-artist-1",
				Name:            "Role Change Artist",
				OrderArtistName: "role change artist",
			}
			err := createArtistWithLibrary(artistCtx, artistRepo, artist, 1)
			Expect(err).ToNot(HaveOccurred())

			// Create album with artist as both albumartist and composer
			album := &model.Album{
				LibraryID:     1,
				ID:            "test-album-role-change",
				Name:          "Test Album Role Change",
				AlbumArtistID: "role-change-artist-1",
				AlbumArtist:   "Role Change Artist",
				Participants: model.Participants{
					model.RoleAlbumArtist: {
						{ID: "role-change-artist-1", Name: "Role Change Artist"},
					},
					model.RoleComposer: {
						{ID: "role-change-artist-1", Name: "Role Change Artist"},
					},
				},
			}

			err = albumRepo.Put(ctx, album)
			Expect(err).ToNot(HaveOccurred())

			// Verify initial state: artist has both albumartist and composer roles
			expected := []albumArtistRecord{
				{ArtistID: "role-change-artist-1", Role: "albumartist", SubRole: ""},
				{ArtistID: "role-change-artist-1", Role: "composer", SubRole: ""},
			}
			verifyAlbumArtists(album.ID, expected)

			// Now update album so artist is ONLY a composer (remove albumartist role)
			album.Participants = model.Participants{
				model.RoleComposer: {
					{ID: "role-change-artist-1", Name: "Role Change Artist"},
				},
			}

			err = albumRepo.Put(ctx, album)
			Expect(err).ToNot(HaveOccurred())

			// Verify that the albumartist role was removed - only composer should remain
			// This is the key test: before the fix, the albumartist role would remain
			// causing composers to appear in the albumartist filter
			expectedAfter := []albumArtistRecord{
				{ArtistID: "role-change-artist-1", Role: "composer", SubRole: ""},
			}
			verifyAlbumArtists(album.ID, expectedAfter)

			// Clean up
			_, _ = artistRepo.executeSQL(artistCtx, squirrel.Delete("artist").Where(squirrel.Eq{"id": artist.ID}))
			_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": album.ID}))
		})
	})

	Describe("GetYears", func() {
		It("returns distinct album years ascending, excluding zero", func() {
			years, err := albumRepo.GetYears(ctx)
			Expect(err).ToNot(HaveOccurred())
			// Sorted ascending, no duplicates, no zero-year entries.
			Expect(sort.IsSorted(sort.IntSlice(years))).To(BeTrue())
			Expect(years).ToNot(ContainElement(0))
			for i := 1; i < len(years); i++ {
				Expect(years[i]).To(BeNumerically(">", years[i-1])) // strictly increasing = distinct
			}
		})

		It("deduplicates repeated years", func() {
			// Regression test: verify that DISTINCT is applied in the SQL.
			// Insert two albums with the same non-zero max_year (2005).
			album1 := &model.Album{LibraryID: 1, ID: "dedup-test-1", Name: "Album 1", MaxYear: 2005}
			album2 := &model.Album{LibraryID: 1, ID: "dedup-test-2", Name: "Album 2", MaxYear: 2005}
			Expect(albumRepo.Put(ctx, album1)).To(Succeed())
			Expect(albumRepo.Put(ctx, album2)).To(Succeed())
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": []string{"dedup-test-1", "dedup-test-2"}}))
			})

			years, err := albumRepo.GetYears(ctx)
			Expect(err).ToNot(HaveOccurred())

			// Count occurrences of 2005 in the result
			count := 0
			for _, y := range years {
				if y == 2005 {
					count++
				}
			}
			Expect(count).To(Equal(1), "year 2005 should appear exactly once despite two albums having it")
		})

		It("scopes years to the given libraries", func() {
			all, err := albumRepo.GetYears(ctx)
			Expect(err).ToNot(HaveOccurred())
			// A library with no albums yields no years.
			scoped, err := albumRepo.GetYears(ctx, 99999)
			Expect(err).ToNot(HaveOccurred())
			Expect(scoped).To(BeEmpty())
			Expect(all).ToNot(BeEmpty())
		})

		It("excludes years that belong only to missing albums", func() {
			gone := &model.Album{LibraryID: 1, ID: "missing-year-1", Name: "Gone", MaxYear: 1911, Missing: true}
			Expect(albumRepo.Put(ctx, gone)).To(Succeed())
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": "missing-year-1"}))
			})

			years, err := albumRepo.GetYears(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(years).ToNot(ContainElement(1911))
		})
	})

	Describe("wrapAlbumCursor", func() {
		It("does not panic when the cursor yields a dbAlbum with nil Album", func() {
			// Simulate what queryWithStableResults does on the rows.Err() path:
			// it yields a zero-value dbAlbum (where Album is nil) with an error.
			dbErr := errors.New("database is locked")
			cursor := func(yield func(dbAlbum, error) bool) {
				var empty dbAlbum // Album pointer is nil
				yield(empty, dbErr)
			}

			// wrapAlbumCursor should handle the nil Album without panicking
			wrappedCursor := wrapAlbumCursor(cursor)
			var gotErr error
			Expect(func() {
				for _, err := range wrappedCursor {
					gotErr = err
				}
			}).ToNot(Panic())
			Expect(gotErr).To(HaveOccurred())
			Expect(gotErr.Error()).To(ContainSubstring("unexpected nil model.Album"))
			Expect(errors.Is(gotErr, dbErr)).To(BeTrue(), "should wrap the original cursor error")
		})

		It("yields albums from a valid cursor", func() {
			album := &model.Album{ID: "a1", Name: "Test"}
			cursor := func(yield func(dbAlbum, error) bool) {
				yield(dbAlbum{Album: album}, nil)
			}

			wrappedCursor := wrapAlbumCursor(cursor)
			var albums []model.Album
			for a, err := range wrappedCursor {
				Expect(err).ToNot(HaveOccurred())
				albums = append(albums, a)
			}
			Expect(albums).To(HaveLen(1))
			Expect(albums[0].ID).To(Equal("a1"))
		})
	})

	Describe("ReplayGain", func() {
		BeforeEach(func() {
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": []string{"rg-1", "rg-2"}}))
			})
		})
		It("round-trips album ReplayGain gain and peak", func() {
			Expect(albumRepo.Put(ctx, &model.Album{
				ID: "rg-1", Name: "rg", LibraryID: 1,
				RGAlbumGain: new(-7.5), RGAlbumPeak: new(0.98),
			})).To(Succeed())
			got, err := albumRepo.Get(ctx, "rg-1")
			Expect(err).ToNot(HaveOccurred())
			Expect(got.RGAlbumGain).ToNot(BeNil())
			Expect(*got.RGAlbumGain).To(Equal(-7.5))
			Expect(got.RGAlbumPeak).ToNot(BeNil())
			Expect(*got.RGAlbumPeak).To(Equal(0.98))
		})
		It("reads nil when ReplayGain is unset", func() {
			Expect(albumRepo.Put(ctx, &model.Album{ID: "rg-2", Name: "rg2", LibraryID: 1})).To(Succeed())
			got, err := albumRepo.Get(ctx, "rg-2")
			Expect(err).ToNot(HaveOccurred())
			Expect(got.RGAlbumGain).To(BeNil())
			Expect(got.RGAlbumPeak).To(BeNil())
		})
	})

	// Exists must apply the same library filter as Get/GetAll/CountAll.
	Describe("Exists library visibility", func() {
		It("hides an album the user has no library access to", func() {
			Expect(albumRepo.Put(ctx, &model.Album{ID: "vis-album", Name: "Vis", LibraryID: 1})).To(Succeed())
			DeferCleanup(func() {
				_, _ = albumRepo.executeSQL(ctx, squirrel.Delete("album").Where(squirrel.Eq{"id": "vis-album"}))
			})

			Expect(albumRepo.Exists(ctx, "vis-album")).To(BeTrue(), "admin sees it")

			restricted := model.User{ID: "restricted_album_user", UserName: "ra", Name: "RA", Email: "ra@t.com"}
			rctx := request.WithUser(GinkgoT().Context(), restricted)
			Expect(albumRepo.Exists(rctx, "vis-album")).To(BeFalse())
		})

		It("keeps per-user library visibility separate on a shared repository", func() {
			adminCtx := request.WithUser(ctx, adminUser)
			adminCount, err := albumRepo.CountAll(adminCtx)
			Expect(err).ToNot(HaveOccurred())
			Expect(adminCount).To(BeNumerically(">", 0))

			// A user with no library grants, so its visibility can't drift with other specs
			restrictedCtx := request.WithUser(ctx, model.User{ID: "shared-repo-restricted"})
			restrictedCount, err := albumRepo.CountAll(restrictedCtx)
			Expect(err).ToNot(HaveOccurred())
			Expect(restrictedCount).To(BeZero())

			var wg sync.WaitGroup
			for i := range 20 {
				wg.Add(1)
				go func(i int) {
					defer GinkgoRecover()
					defer wg.Done()
					c, want := adminCtx, adminCount
					if i%2 == 1 {
						c, want = restrictedCtx, restrictedCount
					}
					got, err := albumRepo.CountAll(c)
					Expect(err).ToNot(HaveOccurred())
					Expect(got).To(Equal(want))
				}(i)
			}
			wg.Wait()
		})
	})
})

func _p(id, name string, sortName ...string) model.Participant {
	p := model.Participant{ID: id, Name: name}
	if len(sortName) > 0 {
		p.SortArtistName = sortName[0]
	}
	return p
}
