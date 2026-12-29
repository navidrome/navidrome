package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"
)

var _ = Describe("MediaRepository", func() {
	var mr model.MediaFileRepository
	var ctx context.Context

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), model.User{ID: "userid"})
		mr = newSQLStore(testDB()).MediaFile()
	})

	DescribeTable("Read and ReadAll send the library path only to admins",
		func(user model.User, matcher types.GomegaMatcher) {
			userCtx := request.WithUser(ctx, user)
			mf, err := mr.Read(userCtx, songDayInALife.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.LibraryPath).To(matcher)

			all, err := mr.ReadAll(userCtx)
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(HaveEach(HaveField("LibraryPath", matcher)))
		},
		Entry("regular user", regularUser, BeEmpty()),
		Entry("admin", adminUser, Not(BeEmpty())),
	)

	Describe("GetAlbumIDsByFolder", func() {
		var lib model.Library
		var albumRoot, disc1, sibling *model.Folder

		BeforeEach(func() {
			libPtr, err := newSQLStore(testDB()).Library().Get(ctx, 1)
			Expect(err).ToNot(HaveOccurred())
			lib = *libPtr

			folderRepo := newSQLStore(testDB()).Folder()
			albumRoot = model.NewFolder(lib, "ByFolder/Album")
			disc1 = model.NewFolder(lib, "ByFolder/Album/CD1")
			sibling = model.NewFolder(lib, "ByFolder/Other")
			for _, f := range []*model.Folder{albumRoot, disc1, sibling} {
				Expect(folderRepo.Put(ctx, f)).To(Succeed())
			}
			// Tracks live in the disc subfolder; the sibling album is the negative control.
			Expect(mr.Put(ctx, &model.MediaFile{ID: "fol-mf-1", LibraryID: 1, AlbumID: "fol-al-1", FolderID: disc1.ID, Path: "t/1.mp3"})).To(Succeed())
			Expect(mr.Put(ctx, &model.MediaFile{ID: "fol-mf-2", LibraryID: 1, AlbumID: "fol-al-1", FolderID: disc1.ID, Path: "t/2.mp3"})).To(Succeed())
			Expect(mr.Put(ctx, &model.MediaFile{ID: "fol-mf-3", LibraryID: 1, AlbumID: "fol-al-2", FolderID: sibling.ID, Path: "t/3.mp3"})).To(Succeed())
			Expect(mr.Put(ctx, &model.MediaFile{ID: "fol-mf-4", LibraryID: 1, AlbumID: "fol-al-3", FolderID: disc1.ID, Path: "t/4.mp3", Missing: true})).To(Succeed())
			DeferCleanup(func() {
				_, _ = sqlb.Expr("DELETE FROM media_file WHERE id LIKE 'fol-mf-%'").Exec(ctx, testDB())
				_, _ = sqlb.Expr("DELETE FROM folder WHERE path LIKE 'ByFolder%' OR name = 'ByFolder'").Exec(ctx, testDB())
			})
		})

		It("returns the distinct album IDs of non-missing tracks in the folder", func() {
			ids, err := mr.GetAlbumIDsByFolder(ctx, lib, disc1.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(ConsistOf("fol-al-1"))
		})

		It("also matches albums whose tracks are in a direct child of the folder", func() {
			// A cover in the album root must reach the album whose tracks sit in CD1
			ids, err := mr.GetAlbumIDsByFolder(ctx, lib, albumRoot.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(ConsistOf("fol-al-1"))
		})

	})

	Describe("GetCursor", func() {
		It("yields the same media files as GetAll", func() {
			opts := model.QueryOptions{Sort: "title"}
			want, err := mr.GetAll(ctx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(collectCursor(mr.GetCursor(ctx, opts))).To(Equal([]model.MediaFile(want)))
		})

		It("honors Max/Offset like GetAll", func() {
			opts := model.QueryOptions{Sort: "title", Max: 2, Offset: 1}
			want, err := mr.GetAll(ctx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(collectCursor(mr.GetCursor(ctx, opts))).To(Equal([]model.MediaFile(want)))
		})
	})

	It("gets mediafile from the DB", func() {
		actual, err := mr.Get(ctx, "1004")
		Expect(err).ToNot(HaveOccurred())
		actual.CreatedAt, actual.AddedAt = time.Time{}, time.Time{}
		Expect(actual).To(Equal(&songAntenna))
	})

	It("counts the number of mediafiles in the DB", func() {
		Expect(mr.CountAll(ctx)).To(Equal(int64(13)))
	})

	Describe("CountAll annotation-join gating", func() {
		var adminRepo model.MediaFileRepository
		var adminCtx context.Context

		BeforeEach(func() {
			adminCtx = request.WithUser(ctx, model.User{ID: "userid", IsAdmin: true})
			adminRepo = newSQLStore(testDB()).MediaFile()
		})

		It("counts starred songs when an annotation filter is present", func() {
			// Come Together (id 1002) is starred for the admin user in the seed data
			count, err := adminRepo.CountAll(adminCtx, model.QueryOptions{
				Filters: starredFilter("starred", "true"),
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(count).To(Equal(int64(1)))
		})

		It("counts with starred=false without a 'no such column' error (join kept)", func() {
			count, err := adminRepo.CountAll(adminCtx, model.QueryOptions{
				Filters: starredFilter("starred", "false"),
			})
			Expect(err).ToNot(HaveOccurred())
			// All songs except the one starred one
			Expect(count).To(Equal(int64(12)))
		})

	})

	Describe("CountBySuffix", func() {
		var mp3File, flacFile1, flacFile2, flacUpperFile model.MediaFile

		BeforeEach(func() {
			mp3File = model.MediaFile{ID: "suffix-mp3", LibraryID: 1, Suffix: "mp3", Path: "test/file.mp3"}
			flacFile1 = model.MediaFile{ID: "suffix-flac1", LibraryID: 1, Suffix: "flac", Path: "test/file1.flac"}
			flacFile2 = model.MediaFile{ID: "suffix-flac2", LibraryID: 1, Suffix: "flac", Path: "test/file2.flac"}
			flacUpperFile = model.MediaFile{ID: "suffix-FLAC", LibraryID: 1, Suffix: "FLAC", Path: "test/file.FLAC"}

			Expect(mr.Put(ctx, &mp3File)).To(Succeed())
			Expect(mr.Put(ctx, &flacFile1)).To(Succeed())
			Expect(mr.Put(ctx, &flacFile2)).To(Succeed())
			Expect(mr.Put(ctx, &flacUpperFile)).To(Succeed())
		})

		AfterEach(func() {
			_ = mr.Delete(ctx, mp3File.ID)
			_ = mr.Delete(ctx, flacFile1.ID)
			_ = mr.Delete(ctx, flacFile2.ID)
			_ = mr.Delete(ctx, flacUpperFile.ID)
		})

		It("counts media files grouped by suffix with lowercase normalization", func() {
			counts, err := mr.CountBySuffix(ctx)
			Expect(err).ToNot(HaveOccurred())

			// Should have lowercase keys only
			Expect(counts).To(HaveKey("mp3"))
			Expect(counts).To(HaveKey("flac"))
			Expect(counts).ToNot(HaveKey("FLAC"))

			// mp3: 1 file
			Expect(counts["mp3"]).To(Equal(int64(1)))
			// flac: 3 files (2 lowercase + 1 uppercase normalized)
			Expect(counts["flac"]).To(Equal(int64(3)))
		})
	})

	It("returns songs ordered by lyrics with a specific title/artist", func() {
		// attempt to mimic songsByArtistTitleWithLyricsFirst from core/lyrics, except we want all items
		results, err := mr.GetAll(ctx, model.QueryOptions{
			Sort:  "lyrics, updated_at",
			Order: "desc",
			Filters: sqlb.And{
				sqlb.Eq{"title": "Antenna"},
				sqlb.Or{
					Exists("json_tree(participants, '$.albumartist')", sqlb.Eq{"value": "Kraftwerk"}),
					Exists("json_tree(participants, '$.artist')", sqlb.Eq{"value": "Kraftwerk"}),
				},
			},
		})

		Expect(err).ToNot(HaveOccurred())
		Expect(results).To(HaveLen(3))
		Expect(results[0].Lyrics).To(Equal(`[{"lang":"xxx","line":[{"value":"This is a set of lyrics"}],"synced":false}]`))
		for _, item := range results[1:] {
			Expect(item.Lyrics).To(Equal("[]"))
			Expect(item.Title).To(Equal("Antenna"))
			Expect(item.Participants[model.RoleArtist][0].Name).To(Equal("Kraftwerk"))
		}
	})

	DescribeTable("ReadAll preserves title ties across Native pages",
		func(sort, order string, filter map[string]any, want []string) {
			adminCtx, lib, _ := restrictedFixture("native-title")
			for i, id := range []string{"tie-c", "tie-a", "tie-b"} {
				track := model.MediaFile{
					ID: id, Path: "native-title/" + id, LibraryID: lib.ID,
					Title: "Native Title", OrderTitle: "native-title",
				}
				if i == 1 {
					track.LibraryID = 1
				}
				Expect(mr.Put(adminCtx, &track)).To(Succeed())
				DeferCleanup(func() { _ = mr.Delete(adminCtx, id) })
			}

			conf.Update(func(c *conf.Options) { c.DevOffsetOptimize = 0 })
			opts := rest.QueryOptions{Sort: sort, Order: order, Max: 1, Filters: filter}
			first, err := mr.ReadAll(adminCtx, opts)
			Expect(err).ToNot(HaveOccurred())
			opts.Offset, opts.Max = 1, 2
			last, err := mr.ReadAll(adminCtx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(slice.Map(append(first, last...), func(m model.MediaFile) string { return m.ID })).To(Equal(want))
		},
		Entry("ascending", "title", "asc", map[string]any{"order_title": "native-title"}, []string{"tie-c", "tie-a", "tie-b"}),
		Entry("descending", "title", "desc", map[string]any{"order_title": "native-title"}, []string{"tie-b", "tie-a", "tie-c"}),
		Entry("order title column", "orderTitle", "asc", map[string]any{"order_title": "native-title"}, []string{"tie-c", "tie-a", "tie-b"}),
		Entry("track ID lookup", "title", "asc", map[string]any{"id": []string{"tie-b", "tie-c", "tie-a"}}, []string{"tie-a", "tie-b", "tie-c"}),
	)

	It("pages visible tracks using the title index that includes library access", func() {
		spy := &querySpy{DBTX: testDB()}
		c := criteria.Criteria{Sort: "title", Limit: 2, Offset: 2}
		_, err := newSQLStore(spy).MediaFile().GetAllByCriteria(request.WithUser(ctx, adminUser), c)
		Expect(err).ToNot(HaveOccurred())

		stmt := spy.statements[0]
		plan, err := queryPlan(testDB(), stmt.query, stmt.args...)
		Expect(err).ToNot(HaveOccurred())
		Expect(plan).To(ContainElement(ContainSubstring("media_file_visible_title")))
	})

	Describe("native API song list", func() {
		var adminCtx context.Context

		BeforeEach(func() {
			adminCtx = request.WithUser(ctx, adminUser)
			gone := model.MediaFile{ID: "list-missing", Path: "list-missing", LibraryID: 1, Title: "A", OrderTitle: "a", Missing: true}
			Expect(mr.Put(adminCtx, &gone)).To(Succeed())
			DeferCleanup(func() { _ = mr.Delete(adminCtx, gone.ID) })
		})

		DescribeTable("filters by missing", func(value string, wantMissing bool, wantCount int) {
			opts := rest.QueryOptions{Sort: "title", Filters: map[string]any{"missing": value}}
			tracks, err := mr.ReadAll(adminCtx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(tracks).To(HaveLen(wantCount))
			Expect(tracks).To(HaveEach(HaveField("Missing", wantMissing)))
			Expect(mr.Count(adminCtx, opts)).To(BeEquivalentTo(wantCount))
		},
			Entry("only visible tracks", "false", false, 13),
			Entry("only missing tracks", "true", true, 1),
		)

		DescribeTable("reads visible tracks in sort order instead of sorting the library", func(sort string, filters map[string]any) {
			spy := analyzedSpy()
			_, err := newSQLStore(spy).MediaFile().ReadAll(adminCtx,
				rest.QueryOptions{Sort: sort, Max: 2, Filters: filters})
			Expect(err).ToNot(HaveOccurred())
			Expect(spy.plan(spy.statements[0])).ToNot(ContainElement("USE TEMP B-TREE FOR ORDER BY"))
		},
			Entry("by title", "title", map[string]any{"missing": "false"}),
			Entry("by artist", "artist", map[string]any{"missing": "false"}),
			Entry("by date added", "recently_added", map[string]any{"missing": "false"}),
			Entry("with an empty library filter", "title", map[string]any{"missing": "false", "library_id": ""}),
		)

		DescribeTable("reads only the tracks of the libraries it lists", func(user func() context.Context, filters map[string]any) {
			userCtx, spy := user(), analyzedSpy()
			repo := newSQLStore(spy).MediaFile()
			opts := rest.QueryOptions{Sort: "title", Max: 2, Filters: filters}
			_, err := repo.ReadAll(userCtx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(repo.Count(userCtx, opts)).To(BeNumerically(">", 0))

			lists := slices.DeleteFunc(slices.Clone(spy.statements), func(s spiedStatement) bool { return !strings.Contains(s.query, "FROM media_file") })
			Expect(lists).To(HaveLen(2))
			for _, stmt := range lists {
				Expect(spy.plan(stmt)).To(ContainElement(MatchRegexp(`SEARCH media_file .*\(missing=\? AND library_id=\?\)`)))
			}
		},
			Entry("user of one library", asRestricted, map[string]any{"missing": "false"}),
			Entry("admin with a library filter", asAdmin, map[string]any{"missing": "false", "library_id": "1"}),
			Entry("admin with an uppercase library filter", asAdmin, map[string]any{"missing": "false", "LIBRARY_ID": "1"}),
		)

		It("lists and counts starred tracks from the user's stars", func() {
			spy := analyzedSpy()
			repo := newSQLStore(spy).MediaFile()
			opts := rest.QueryOptions{Sort: "title", Max: 2, Filters: map[string]any{"missing": "false", "starred": "true"}}
			tracks, err := repo.ReadAll(adminCtx, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(tracks).To(HaveExactElements(HaveField("ID", songComeTogether.ID)))
			list := spy.statements[0]
			Expect(repo.Count(adminCtx, opts)).To(BeEquivalentTo(1))

			for _, stmt := range []spiedStatement{list, spy.last()} {
				Expect(spy.plan(stmt)).To(ContainElement(ContainSubstring("annotation_user_starred (user_id=? AND item_type=? AND starred>?)")))
			}
		})
	})

	DescribeTable("lists visible tracks with the same plan as without the statistics index", func(sort string) {
		spy := analyzedSpy()
		_, err := newSQLStore(spy).MediaFile().GetAll(request.WithUser(ctx, adminUser),
			model.QueryOptions{Filters: sqlb.Eq{"missing": false}, Sort: sort, Max: 15})
		Expect(err).ToNot(HaveOccurred())

		spy.statements = spy.statements[:1]
		steps := trackSteps(spy)
		_, err = spy.DBTX.ExecContext(ctx, "DROP INDEX media_file_stats")
		Expect(err).ToNot(HaveOccurred())
		Expect(trackSteps(spy)).To(Equal(steps))
	},
		Entry("by duration", "duration"),
		Entry("by year", "year"),
		Entry("by codec", "codec"),
	)

	It("counts a genre without fetching full tracks to check missing files", func() {
		tx, err := testDB().BeginTx(ctx, nil)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(func() {
			Expect(tx.Rollback()).To(Succeed())
			_, err := testDB().ExecContext(ctx, "ANALYZE sqlite_schema")
			Expect(err).ToNot(HaveOccurred())
		})
		// As after a migration, SQLite needs statistics to know that each ID matches one row.
		_, err = tx.ExecContext(ctx, "ANALYZE media_file")
		Expect(err).ToNot(HaveOccurred())
		spy := &querySpy{DBTX: tx}
		c := criteria.Criteria{Expression: criteria.Is{"genre_id": "rock"}}
		_, err = newSQLStore(spy).MediaFile().CountByCriteria(request.WithUser(ctx, adminUser), c)
		Expect(err).ToNot(HaveOccurred())

		stmt := spy.last()
		plan, err := queryPlan(tx, stmt.query, stmt.args...)
		Expect(err).ToNot(HaveOccurred())
		Expect(plan).To(ContainElement(ContainSubstring("SEARCH media_file USING COVERING INDEX media_file_id_missing")))
	})

	Describe("GetAllByCriteria", func() {
		var allIDs []string

		ids := func(mfs model.MediaFiles) []string {
			return slice.Map(mfs, func(mf model.MediaFile) string { return mf.ID })
		}
		page := func(c criteria.Criteria) []string {
			GinkgoHelper()
			c.Expression = criteria.Is{"id": allIDs}
			res, err := mr.GetAllByCriteria(ctx, c)
			Expect(err).ToNot(HaveOccurred())
			return ids(res)
		}

		BeforeEach(func() {
			// Inserted out of id order, with titles that sort apart from both insertion and id order.
			allIDs = []string{"s3", "s1", "s2"}
			for i := 4; i <= 30; i++ {
				allIDs = append(allIDs, fmt.Sprintf("s%d", i))
			}
			for i, id := range allIDs {
				title := fmt.Sprintf("T%02d", (i*7)%31)
				if i < 3 {
					title = "Same"
				}
				mf := model.MediaFile{ID: id, LibraryID: 1, Title: title, OrderTitle: strings.ToLower(title), Path: "sortfields/" + id + ".mp3"}
				Expect(mr.Put(ctx, &mf)).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = sqlb.Delete("media_file").Where(sqlb.Eq{"id": allIDs}).Exec(ctx, testDB())
			})
		})

		randomPage := func(seed string, off int) criteria.Criteria {
			return criteria.Criteria{Sort: "random", Seed: seed, Offset: off, Limit: 10}
		}

		It("gives the same seeded order on every page and on a fresh connection", func() {
			all := slices.Concat(page(randomPage("abc", 0)), page(randomPage("abc", 10)), page(randomPage("abc", 20)))
			Expect(all).To(Equal(page(criteria.Criteria{Sort: "random", Seed: "abc"})))
			Expect(all).To(HaveLen(30))
			Expect(all).To(ConsistOf(allIDs))
			Expect(all).ToNot(Equal(allIDs), "seeded order must not be the insertion order")
			Expect(slices.IsSorted(all)).To(BeFalse(), "seeded order must not be the id order")

			fresh, err := sql.Open(db.Driver, db.Path)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(fresh.Close)
			c := randomPage("abc", 0)
			c.Expression = criteria.Is{"id": allIDs}
			again, err := newSQLStore(fresh).MediaFile().GetAllByCriteria(ctx, c)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids(again)).To(Equal(all[:10]))
		})

		It("lists by an album annotation field next to the track's own annotation", func() {
			alr := newSQLStore(testDB()).Album()
			Expect(alr.SetRating(ctx, 4, albumSgtPeppers.ID)).To(Succeed())
			Expect(alr.SetRating(ctx, 3, albumAbbeyRoad.ID)).To(Succeed())
			Expect(mr.SetRating(ctx, 2, songDayInALife.ID)).To(Succeed())
			DeferCleanup(func() {
				_ = alr.SetRating(ctx, 0, albumSgtPeppers.ID)
				_ = alr.SetRating(ctx, 0, albumAbbeyRoad.ID)
				_ = mr.SetRating(ctx, 0, songDayInALife.ID)
				_, _ = sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": []string{albumSgtPeppers.ID, albumAbbeyRoad.ID, songDayInALife.ID}}).Exec(ctx, testDB())
			})

			c := criteria.Criteria{Expression: criteria.All{
				criteria.Gt{"albumrating": 3},
				criteria.Is{"id": []string{songDayInALife.ID, songComeTogether.ID}},
			}}
			res, err := mr.GetAllByCriteria(ctx, c)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids(res)).To(Equal([]string{songDayInALife.ID}))
			Expect(res[0].Rating).To(Equal(2), "the track's own rating, not the album's")
		})

		It("keeps the user's rating order across pages that split a tie", func() {
			DeferCleanup(func() {
				_, _ = sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": []string{"s1", "s2", "s30"}}).Exec(ctx, testDB())
			})
			Expect(mr.SetRating(ctx, 3, "s1")).To(Succeed())
			Expect(mr.SetRating(ctx, 5, "s2")).To(Succeed())
			Expect(mr.SetRating(ctx, 3, "s30")).To(Succeed())

			c := criteria.Criteria{Sort: "-rating"}
			want := page(c)
			Expect(want).To(HaveLen(len(allIDs)))
			Expect(want[:3]).To(Equal([]string{"s2", "s1", "s30"}))
			var got []string
			c.Limit = 2
			for c.Offset = 0; c.Offset < len(allIDs); c.Offset += c.Limit {
				got = append(got, page(c)...)
			}
			Expect(got).To(Equal(want))
		})

		It("keeps title order across a page boundary within a tie", func() {
			c := criteria.Criteria{Sort: "title", Offset: 2, Limit: 5}
			Expect(page(c)).To(Equal([]string{"s2", "s10", "s19", "s28", "s6"}))
		})

		It("applies library access before skipping tracks for the offset", func() {
			adminCtx, lib, user := restrictedFixture("track-page")
			hidden := model.MediaFile{ID: "hidden", LibraryID: lib.ID, Title: "First", OrderTitle: "first", Path: "hidden.mp3"}
			Expect(mr.Put(adminCtx, &hidden)).To(Succeed())
			allIDs = append(allIDs, hidden.ID)

			c := criteria.Criteria{Expression: criteria.Is{"id": allIDs}, Sort: "title", Offset: 1, Limit: 2}
			res, err := mr.GetAllByCriteria(request.WithUser(ctx, user), c)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids(res)).To(Equal([]string{"s1", "s2"}))
		})

		It("leaves out missing files from the list and the count", func() {
			Expect(mr.MarkMissing(ctx, true, &model.MediaFile{ID: "s1"})).To(Succeed())
			c := criteria.Criteria{Expression: criteria.Is{"id": allIDs}, Limit: 100}
			Expect(page(c)).To(HaveLen(29))
			Expect(page(c)).ToNot(ContainElement("s1"))
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(29)))
		})

		It("counts by an annotation field", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": allIDs}, criteria.Gt{"playcount": 0}}}
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(0)))
			DeferCleanup(func() {
				_, _ = sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": "s1"}).Exec(ctx, testDB())
			})
			Expect(mr.IncPlayCount(ctx, "s1", time.Now())).To(Succeed())
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(1)))
		})

		It("counts every match, ignoring the limit and offset", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": allIDs}, criteria.StartsWith{"title": "T0"}}, Offset: 5, Limit: 2}
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(8)))
		})
	})

	Describe("GetRandom", func() {
		It("returns the requested number of distinct, fully-hydrated media files", func() {
			results, err := mr.GetRandom(ctx, model.QueryOptions{Max: 5})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(5))

			// Each returned row must match its GetAll counterpart exactly — proves Phase 2
			// hydrates full rows (not bare rowids) — and ids must be distinct.
			byID := map[string]model.MediaFile{}
			all, err := mr.GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			for _, mf := range all {
				byID[mf.ID] = mf
			}
			seen := map[string]bool{}
			for _, mf := range results {
				expected, ok := byID[mf.ID]
				Expect(ok).To(BeTrue(), "returned id must be a real media file")
				Expect(mf.Title).To(Equal(expected.Title), "row must be fully hydrated")
				Expect(seen[mf.ID]).To(BeFalse(), "no duplicate rows")
				seen[mf.ID] = true
			}
		})

		It("honors filters", func() {
			results, err := mr.GetRandom(ctx, model.QueryOptions{
				Max:     10,
				Filters: sqlb.Eq{"media_file.title": "Antenna"},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).ToNot(BeEmpty())
			for _, mf := range results {
				Expect(mf.Title).To(Equal("Antenna"))
			}
		})

		It("returns varying results across calls", func() {
			// Retry a few times: two random draws of 5 from 13 rows differ with near-certainty.
			first, err := mr.GetRandom(ctx, model.QueryOptions{Max: 5})
			Expect(err).ToNot(HaveOccurred())
			firstIDs := func() []string {
				ids := make([]string, len(first))
				for i, mf := range first {
					ids[i] = mf.ID
				}
				return ids
			}()
			differed := false
			for range 10 {
				next, err := mr.GetRandom(ctx, model.QueryOptions{Max: 5})
				Expect(err).ToNot(HaveOccurred())
				nextIDs := make([]string, len(next))
				for i, mf := range next {
					nextIDs[i] = mf.ID
				}
				if !reflect.DeepEqual(firstIDs, nextIDs) {
					differed = true
					break
				}
			}
			Expect(differed).To(BeTrue(), "GetRandom should not return an identical set every call")
		})

		It("randomizes order even when Max exceeds the total", func() {
			// Same set of rows every time (all 13), but the order must still be shuffled —
			// guards against Phase 2's `rowid IN (...)` returning rows in rowid order.
			first, err := mr.GetRandom(ctx, model.QueryOptions{Max: 100})
			Expect(err).ToNot(HaveOccurred())
			Expect(first).To(HaveLen(13))
			firstIDs := make([]string, len(first))
			for i, mf := range first {
				firstIDs[i] = mf.ID
			}
			differed := false
			for range 10 {
				next, err := mr.GetRandom(ctx, model.QueryOptions{Max: 100})
				Expect(err).ToNot(HaveOccurred())
				nextIDs := make([]string, len(next))
				for i, mf := range next {
					nextIDs[i] = mf.ID
				}
				if !reflect.DeepEqual(firstIDs, nextIDs) {
					differed = true
					break
				}
			}
			Expect(differed).To(BeTrue(), "order must vary even when returning all rows")
		})
	})

	Describe("Put CreatedAt behavior (#5050)", func() {
		It("sets CreatedAt to now when inserting a new file with zero CreatedAt", func() {
			before := time.Now().Add(-time.Second)
			newFile := model.MediaFile{ID: id.NewRandom(), LibraryID: 1, Path: "test/created-at-zero.mp3"}
			Expect(mr.Put(ctx, &newFile)).To(Succeed())

			retrieved, err := mr.Get(ctx, newFile.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(retrieved.CreatedAt).To(BeTemporally(">", before))

			_ = mr.Delete(ctx, newFile.ID)
		})

		It("preserves CreatedAt when inserting a new file with non-zero CreatedAt", func() {
			originalTime := time.Date(2020, 3, 15, 10, 30, 0, 0, time.UTC)
			newFile := model.MediaFile{
				ID:        id.NewRandom(),
				LibraryID: 1,
				Path:      "test/created-at-preserved.mp3",
				CreatedAt: originalTime,
			}
			Expect(mr.Put(ctx, &newFile)).To(Succeed())

			retrieved, err := mr.Get(ctx, newFile.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(retrieved.CreatedAt).To(BeTemporally("~", originalTime, time.Second))

			_ = mr.Delete(ctx, newFile.ID)
		})

		It("does not reset CreatedAt or BirthTime when updating an existing file", func() {
			originalTime := time.Date(2019, 6, 1, 12, 0, 0, 0, time.UTC)
			fileID := id.NewRandom()
			newFile := model.MediaFile{
				ID:        fileID,
				LibraryID: 1,
				Path:      "test/created-at-update.mp3",
				Title:     "Original Title",
				CreatedAt: originalTime,
				BirthTime: originalTime,
			}
			Expect(mr.Put(ctx, &newFile)).To(Succeed())

			// Update the file with a new title but zero CreatedAt
			updatedFile := model.MediaFile{
				ID:        fileID,
				LibraryID: 1,
				Path:      "test/created-at-update.mp3",
				Title:     "Updated Title",
				// CreatedAt is zero - should NOT overwrite the stored value
			}
			Expect(mr.Put(ctx, &updatedFile)).To(Succeed())

			retrieved, err := mr.Get(ctx, fileID)
			Expect(err).ToNot(HaveOccurred())
			Expect(retrieved.Title).To(Equal("Updated Title"))
			// CreatedAt should still be the original time (not reset)
			Expect(retrieved.CreatedAt).To(BeTemporally("~", originalTime, time.Second))
			Expect(retrieved.BirthTime).To(BeTemporally("~", originalTime, time.Second))

			_ = mr.Delete(ctx, fileID)
		})
	})

	It("checks existence of mediafiles in the DB", func() {
		Expect(mr.Exists(ctx, songAntenna.ID)).To(BeTrue())
		Expect(mr.Exists(ctx, "666")).To(BeFalse())
	})

	It("delete tracks by id", func() {
		newID := id.NewRandom()
		Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: newID})).To(Succeed())

		Expect(mr.Delete(ctx, newID)).To(Succeed())

		_, err := mr.Get(ctx, newID)
		Expect(err).To(MatchError(model.ErrNotFound))
	})

	It("deletes all missing files", func() {
		new1 := model.MediaFile{ID: id.NewRandom(), LibraryID: 1}
		new2 := model.MediaFile{ID: id.NewRandom(), LibraryID: 1}
		Expect(mr.Put(ctx, &new1)).To(Succeed())
		Expect(mr.Put(ctx, &new2)).To(Succeed())
		Expect(mr.MarkMissing(ctx, true, &new1, &new2)).To(Succeed())

		adminCtx := request.WithUser(ctx, model.User{ID: "userid", IsAdmin: true})
		adminRepo := newSQLStore(testDB()).MediaFile()

		// Ensure the files are marked as missing and we have 2 of them
		count, err := adminRepo.CountAll(adminCtx, model.QueryOptions{Filters: sqlb.Eq{"missing": true}})
		Expect(count).To(BeNumerically("==", 2))
		Expect(err).ToNot(HaveOccurred())

		count, err = adminRepo.DeleteAllMissing(adminCtx)
		Expect(err).ToNot(HaveOccurred())
		Expect(count).To(BeNumerically("==", 2))

		_, err = mr.Get(ctx, new1.ID)
		Expect(err).To(MatchError(model.ErrNotFound))
		_, err = mr.Get(ctx, new2.ID)
		Expect(err).To(MatchError(model.ErrNotFound))
	})

	Context("Annotations", func() {
		Describe("AverageRating", func() {
			var raw *mediaFileRepository

			BeforeEach(func() {
				raw = mr.(*mediaFileRepository)
			})

			It("returns 0 when no ratings exist", func() {
				newID := id.NewRandom()
				Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: newID, Path: "test/no-rating.mp3"})).To(Succeed())

				mf, err := mr.Get(ctx, newID)
				Expect(err).ToNot(HaveOccurred())
				Expect(mf.AverageRating).To(Equal(0.0))

				_, _ = raw.executeSQL(ctx, sqlb.Delete("media_file").Where(sqlb.Eq{"id": newID}))
			})

			It("calculates average across multiple users", func() {
				newID := id.NewRandom()
				Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: newID, Path: "test/multi-rating.mp3"})).To(Succeed())

				Expect(mr.SetRating(ctx, 3, newID)).To(Succeed())

				user2Ctx := request.WithUser(GinkgoT().Context(), regularUser)
				user2Repo := newSQLStore(testDB()).MediaFile()
				Expect(user2Repo.SetRating(user2Ctx, 5, newID)).To(Succeed())

				mf, err := mr.Get(ctx, newID)
				Expect(err).ToNot(HaveOccurred())
				Expect(mf.AverageRating).To(Equal(4.0))

				_, _ = raw.executeSQL(ctx, sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": newID}))
				_, _ = raw.executeSQL(ctx, sqlb.Delete("media_file").Where(sqlb.Eq{"id": newID}))
			})

			It("excludes zero ratings from average calculation", func() {
				newID := id.NewRandom()
				Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: newID, Path: "test/zero-excluded.mp3"})).To(Succeed())

				Expect(mr.SetRating(ctx, 4, newID)).To(Succeed())

				user2Ctx := request.WithUser(GinkgoT().Context(), regularUser)
				user2Repo := newSQLStore(testDB()).MediaFile()
				Expect(user2Repo.SetRating(user2Ctx, 0, newID)).To(Succeed())

				mf, err := mr.Get(ctx, newID)
				Expect(err).ToNot(HaveOccurred())
				Expect(mf.AverageRating).To(Equal(4.0))

				_, _ = raw.executeSQL(ctx, sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": newID}))
				_, _ = raw.executeSQL(ctx, sqlb.Delete("media_file").Where(sqlb.Eq{"id": newID}))
			})
		})

		It("preserves play date if and only if provided date is older", func() {
			id := "incplay.playdate"
			Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: id})).To(Succeed())
			playDate := time.Now()
			Expect(mr.IncPlayCount(ctx, id, playDate)).To(Succeed())
			mf, err := mr.Get(ctx, id)
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.PlayDate.Unix()).To(Equal(playDate.Unix()))
			Expect(mf.PlayCount).To(Equal(int64(1)))

			playDateLate := playDate.AddDate(0, 0, 1)
			Expect(mr.IncPlayCount(ctx, id, playDateLate)).To(Succeed())
			mf, err = mr.Get(ctx, id)
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.PlayDate.Unix()).To(Equal(playDateLate.Unix()))
			Expect(mf.PlayCount).To(Equal(int64(2)))

			playDateEarly := playDate.AddDate(0, 0, -1)
			Expect(mr.IncPlayCount(ctx, id, playDateEarly)).To(Succeed())
			mf, err = mr.Get(ctx, id)
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.PlayDate.Unix()).To(Equal(playDateLate.Unix()))
			Expect(mf.PlayCount).To(Equal(int64(3)))
		})

		It("sets a pre-1970 play date on an item never played, and keeps it on a play without a time", func() {
			id := "incplay.pre1970"
			Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: id})).To(Succeed())
			Expect(mr.SetRating(ctx, 3, id)).To(Succeed())
			playDate := time.Date(1950, 1, 1, 0, 0, 0, 0, time.UTC)
			Expect(mr.IncPlayCount(ctx, id, playDate)).To(Succeed())
			mf, err := mr.Get(ctx, id)
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.PlayDate).ToNot(BeNil())
			Expect(mf.PlayDate.Equal(playDate)).To(BeTrue(), "got %s", mf.PlayDate)

			Expect(mr.IncPlayCount(ctx, id, time.Time{})).To(Succeed())
			mf, err = mr.Get(ctx, id)
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.PlayDate).ToNot(BeNil(), "a play without a time keeps the last play date")
			Expect(mf.PlayDate.Equal(playDate)).To(BeTrue(), "got %s", mf.PlayDate)
		})

		It("increments play count on newly starred items", func() {
			id := "star.incplay"
			Expect(mr.Put(ctx, &model.MediaFile{LibraryID: 1, ID: id})).To(Succeed())
			Expect(mr.SetStar(ctx, true, id)).To(Succeed())
			playDate := time.Now()
			Expect(mr.IncPlayCount(ctx, id, playDate)).To(Succeed())

			mf, err := mr.Get(ctx, id)
			Expect(err).ToNot(HaveOccurred())

			Expect(mf.PlayDate.Unix()).To(Equal(playDate.Unix()))
			Expect(mf.PlayCount).To(Equal(int64(1)))
		})
	})

	Context("Sort options", func() {
		Context("recently_added sort", func() {
			var testMediaFiles []model.MediaFile

			BeforeEach(func() {

				// Create test media files with specific timestamps
				testMediaFiles = []model.MediaFile{
					{
						ID:        id.NewRandom(),
						LibraryID: 1,
						Title:     "Old Song",
						Path:      "test/old.mp3",
					},
					{
						ID:        id.NewRandom(),
						LibraryID: 1,
						Title:     "Middle Song",
						Path:      "test/middle.mp3",
					},
					{
						ID:        id.NewRandom(),
						LibraryID: 1,
						Title:     "New Song",
						Path:      "test/new.mp3",
					},
				}

				// Insert test data first
				for i := range testMediaFiles {
					Expect(mr.Put(ctx, &testMediaFiles[i])).To(Succeed())
				}

				// Then manually update timestamps using direct SQL to bypass the repository logic
				db := testDB()

				// Set specific timestamps for testing
				oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
				middleTime := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
				newTime := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)

				// Update "Old Song": created long ago, updated recently
				_, err := sqlb.Update("media_file").
					SetMap(map[sqlb.SQL]any{
						"created_at": oldTime,
						"updated_at": newTime,
						"birth_time": middleTime,
					}).
					Where(sqlb.Eq{"id": testMediaFiles[0].ID}).Exec(ctx, db)
				Expect(err).ToNot(HaveOccurred())

				// Update "Middle Song": created and updated at the same middle time
				_, err = sqlb.Update("media_file").
					SetMap(map[sqlb.SQL]any{
						"created_at": middleTime,
						"updated_at": middleTime,
						"birth_time": newTime,
					}).
					Where(sqlb.Eq{"id": testMediaFiles[1].ID}).Exec(ctx, db)
				Expect(err).ToNot(HaveOccurred())

				// Update "New Song": created recently, updated long ago
				_, err = sqlb.Update("media_file").
					SetMap(map[sqlb.SQL]any{
						"created_at": newTime,
						"updated_at": oldTime,
						"birth_time": oldTime,
					}).
					Where(sqlb.Eq{"id": testMediaFiles[2].ID}).Exec(ctx, db)
				Expect(err).ToNot(HaveOccurred())
			})

			AfterEach(func() {
				// Clean up test data
				for _, mf := range testMediaFiles {
					_ = mr.Delete(ctx, mf.ID)
				}
			})

			When("RecentlyAddedBy is scan", func() {
				var testRepo model.MediaFileRepository

				BeforeEach(func() {
					conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByScan })
					// Create repository AFTER setting config
					testRepo = newSQLStore(testDB()).MediaFile()
				})

				It("sorts by created_at", func() {
					// Get results sorted by recently_added (should use created_at)
					results, err := testRepo.GetAll(ctx, model.QueryOptions{
						Sort:    "recently_added",
						Order:   "desc",
						Filters: sqlb.Eq{"media_file.id": []string{testMediaFiles[0].ID, testMediaFiles[1].ID, testMediaFiles[2].ID}},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(results).To(HaveLen(3))

					// Verify sorting by created_at (newest first in descending order)
					Expect(results[0].Title).To(Equal("New Song"))    // created 2022
					Expect(results[1].Title).To(Equal("Middle Song")) // created 2021
					Expect(results[2].Title).To(Equal("Old Song"))    // created 2020
				})

			})

			When("RecentlyAddedBy is modtime", func() {
				var testRepo model.MediaFileRepository

				BeforeEach(func() {
					conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByModTime })
					// Create repository AFTER setting config
					testRepo = newSQLStore(testDB()).MediaFile()
				})

				It("sorts by updated_at", func() {
					// Get results sorted by recently_added (should use updated_at)
					results, err := testRepo.GetAll(ctx, model.QueryOptions{
						Sort:    "recently_added",
						Order:   "desc",
						Filters: sqlb.Eq{"media_file.id": []string{testMediaFiles[0].ID, testMediaFiles[1].ID, testMediaFiles[2].ID}},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(results).To(HaveLen(3))

					// Verify sorting by updated_at (newest first in descending order)
					Expect(results[0].Title).To(Equal("Old Song"))    // updated 2022
					Expect(results[1].Title).To(Equal("Middle Song")) // updated 2021
					Expect(results[2].Title).To(Equal("New Song"))    // updated 2020
				})
			})

			When("RecentlyAddedBy is birth", func() {
				It("sorts by birth_time", func() {
					conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByBirth })
					results, err := newSQLStore(testDB()).MediaFile().GetAll(ctx, model.QueryOptions{
						Sort:    "recently_added",
						Order:   "desc",
						Filters: sqlb.Eq{"media_file.id": []string{testMediaFiles[0].ID, testMediaFiles[1].ID, testMediaFiles[2].ID}},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(results).To(HaveLen(3))

					Expect(results[0].Title).To(Equal("Middle Song")) // born 2022
					Expect(results[1].Title).To(Equal("Old Song"))    // born 2021
					Expect(results[2].Title).To(Equal("New Song"))    // born 2020
				})

				It("fills AddedAt with the birth time the sort uses", func() {
					conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByBirth })
					mf, err := newSQLStore(testDB()).MediaFile().Get(ctx, testMediaFiles[2].ID)
					Expect(err).ToNot(HaveOccurred())
					Expect(mf.AddedAt).To(BeTemporally("==", mf.BirthTime))
					Expect(mf.AddedAt).ToNot(BeTemporally("==", mf.CreatedAt))
				})
			})

			It("breaks ties deterministically when files share the same created_at", func() {
				conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByScan })
				ctx := log.NewContext(GinkgoT().Context())
				ctx = request.WithUser(ctx, model.User{ID: "userid"})
				repo := newSQLStore(testDB()).MediaFile()

				ids := []string{testMediaFiles[0].ID, testMediaFiles[1].ID, testMediaFiles[2].ID}
				sameTime := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
				_, err := sqlb.Update("media_file").
					Set("created_at", sameTime).
					Where(sqlb.Eq{"id": []string{ids[0], ids[1], ids[2]}}).Exec(ctx, testDB())
				Expect(err).ToNot(HaveOccurred())

				order := func() []string {
					res, err := repo.GetAll(ctx, model.QueryOptions{
						Sort: "recently_added", Order: "desc",
						Filters: sqlb.Eq{"media_file.id": ids}})
					Expect(err).ToNot(HaveOccurred())
					out := make([]string, len(res))
					for i, mf := range res {
						out[i] = mf.ID
					}
					return out
				}
				// Stable across repeated queries (no query-plan-dependent reordering).
				Expect(order()).To(Equal(order()))
			})

		})
	})

	Context("Filters", func() {
		var mfWithoutAnnotation model.MediaFile

		BeforeEach(func() {
			mfWithoutAnnotation = model.MediaFile{ID: "no-annotation-file", LibraryID: 1, Path: "test/no-annotation.mp3", Title: "No Annotation"}
			Expect(mr.Put(ctx, &mfWithoutAnnotation)).To(Succeed())
		})

		AfterEach(func() {
			_ = mr.Delete(ctx, mfWithoutAnnotation.ID)
		})

		Describe("starred", func() {
			It("false includes items without annotations", func() {
				res, err := mr.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"starred": "false"},
				})
				Expect(err).ToNot(HaveOccurred())
				files := res

				var found bool
				for _, f := range files {
					if f.ID == mfWithoutAnnotation.ID {
						found = true
						break
					}
				}
				Expect(found).To(BeTrue(), "MediaFile without annotation should be included in starred=false filter")
			})

			It("true excludes items without annotations", func() {
				res, err := mr.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"starred": "true"},
				})
				Expect(err).ToNot(HaveOccurred())
				files := res

				for _, f := range files {
					Expect(f.ID).ToNot(Equal(mfWithoutAnnotation.ID))
				}
			})
		})

		Describe("path", func() {
			It("matches files whose path starts with the given prefix", func() {
				res, err := mr.ReadAll(ctx, rest.QueryOptions{
					Filters: map[string]any{"path": "test/"},
				})
				Expect(err).ToNot(HaveOccurred())
				files := res

				var found bool
				for _, f := range files {
					Expect(f.Path).To(HavePrefix("test/"))
					if f.ID == mfWithoutAnnotation.ID {
						found = true
					}
				}
				Expect(found).To(BeTrue(), "MediaFile with matching path prefix should be included")
			})

		})
	})

	Describe("Search", func() {
		Context("text search", func() {
			It("finds media files by title", func() {
				results, err := mr.Search(ctx, "Antenna", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(3)) // songAntenna, songAntennaWithLyrics, songAntenna2
				for _, result := range results {
					Expect(result.Title).To(Equal("Antenna"))
				}
			})

		})

		Context("MBID search", func() {
			var mediaFileWithMBID model.MediaFile
			var raw *mediaFileRepository

			BeforeEach(func() {
				raw = mr.(*mediaFileRepository)
				// Create a test media file with MBID
				mediaFileWithMBID = model.MediaFile{
					ID:                "test-mbid-mediafile",
					Title:             "Test MBID MediaFile",
					MbzRecordingID:    "550e8400-e29b-41d4-a716-446655440020", // Valid UUID v4
					MbzReleaseTrackID: "550e8400-e29b-41d4-a716-446655440021", // Valid UUID v4
					LibraryID:         1,
					Path:              "test/path/test.mp3",
				}

				// Insert the test media file into the database
				err := mr.Put(ctx, &mediaFileWithMBID)
				Expect(err).ToNot(HaveOccurred())
			})

			AfterEach(func() {
				// Clean up test data using direct SQL
				_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": mediaFileWithMBID.ID}))
			})

			It("finds media file by mbz_recording_id", func() {
				results, err := mr.Search(ctx, "550e8400-e29b-41d4-a716-446655440020", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(1))
				Expect(results[0].ID).To(Equal("test-mbid-mediafile"))
				Expect(results[0].Title).To(Equal("Test MBID MediaFile"))
			})

			It("finds media file by mbz_release_track_id", func() {
				results, err := mr.Search(ctx, "550e8400-e29b-41d4-a716-446655440021", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(1))
				Expect(results[0].ID).To(Equal("test-mbid-mediafile"))
				Expect(results[0].Title).To(Equal("Test MBID MediaFile"))
			})

			It("missing media files are never returned by search", func() {
				// Create a missing media file with MBID
				missingMediaFile := model.MediaFile{
					ID:             "test-missing-mbid-mediafile",
					Title:          "Test Missing MBID MediaFile",
					MbzRecordingID: "550e8400-e29b-41d4-a716-446655440022",
					LibraryID:      1,
					Path:           "test/path/missing.mp3",
					Missing:        true,
				}

				err := mr.Put(ctx, &missingMediaFile)
				Expect(err).ToNot(HaveOccurred())

				// Search never returns missing media files (hardcoded behavior)
				results, err := mr.Search(ctx, "550e8400-e29b-41d4-a716-446655440022", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty())

				// Clean up
				_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": missingMediaFile.ID}))
			})
		})

		Context("empty query (natural order pagination)", func() {
			It("returns all non-missing files in natural order", func() {
				results, err := mr.Search(ctx, "", model.QueryOptions{Max: 1000})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).ToNot(BeEmpty())
				for _, result := range results {
					Expect(result.Missing).To(BeFalse())
				}
			})

			It(`treats quoted empty query ("") the same as empty`, func() {
				all, err := mr.Search(ctx, "", model.QueryOptions{Max: 1000})
				Expect(err).ToNot(HaveOccurred())
				quoted, err := mr.Search(ctx, `""`, model.QueryOptions{Max: 1000})
				Expect(err).ToNot(HaveOccurred())
				Expect(quoted).To(HaveLen(len(all)))
			})

			It("paginates without overlaps or gaps", func() {
				all, err := mr.Search(ctx, "", model.QueryOptions{Max: 1000})
				Expect(err).ToNot(HaveOccurred())
				Expect(all).To(HaveLen(BeNumerically(">", 3)))

				var paged model.MediaFiles
				pageSize := 3
				for offset := 0; offset < len(all); offset += pageSize {
					page, err := mr.Search(ctx, "", model.QueryOptions{Max: pageSize, Offset: offset})
					Expect(err).ToNot(HaveOccurred())
					paged = append(paged, page...)
				}
				Expect(paged).To(HaveLen(len(all)))
				for i := range all {
					Expect(paged[i].ID).To(Equal(all[i].ID), fmt.Sprintf("row %d differs", i))
				}
			})

		})
	})

	Describe("ReassignReferences", func() {
		var prev, next model.MediaFile
		var pr model.PlaylistRepository
		var pls model.Playlist

		BeforeEach(func() {
			pr = newSQLStore(testDB()).Playlist()
			prev = model.MediaFile{ID: "reassign-prev", LibraryID: 1, Path: "reassign/prev.mp3", Title: "Prev"}
			next = model.MediaFile{ID: "reassign-next", LibraryID: 1, Path: "reassign/next.mp3", Title: "Next"}
			Expect(mr.Put(ctx, &prev)).To(Succeed())
			Expect(mr.Put(ctx, &next)).To(Succeed())
			pls = model.Playlist{Name: "Reassign", OwnerID: "userid"}
			pls.AddMediaFilesByID([]string{prev.ID})
			Expect(pr.Put(ctx, &pls)).To(Succeed())
		})

		AfterEach(func() {
			_ = pr.Delete(ctx, pls.ID)
			_ = mr.Delete(ctx, prev.ID)
			_ = mr.Delete(ctx, next.ID)
			_, _ = mr.(*mediaFileRepository).executeSQL(ctx, sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": []string{prev.ID, next.ID}}))
			_, _ = mr.(*mediaFileRepository).executeSQL(ctx, sqlb.Delete("bookmark").Where(sqlb.Eq{"item_id": []string{prev.ID, next.ID}}))
			_, _ = mr.(*mediaFileRepository).executeSQL(ctx, sqlb.Delete("scrobbles").Where(sqlb.Eq{"media_file_id": []string{prev.ID, next.ID}}))
			_, _ = mr.(*mediaFileRepository).executeSQL(ctx, sqlb.Delete("scrobble_buffer").Where(sqlb.Eq{"media_file_id": []string{prev.ID, next.ID}}))
		})

		It("moves annotations, bookmarks and playlist entries onto the new id", func() {
			Expect(mr.SetRating(ctx, 5, prev.ID)).To(Succeed())
			Expect(mr.AddBookmark(ctx, prev.ID, "here", 42)).To(Succeed())

			Expect(mr.ReassignReferences(ctx, prev.ID, next.ID)).To(Succeed())

			got, err := mr.Get(ctx, next.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(got.Rating).To(Equal(5))

			bookmarks, err := mr.GetBookmarks(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(bookmarks).To(ContainElement(HaveField("Item.ID", next.ID)))

			withTracks, err := pr.GetWithTracks(ctx, pls.ID, false, false)
			Expect(err).ToNot(HaveOccurred())
			Expect(withTracks.Tracks).To(HaveLen(1))
			Expect(withTracks.Tracks[0].MediaFileID).To(Equal(next.ID))
		})

		DescribeTable("finds the rows to move by index",
			func(table string) {
				spy := &querySpy{DBTX: testDB()}
				Expect(newSQLStore(spy).MediaFile().ReassignReferences(ctx, prev.ID, next.ID)).To(Succeed())

				idx := slices.IndexFunc(spy.statements, func(s spiedStatement) bool {
					return strings.HasPrefix(s.query, "UPDATE "+table+" ")
				})
				Expect(idx).ToNot(Equal(-1), "no UPDATE on %s", table)
				plan, err := queryPlan(testDB(), spy.statements[idx].query, spy.statements[idx].args...)
				Expect(err).ToNot(HaveOccurred())
				Expect(plan).To(HaveExactElements(MatchRegexp(`^SEARCH ` + table + ` USING (COVERING )?INDEX`)))
			},
			Entry("playlist tracks", "playlist_tracks"),
			Entry("scrobbles", "scrobbles"),
		)

		It("moves scrobbles and buffered scrobbles onto the new id", func() {
			scrobbles := newSQLStore(testDB()).Scrobble()
			buffer := newSQLStore(testDB()).ScrobbleBuffer()
			Expect(scrobbles.RecordScrobble(ctx, prev.ID, time.Now())).To(Succeed())
			Expect(buffer.Enqueue(ctx, "lastfm", "userid", prev.ID, time.Now())).To(Succeed())

			Expect(mr.ReassignReferences(ctx, prev.ID, next.ID)).To(Succeed())
			Expect(mr.Delete(ctx, prev.ID)).To(Succeed())

			all, err := scrobbles.GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			mine := slice.Map(slice.Filter(all, func(sc model.Scrobble) bool {
				return sc.MediaFileID == prev.ID || sc.MediaFileID == next.ID
			}), func(sc model.Scrobble) string { return sc.MediaFileID })
			Expect(mine).To(ConsistOf(next.ID))

			entry, err := buffer.Next(ctx, "lastfm", "userid")
			Expect(err).ToNot(HaveOccurred())
			Expect(entry).ToNot(BeNil())
			Expect(entry.MediaFile.ID).To(Equal(next.ID))
		})

		It("recomputes the average rating after merging another user's annotation", func() {
			otherCtx := request.WithUser(ctx, model.User{ID: "2222"})
			other := newSQLStore(testDB()).MediaFile()
			Expect(mr.SetRating(ctx, 5, next.ID)).To(Succeed())
			Expect(other.SetRating(otherCtx, 3, prev.ID)).To(Succeed())

			Expect(mr.ReassignReferences(ctx, prev.ID, next.ID)).To(Succeed())

			got, err := mr.Get(ctx, next.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(got.AverageRating).To(Equal(4.0))
		})

		It("keeps the new id's own annotation and bookmark when both exist", func() {
			Expect(mr.SetRating(ctx, 5, prev.ID)).To(Succeed())
			Expect(mr.SetRating(ctx, 1, next.ID)).To(Succeed())
			Expect(mr.AddBookmark(ctx, prev.ID, "prev", 42)).To(Succeed())
			Expect(mr.AddBookmark(ctx, next.ID, "next", 7)).To(Succeed())

			Expect(mr.ReassignReferences(ctx, prev.ID, next.ID)).To(Succeed())

			got, err := mr.Get(ctx, next.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(got.Rating).To(Equal(1))
			bookmarks, err := mr.GetBookmarks(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(bookmarks).To(ContainElement(SatisfyAll(HaveField("Item.ID", next.ID), HaveField("Comment", "next"))))
		})
	})

	Describe("FindByPaths", func() {
		// Test fixtures for Unicode and case-sensitivity tests
		var testFiles []model.MediaFile

		BeforeEach(func() {
			testFiles = []model.MediaFile{
				{ID: "findpath-1", LibraryID: 1, Path: "artist/Album/track.mp3", Title: "Track"},
				{ID: "findpath-2", LibraryID: 1, Path: "artist/Album/UPPER.mp3", Title: "Upper"},
				// Fullwidth uppercase: ＡＣＲＯＳＳ (U+FF21 U+FF23 U+FF32 U+FF2F U+FF33 U+FF33)
				{ID: "findpath-3", LibraryID: 1, Path: "plex/02 - ＡＣＲＯＳＳ.flac", Title: "Fullwidth"},
				// French diacritic: è (U+00E8, can decompose to e + combining grave)
				{ID: "findpath-4", LibraryID: 1, Path: "artist/Michèle/song.mp3", Title: "French"},
				{ID: "findpath-5", LibraryID: 1, Path: "Bach: Goldberg Variations/01.mp3", Title: "Colon"},
				{ID: "findpath-6", LibraryID: 1, Path: "1999: A Different Life/01.mp3", Title: "Numeric colon"},
			}
			for _, mf := range testFiles {
				Expect(mr.Put(ctx, &mf)).To(Succeed())
			}
		})

		AfterEach(func() {
			for _, mf := range testFiles {
				_ = mr.Delete(ctx, mf.ID)
			}
		})

		It("treats a path whose prefix is not a library id as unqualified", func() {
			results, err := mr.FindByPaths(ctx, []string{"Bach: Goldberg Variations/01.mp3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(1))
			Expect(results[0].ID).To(Equal("findpath-5"))
		})

		It("finds a plain path whose colon prefix looks like a library id", func() {
			results, err := mr.FindByPaths(ctx, []string{"1999: A Different Life/01.mp3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(1))
			Expect(results[0].ID).To(Equal("findpath-6"))
		})

		It("splits only the first colon of a library-qualified path", func() {
			results, err := mr.FindByPaths(ctx, []string{"1:Bach: Goldberg Variations/01.mp3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(1))
			Expect(results[0].ID).To(Equal("findpath-5"))
		})

		It("finds files case-insensitively for ASCII characters (NOCASE)", func() {
			// SQLite's COLLATE NOCASE handles ASCII case-insensitivity
			results, err := mr.FindByPaths(ctx, []string{"1:ARTIST/ALBUM/TRACK.MP3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(1))
			Expect(results[0].ID).To(Equal("findpath-1"))
		})

		It("finds fullwidth characters only with exact case match (SQLite NOCASE limitation)", func() {
			// SQLite's NOCASE does NOT handle fullwidth uppercase/lowercase equivalence
			// The DB has fullwidth uppercase ＡＣＲＯＳＳ, searching with exact match should work
			results, err := mr.FindByPaths(ctx, []string{"1:plex/02 - ＡＣＲＯＳＳ.flac"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(1))
			Expect(results[0].ID).To(Equal("findpath-3"))

			// Searching with fullwidth lowercase ａｃｒｏｓｓ should NOT match
			// (this is the SQLite limitation that requires exact matching for non-ASCII)
			results, err = mr.FindByPaths(ctx, []string{"1:plex/02 - ａｃｒｏｓｓ.flac"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(BeEmpty())
		})

		It("returns empty slice for empty input", func() {
			results, err := mr.FindByPaths(ctx, []string{})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(BeEmpty())
		})

		It("handles library-qualified paths correctly", func() {
			// Library 1 should find the file
			results, err := mr.FindByPaths(ctx, []string{"1:artist/Album/track.mp3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(HaveLen(1))

			// Library 2 should NOT find it (file is in library 1)
			results, err = mr.FindByPaths(ctx, []string{"2:artist/Album/track.mp3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(results).To(BeEmpty())
		})

		DescribeTable("searches by the path index",
			func(paths ...string) {
				spy := &querySpy{DBTX: testDB()}
				_, err := newSQLStore(spy).MediaFile().FindByPaths(request.WithUser(ctx, adminUser), paths)
				Expect(err).ToNot(HaveOccurred())

				plan, err := queryPlan(testDB(), spy.last().query, spy.last().args...)
				Expect(err).ToNot(HaveOccurred())
				Expect(plan).To(HaveExactElements(ContainSubstring("SEARCH media_file USING INDEX media_file_path_nocase")))
			},
			Entry("plain path", "a.mp3"),
			Entry("library-qualified path", "1:a.mp3"),
			Entry("paths from several libraries", "1:a.mp3", "2:b.mp3"),
		)

		Context("when the user has restricted library access", func() {
			var otherLib model.Library
			var restrictedUser model.User

			BeforeEach(func() {
				adminCtx := request.WithUser(GinkgoT().Context(), adminUser)
				lr := newSQLStore(testDB()).Library()

				// A second library the restricted user has no access to
				otherLib = model.Library{ID: 0, Name: "Other Library", Path: "/other/lib"}
				Expect(lr.Put(adminCtx, &otherLib)).To(Succeed())

				// A track that lives only in the other library (created as admin)
				adminMr := newSQLStore(testDB()).MediaFile()
				Expect(adminMr.Put(adminCtx, &model.MediaFile{
					ID: "otherlib-track", LibraryID: otherLib.ID,
					Path: "hidden/test.mp3", Title: "Hidden",
				})).To(Succeed())

				// Non-admin user with access to library 1 ONLY
				restrictedUser = createUserWithLibraries("restricted-finder", []int{1})
				ur := newSQLStore(testDB()).User()
				Expect(ur.Put(adminCtx, &restrictedUser)).To(Succeed())
				Expect(ur.SetUserLibraries(adminCtx, restrictedUser.ID, []int{1})).To(Succeed())
			})

			AfterEach(func() {
				adminCtx := request.WithUser(GinkgoT().Context(), adminUser)
				_ = newSQLStore(testDB()).MediaFile().Delete(adminCtx, "otherlib-track")
				lr := newSQLStore(testDB()).Library().(*libraryRepository)
				_ = lr.delete(adminCtx, sqlb.Eq{"id": otherLib.ID})
				_ = newSQLStore(testDB()).User().Delete(adminCtx, restrictedUser.ID)
			})

			It("does not resolve paths in libraries the user cannot access", func() {
				userCtx := request.WithUser(ctx, restrictedUser)
				userMr := newSQLStore(testDB()).MediaFile()
				qualified := fmt.Sprintf("%d:hidden/test.mp3", otherLib.ID)
				results, err := userMr.FindByPaths(userCtx, []string{qualified})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty(), "a track outside the user's libraries must not be resolvable")
			})

			It("still resolves the path for an admin", func() {
				adminCtx := request.WithUser(ctx, adminUser)
				adminMr := newSQLStore(testDB()).MediaFile()
				qualified := fmt.Sprintf("%d:hidden/test.mp3", otherLib.ID)
				results, err := adminMr.FindByPaths(adminCtx, []string{qualified})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(1))
				Expect(results[0].ID).To(Equal("otherlib-track"))
			})

			It("resolves paths from multiple libraries in a single call", func() {
				adminCtx := request.WithUser(ctx, adminUser)
				adminMr := newSQLStore(testDB()).MediaFile()
				results, err := adminMr.FindByPaths(adminCtx, []string{
					"1:artist/Album/track.mp3",
					fmt.Sprintf("%d:hidden/test.mp3", otherLib.ID),
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(2))
				Expect([]string{results[0].ID, results[1].ID}).To(ConsistOf("findpath-1", "otherlib-track"))
			})

			It("keeps each path scoped to its own library when several are queried", func() {
				adminCtx := request.WithUser(ctx, adminUser)
				adminMr := newSQLStore(testDB()).MediaFile()
				// Each path exists, but under the other library's ID, so neither must match.
				results, err := adminMr.FindByPaths(adminCtx, []string{
					fmt.Sprintf("%d:artist/Album/track.mp3", otherLib.ID),
					"1:hidden/test.mp3",
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty())
			})
		})
	})

	Describe("FindRecentFilesByProperties", func() {
		var adminCtx context.Context
		var otherLib model.Library
		var missing model.MediaFile
		var since time.Time

		BeforeEach(func() {
			adminCtx, otherLib, _ = restrictedFixture("moved")
			since = time.Now().Add(-time.Hour)
			missing = model.MediaFile{
				LibraryID: 1, Title: "Moved Song", Album: "Moved Album", Size: 1234,
				Suffix: "flac", DiscNumber: 1, TrackNumber: 3,
			}
		})

		candidate := func(id string, change func(*model.MediaFile)) {
			mf := missing
			mf.ID, mf.LibraryID, mf.Path, mf.CreatedAt = id, otherLib.ID, id+".flac", since.Add(time.Minute)
			if change != nil {
				change(&mf)
			}
			Expect(mr.Put(adminCtx, &mf)).To(Succeed())
			DeferCleanup(func() { _ = mr.Delete(adminCtx, mf.ID) })
		}

		It("returns only recent, present, untagged copies from other libraries", func() {
			candidate("moved-match", nil)
			candidate("moved-same-lib", func(mf *model.MediaFile) { mf.LibraryID = 1 })
			candidate("moved-tagged", func(mf *model.MediaFile) { mf.MbzReleaseTrackID = "some-mbid" })
			candidate("moved-older", func(mf *model.MediaFile) { mf.CreatedAt = since.Add(-time.Minute) })
			candidate("moved-missing", func(mf *model.MediaFile) { mf.Missing = true })
			candidate("moved-other-title", func(mf *model.MediaFile) { mf.Title = "Another Song" })

			results, err := mr.FindRecentFilesByProperties(adminCtx, missing, since)
			Expect(err).ToNot(HaveOccurred())
			Expect(slice.Map(results, func(mf model.MediaFile) string { return mf.ID })).To(ConsistOf("moved-match"))
			Expect(results[0].LibraryPath).To(Equal(otherLib.Path))
		})

		It("searches by title even when stats make the MBZ track ID index look more selective", func() {
			conn := testDB()
			tx, err := conn.BeginTx(adminCtx, nil)
			Expect(err).ToNot(HaveOccurred())
			// The schema, and so the loaded stats, are shared by every connection to the in-memory DB
			DeferCleanup(func(ctx context.Context) {
				Expect(tx.Rollback()).To(Succeed())
				_, err := conn.ExecContext(ctx, "ANALYZE sqlite_schema")
				Expect(err).ToNot(HaveOccurred())
			})
			for _, stmt := range []string{
				"ANALYZE media_file_title",
				"DELETE FROM sqlite_stat1 WHERE tbl = 'media_file'",
				"INSERT INTO sqlite_stat1 VALUES ('media_file', 'media_file_title', '40000 2'), ('media_file', 'media_file_mbz_release_track_id', '40000 1'), ('media_file', 'media_file_created_at', '40000 1')",
				"ANALYZE sqlite_schema",
			} {
				_, err := tx.ExecContext(adminCtx, stmt)
				Expect(err).ToNot(HaveOccurred(), stmt)
			}

			query, args, err := recentFilesByPropertiesQuery(missing, since).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			plan, err := queryPlan(tx, string(query), args...)
			Expect(err).ToNot(HaveOccurred())
			Expect(plan).To(ContainElement(ContainSubstring("USING INDEX media_file_title")))
		})
	})

	Describe("dbMediaFile.String", func() {
		It("does not dereference a nil MediaFile", func() {
			Expect(fmt.Sprint(dbMediaFile{})).To(Equal("<nil>"))
			Expect(fmt.Sprint(&dbMediaFile{})).To(Equal("<nil>"))
		})
	})

	Describe("BPM and BitDepth nullable round-trip", func() {
		It("stores nil BPM and BitDepth as NULL and retrieves them as nil", func() {
			newID := id.NewRandom()
			mf := model.MediaFile{LibraryID: 1, ID: newID, Path: "test/bpm-nil.mp3"}
			Expect(mr.Put(ctx, &mf)).To(Succeed())

			retrieved, err := mr.Get(ctx, newID)
			Expect(err).ToNot(HaveOccurred())
			Expect(retrieved.BPM).To(BeNil())
			Expect(retrieved.BitDepth).To(BeNil())

			// Also verify via raw SQL that the columns are truly NULL (not 0)
			db := testDB()
			row, err := sqlb.Expr("SELECT bpm, bit_depth FROM media_file WHERE id=?", newID).One[struct {
				BPM      *int `db:"bpm"`
				BitDepth *int `db:"bit_depth"`
			}](ctx, db)
			Expect(err).ToNot(HaveOccurred())
			Expect(row.BPM).To(BeNil(), "bpm should be stored as NULL in the database")
			Expect(row.BitDepth).To(BeNil(), "bit_depth should be stored as NULL in the database")

			_ = mr.Delete(ctx, newID)
		})

	})

	// Exists must apply the same library filter as Get/GetAll/CountAll.
	Describe("Exists library visibility", func() {
		It("hides a track the user has no library access to", func() {
			restricted := model.User{ID: "restricted_mf_user", UserName: "rm", Name: "RM", Email: "rm@t.com"}
			rctx := request.WithUser(GinkgoT().Context(), restricted)

			Expect(mr.Exists(ctx, songAntenna.ID)).To(BeTrue(), "admin sees it")
			Expect(newSQLStore(testDB()).MediaFile().Exists(rctx, songAntenna.ID)).To(BeFalse())
		})
	})

	Describe("MatchesCriteria", func() {
		It("returns false when the track does not match", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Contains{"title": "Nickelback"}}}
			match, err := mr.MatchesCriteria(ctx, songDayInALife.ID, c)
			Expect(err).ToNot(HaveOccurred())
			Expect(match).To(BeFalse())
		})
		It("treats missing annotations as their COALESCE default", func() {
			// unrated track: rating coalesces to 0, so "rating < 4" matches
			c := criteria.Criteria{Expression: criteria.All{criteria.Lt{"rating": 4}}}
			match, err := mr.MatchesCriteria(ctx, songDayInALife.ID, c)
			Expect(err).ToNot(HaveOccurred())
			Expect(match).To(BeTrue())
		})
		It("returns an error for an invalid field", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"bogusfield": 1}}}
			_, err := mr.MatchesCriteria(ctx, songDayInALife.ID, c)
			Expect(err).To(HaveOccurred())
		})
	})
})
