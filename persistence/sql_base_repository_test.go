package persistence

import (
	"context"
	"errors"
	"slices"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/hasher"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("sqlRepository", func() {
	var r sqlRepository
	var ctx context.Context
	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "user-id"})
		r.tableName = "table"
	})

	Describe("modelCursor", func() {
		It("yields the models of the rows", func() {
			rows := func(yield func(dbAlbum, error) bool) {
				_ = yield(dbAlbum{Album: &model.Album{ID: "a1"}}, nil) && yield(dbAlbum{Album: &model.Album{ID: "a2"}}, nil)
			}
			Expect(collectCursor(modelCursor(rows), nil)).To(Equal([]model.Album{{ID: "a1"}, {ID: "a2"}}))
		})

		It("reports the query's error when the row has no model", func() {
			dbErr := errors.New("database is locked")
			rows := func(yield func(dbAlbum, error) bool) { yield(dbAlbum{}, dbErr) }
			var gotErr error
			for _, err := range modelCursor(rows) {
				gotErr = err
			}
			Expect(gotErr).To(MatchError(dbErr))
			Expect(gotErr).To(MatchError(ContainSubstring("unexpected nil model.Album")))
		})
	})

	DescribeTable("optimizePagination",
		func(sq sqlb.SelectBuilder, expected string) {
			conf.Update(func(c *conf.Options) { c.DevOffsetOptimize = 100 })
			sql, _, err := r.optimizePagination(sq).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo(expected))
		},
		Entry("keeps a query without an offset", sqlb.Select("name").From("table").Limit(10),
			"SELECT name FROM table LIMIT 10"),
		Entry("keeps an offset up to the threshold", sqlb.Select("name").From("table").Limit(10).Offset(100),
			"SELECT name FROM table LIMIT 10 OFFSET 100"),
		Entry("picks the rowids of the page after the threshold",
			sqlb.Select("name").From("table").Where(sqlb.Eq{"a": 1}).OrderBy("name").Limit(10).Offset(101),
			"SELECT name FROM table WHERE a = ? AND table.rowid in (SELECT _page_rowid FROM "+
				"(SELECT name, table.rowid as _page_rowid FROM table WHERE a = ? ORDER BY name LIMIT 10 OFFSET 101)) ORDER BY name"),
	)

	Describe("pages around DevOffsetOptimize", func() {
		var ds *SQLStore
		BeforeEach(func() {
			ctx = request.WithUser(GinkgoT().Context(), adminUser)
			ds = newSQLStore(testDB())
		})

		DescribeTable("have the same songs as a plain offset",
			func(sort string) {
				ids := func(mfs model.MediaFiles) []string {
					return slice.Map(mfs, func(mf model.MediaFile) string { return mf.ID })
				}
				for _, order := range []string{"asc", "desc"} {
					all, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Sort: sort, Order: order})
					Expect(err).ToNot(HaveOccurred())
					Expect(len(all)).To(BeNumerically(">", 6))

					conf.Update(func(c *conf.Options) { c.DevOffsetOptimize = 2 })
					for expected := range slices.Chunk(ids(all)[3:], 3) {
						offset := slices.Index(ids(all), expected[0])
						page, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Sort: sort, Order: order, Max: 3, Offset: offset})
						Expect(err).ToNot(HaveOccurred())
						Expect(ids(page)).To(ConsistOf(expected), "%s, offset %d", order, offset)
					}
				}
			},
			Entry("by id, which library also has", "id"),
			Entry("by path, which library also has", "path"),
			Entry("by updatedAt, which library also has", "updatedAt"),
			Entry("by comment, which bookmark also has", "comment"),
			Entry("by rating, which has many ties", "rating"),
			Entry("by playCount, which has many ties", "playCount"),
		)

		DescribeTable("return all the remaining songs without a limit",
			func(threshold int) {
				conf.Update(func(c *conf.Options) { c.DevOffsetOptimize = threshold })
				all, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Sort: "id"})
				Expect(err).ToNot(HaveOccurred())
				rest, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Sort: "id", Offset: 3})
				Expect(err).ToNot(HaveOccurred())
				Expect(rest).To(HaveLen(len(all) - 3))
				Expect(rest[0].ID).To(Equal(all[3].ID))
			},
			Entry("up to the threshold", 3),
			Entry("after the threshold", 2),
		)

		It("works for a legacy search of albums, which sorts by a column that library also has", func() {
			conf.Update(func(c *conf.Options) {
				c.Search.Backend = "legacy"
				c.DevOffsetOptimize = 0
			})
			all, err := ds.Album().Search(ctx, "abbey", model.QueryOptions{Max: 10})
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(HaveLen(2))

			second, err := ds.Album().Search(ctx, "abbey", model.QueryOptions{Max: 1, Offset: 1})
			Expect(err).ToNot(HaveOccurred())
			Expect(second).To(HaveLen(1))
			Expect(second[0].ID).To(Equal(all[1].ID))
		})
	})

	Describe("applyOptions", func() {
		var sq sqlb.SelectBuilder
		BeforeEach(func() {
			sq = sqlb.Select("*").From("test")
			r.sortMappings = map[string]sqlb.SQL{
				"name": "title",
			}
		})
		It("does not add any clauses when options is empty", func() {
			sq = r.applyOptions(ctx, sq, model.QueryOptions{})
			sql, _, _ := sq.ToSQL()
			Expect(sql).To(BeEquivalentTo("SELECT * FROM test"))
		})
		It("adds all option clauses", func() {
			sq = r.applyOptions(ctx, sq, model.QueryOptions{
				Sort:   "name",
				Order:  "desc",
				Max:    1,
				Offset: 2,
			})
			sql, _, _ := sq.ToSQL()
			Expect(sql).To(BeEquivalentTo("SELECT * FROM test ORDER BY title desc LIMIT 1 OFFSET 2"))
		})

		It("applies a per-key SortOrder after mappings expand", func() {
			r.sortMappings["max_year"] = "coalesce(nullif(original_date,''), cast(max_year as text)), release_date"
			sq = r.applyOptions(ctx, sq, model.QueryOptions{
				Sort:       "duration, name, max_year, play_count",
				Order:      "desc",
				SortOrders: []string{"desc", "asc", "desc"},
			})
			sql, _, _ := sq.ToSQL()
			Expect(sql).To(BeEquivalentTo("SELECT * FROM test ORDER BY duration desc, title asc, " +
				"coalesce(nullif(original_date,''), cast(max_year as text)) desc, release_date desc, play_count desc"))
		})

		It("maps each key only once in multi-key sorts", func() {
			r.sortMappings["max_year"] = "coalesce(nullif(original_date,''), cast(max_year as text)), release_date"
			r.sortMappings["release_date"] = "coalesce(nullif(release_date,''), nullif(date,''))"
			sq = r.applyOptions(ctx, sq, model.QueryOptions{Sort: "max_year", SortOrders: []string{"asc"}})
			sql, _, _ := sq.ToSQL()
			Expect(sql).To(BeEquivalentTo("SELECT * FROM test ORDER BY " +
				"coalesce(nullif(original_date,''), cast(max_year as text)) asc, release_date asc"))
		})
	})

	Describe("sanitizeSort", func() {
		BeforeEach(func() {
			r = newRepository[struct {
				Field string `db:"field"`
			}](nil, "table", tableConfig{
				sorts: map[string]sqlb.SQL{"sort1": "mappedSort1"},
			})
		})

		When("sanitizing sort", func() {
			It("returns empty if the sort key is not found in the model nor in the mappings", func() {
				sort, _ := r.sanitizeSort(ctx, "unknown", "")
				Expect(sort).To(BeEmpty())
			})

			// Validation only: buildSortOrder resolves the mapping, so mapping here too would hand
			// sortMapping its own output and re-map values whose parts are themselves keys.
			It("accepts a known sort key without resolving it", func() {
				sort, _ := r.sanitizeSort(ctx, "sort1", "")
				Expect(sort).To(Equal("sort1"))
			})

			It("is case insensitive", func() {
				sort, _ := r.sanitizeSort(ctx, "Sort1", "")
				Expect(sort).To(Equal("sort1"))
			})

			It("still resolves the mapping by the time the SQL is built", func() {
				Expect(r.buildSortOrder("sort1", "asc")).To(BeEquivalentTo("mappedSort1 asc"))
			})

			// A mapping whose parts are themselves keys (media_file rated_at = "rating, rated_at")
			// must survive the round trip through sanitizeSort and buildSortOrder unduplicated.
			It("does not re-map a value whose parts are also keys", func() {
				r.sortMappings = map[string]sqlb.SQL{"rating": "rating", "rated_at": "rating, rated_at"}
				sort, _ := r.sanitizeSort(ctx, "rated_at", "")
				Expect(r.buildSortOrder(sort, "asc")).To(BeEquivalentTo("rating asc, rated_at asc"))
			})

			It("returns the field if it is a valid field", func() {
				sort, _ := r.sanitizeSort(ctx, "field", "")
				Expect(sort).To(Equal("field"))
			})

			It("is case insensitive for fields", func() {
				sort, _ := r.sanitizeSort(ctx, "FIELD", "")
				Expect(sort).To(Equal("field"))
			})
		})
		When("sanitizing order", func() {
			It("returns 'asc' if order is empty", func() {
				_, order := r.sanitizeSort(ctx, "", "")
				Expect(order).To(Equal(""))
			})

			It("returns 'asc' if order is 'asc'", func() {
				_, order := r.sanitizeSort(ctx, "", "ASC")
				Expect(order).To(Equal("asc"))
			})

			It("returns 'desc' if order is 'desc'", func() {
				_, order := r.sanitizeSort(ctx, "", "desc")
				Expect(order).To(Equal("desc"))
			})

			It("returns 'asc' if order is unknown", func() {
				_, order := r.sanitizeSort(ctx, "", "something")
				Expect(order).To(Equal("asc"))
			})
		})
	})

	Describe("sortMapping", func() {
		BeforeEach(func() {
			r.sortMappings = map[string]sqlb.SQL{
				"name":           "order_album_name, order_album_artist_name",
				"recently_added": "album.created_at, album.id",
			}
		})
		It("maps a single key", func() {
			Expect(r.sortMapping("recently_added")).To(BeEquivalentTo("album.created_at, album.id"))
		})
		It("maps every part of a comma list when all of them are known keys", func() {
			Expect(r.sortMapping("recently_added, name")).
				To(BeEquivalentTo("album.created_at, album.id, order_album_name, order_album_artist_name"))
		})
		It("resolves the known parts of a mixed list and leaves the rest as columns", func() {
			Expect(r.sortMapping("recently_added, play_count")).
				To(BeEquivalentTo("album.created_at, album.id, play_count"))
		})
		// Jellyfin's MusicAlbum SortBy=Runtime,SortName arrives as "duration, name"; duration is a
		// plain album column while name is mapped, and the mapping must survive the mix.
		It("keeps a mapping when an earlier part is a plain column", func() {
			Expect(r.sortMapping("duration, name")).
				To(BeEquivalentTo("duration, order_album_name, order_album_artist_name"))
		})
		It("leaves a raw column list with directions untouched", func() {
			Expect(r.sortMapping("starred desc, rating desc")).To(BeEquivalentTo("starred desc, rating desc"))
		})
		It("treats a key with a direction as a column", func() {
			Expect(r.sortMapping("name desc, title")).To(BeEquivalentTo("name desc, title"))
		})
		It("drops parts that are neither a mapping nor a column", func() {
			Expect(r.sortMapping("coalesce(name, ''), title")).To(BeEquivalentTo("title"))
			Expect(r.sortMapping("title; drop table album")).To(BeEquivalentTo(""))
		})
		It("keeps a mapping whose value nests commas inside parentheses", func() {
			r.sortMappings["max_year"] = "coalesce(nullif(original_date,''), cast(max_year as text)), release_date"
			Expect(r.sortMapping("max_year, name")).To(BeEquivalentTo(
				"coalesce(nullif(original_date,''), cast(max_year as text)), release_date, " +
					"order_album_name, order_album_artist_name"))
		})
	})

	Describe("buildSortOrder", func() {
		BeforeEach(func() {
			r.sortMappings = map[string]sqlb.SQL{}
		})

		Context("single field", func() {
			It("sorts by specified field", func() {
				sql := r.buildSortOrder("name", "desc")
				Expect(sql).To(BeEquivalentTo("name desc"))
			})
			It("defaults to 'asc'", func() {
				sql := r.buildSortOrder("name", "")
				Expect(sql).To(BeEquivalentTo("name asc"))
			})
			It("inverts pre-defined order", func() {
				sql := r.buildSortOrder("name desc", "desc")
				Expect(sql).To(BeEquivalentTo("name asc"))
			})
			It("forces snake case for field names", func() {
				sql := r.buildSortOrder("AlbumArtist", "asc")
				Expect(sql).To(BeEquivalentTo("album_artist asc"))
			})
		})
		Context("multiple fields", func() {
			It("handles multiple fields", func() {
				sql := r.buildSortOrder("name  desc,age asc,  status desc ", "asc")
				Expect(sql).To(BeEquivalentTo("name desc, age asc, status desc"))
			})
			It("inverts multiple fields", func() {
				sql := r.buildSortOrder("name desc, age, status asc", "desc")
				Expect(sql).To(BeEquivalentTo("name asc, age desc, status desc"))
			})
			It("handles spaces in mapped field", func() {
				r.sortMappings = map[string]sqlb.SQL{
					"has_lyrics": "(lyrics != '[]'), updated_at",
				}
				sql := r.buildSortOrder("has_lyrics", "desc")
				Expect(sql).To(BeEquivalentTo("(lyrics != '[]') desc, updated_at desc"))
			})

		})
		Context("function fields", func() {
			BeforeEach(func() {
				r.sortMappings = map[string]sqlb.SQL{
					"sub":      "substr(id, 7)",
					"released": "coalesce(nullif(release_date, ''), nullif(original_date, ''))",
				}
			})
			It("handles functions with multiple params", func() {
				sql := r.buildSortOrder("sub", "asc")
				Expect(sql).To(BeEquivalentTo("substr(id, 7) asc"))
			})
			It("handles functions with multiple params mixed with multiple fields", func() {
				sql := r.buildSortOrder("name desc, sub, status asc", "desc")
				Expect(sql).To(BeEquivalentTo("name asc, substr(id, 7) desc, status desc"))
			})
			It("handles nested functions", func() {
				sql := r.buildSortOrder("name desc, released, status asc", "desc")
				Expect(sql).To(BeEquivalentTo("name asc, coalesce(nullif(release_date, ''), nullif(original_date, '')) desc, status desc"))
			})
			It("drops an expression that is not a mapping", func() {
				sql := r.buildSortOrder("name, substr(id, 7), id) or 1=1 --", "asc")
				Expect(sql).To(BeEquivalentTo("name asc"))
			})
		})
	})

	Describe("resetSeededRandom", func() {
		var id string
		BeforeEach(func() {
			id = r.seedKey(ctx)
			hasher.SetSeed(id, "")
		})
		It("does not reset seed if sort is not random", func() {
			var options []model.QueryOptions
			r.resetSeededRandom(ctx, options)
			Expect(hasher.CurrentSeed(id)).To(BeEmpty())
		})
		It("resets seed if sort is random", func() {
			options := []model.QueryOptions{{Sort: "random"}}
			r.resetSeededRandom(ctx, options)
			Expect(hasher.CurrentSeed(id)).NotTo(BeEmpty())
		})
		It("resets seed if sort is random and seed is provided", func() {
			options := []model.QueryOptions{{Sort: "random", Seed: "seed"}}
			r.resetSeededRandom(ctx, options)
			Expect(hasher.CurrentSeed(id)).To(Equal("seed"))
		})
		It("records the seed it picked, so queries that reuse the options don't reseed", func() {
			options := []model.QueryOptions{{Sort: "random"}}
			r.resetSeededRandom(ctx, options)
			Expect(options[0].Seed).ToNot(BeEmpty())
			Expect(options[0].Seed).To(Equal(hasher.CurrentSeed(id)))
		})
		It("keeps seed when paginating", func() {
			options := []model.QueryOptions{{Sort: "random", Seed: "seed", Offset: 0}}
			r.resetSeededRandom(ctx, options)
			Expect(hasher.CurrentSeed(id)).To(Equal("seed"))

			options = []model.QueryOptions{{Sort: "random", Offset: 1}}
			r.resetSeededRandom(ctx, options)
			Expect(hasher.CurrentSeed(id)).To(Equal("seed"))
		})
	})

	Describe("applyLibraryFilter", func() {
		var sq sqlb.SelectBuilder
		var savedDB = r.db

		BeforeEach(func() {
			sq = sqlb.Select("*").From("test_table")
			// Add library 2 so a user granted only library 1 is a genuine strict subset.
			savedDB = r.db
			r.db = testDB()
			_, err := sqlb.Expr("INSERT OR IGNORE INTO library (id, name, path) VALUES (2, 'Lib 2', '/lib2')").Exec(ctx, r.db)
			Expect(err).ToNot(HaveOccurred())
		})

		AfterEach(func() {
			_, err := sqlb.Expr("DELETE FROM library WHERE id = 2").Exec(ctx, r.db)
			Expect(err).ToNot(HaveOccurred())
			r.db = savedDB
		})

		Context("Admin User", func() {
			BeforeEach(func() {
				ctx = request.WithUser(ctx, model.User{ID: "admin", IsAdmin: true})
			})

			It("should not apply library filter for admin users", func() {
				result := r.applyLibraryFilter(ctx, sq)
				sql, _, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo("SELECT * FROM test_table"))
			})
		})

		Context("Regular User with a subset of libraries", func() {
			BeforeEach(func() {
				// Strict subset: granted lib 1, DB has libs 1 and 2, so the filter must apply.
				ctx = request.WithUser(ctx, model.User{
					ID: "user123", IsAdmin: false, Libraries: model.Libraries{{ID: 1}},
				})
			})

			It("should apply library filter for regular users", func() {
				result := r.applyLibraryFilter(ctx, sq)
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("IN (SELECT ul.library_id FROM user_library ul WHERE ul.user_id = ?)"))
				Expect(args).To(ContainElement("user123"))
			})

			It("should use custom table name when provided", func() {
				result := r.applyLibraryFilter(ctx, sq, "custom_table")
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("custom_table.library_id IN"))
				Expect(args).To(ContainElement("user123"))
			})
		})

		Context("Regular User with no libraries", func() {
			BeforeEach(func() {
				ctx = request.WithUser(ctx, model.User{ID: "empty", IsAdmin: false})
			})

			It("should apply the library filter (never skip on empty)", func() {
				result := r.applyLibraryFilter(ctx, sq)
				sql, _, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("IN (SELECT ul.library_id FROM user_library ul WHERE ul.user_id = ?)"))
			})
		})

		Context("Regular User who can see all libraries", func() {
			BeforeEach(func() {
				// Grant every library that currently exists in the (shared) DB, so the filter
				// would exclude nothing. Querying the real IDs keeps this correct even if other
				// specs left extra libraries behind, which happens under Ginkgo's randomized order.
				ids, err := sqlb.Expr("SELECT id FROM library ORDER BY id").Column[int](ctx, r.db)
				Expect(err).ToNot(HaveOccurred())
				libs := make(model.Libraries, 0, len(ids))
				for _, id := range ids {
					libs = append(libs, model.Library{ID: id})
				}
				ctx = request.WithUser(ctx, model.User{
					ID: "alllibs", IsAdmin: false, Libraries: libs,
				})
			})

			It("should not apply the library filter (subquery would filter nothing)", func() {
				result := r.applyLibraryFilter(ctx, sq)
				sql, _, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo("SELECT * FROM test_table"))
			})

			It("should not apply the filter even with a custom table name", func() {
				result := r.applyLibraryFilter(ctx, sq, "custom_table")
				sql, _, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo("SELECT * FROM test_table"))
			})
		})

		Context("Headless Process (No User Context)", func() {
			BeforeEach(func() {
				ctx = GinkgoT().Context() // No user context
			})

			It("should not apply library filter for headless processes", func() {
				result := r.applyLibraryFilter(ctx, sq)
				sql, _, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo("SELECT * FROM test_table"))
			})

			It("should not apply library filter even with custom table name", func() {
				result := r.applyLibraryFilter(ctx, sq, "custom_table")
				sql, _, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo("SELECT * FROM test_table"))
			})
		})
	})
})
