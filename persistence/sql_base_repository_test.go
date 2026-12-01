package persistence

import (
	"context"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/hasher"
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

	Describe("ownedRow", func() {
		DescribeTable("matches the row, limited to what the logged-in user may write",
			func(user model.User, access writeAccess, expectedSQL string, expectedArgs ...any) {
				userCtx := request.WithUser(GinkgoT().Context(), user)
				sql, args, err := r.ownedRow(userCtx, "row-1", access).ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo(expectedSQL))
				Expect(args).To(Equal(expectedArgs))
			},
			Entry("admin, ownerOrAdmin: any row", model.User{ID: "admin", IsAdmin: true}, ownerOrAdmin,
				"(id = ?)", "row-1"),
			Entry("regular, ownerOrAdmin: own rows", model.User{ID: "user"}, ownerOrAdmin,
				"(id = ? AND user_id = ?)", "row-1", "user"),
			Entry("admin, ownerOnly: own rows", model.User{ID: "admin", IsAdmin: true}, ownerOnly,
				"(id = ? AND user_id = ?)", "row-1", "admin"),
			Entry("regular, ownerOnly: own rows", model.User{ID: "user"}, ownerOnly,
				"(id = ? AND user_id = ?)", "row-1", "user"),
		)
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

	Describe("toSQL", func() {
		It("returns error for invalid SQL", func() {
			sq := sqlb.Select("*").From("test").Where(sqlb.Lt{"id": nil})
			_, _, err := r.toSQL(sq)
			Expect(err).To(HaveOccurred())
		})

		It("returns the same query when there are no placeholders", func() {
			sq := sqlb.Select("*").From("test")
			query, params, err := r.toSQL(sq)
			Expect(err).NotTo(HaveOccurred())
			Expect(query).To(BeEquivalentTo("SELECT * FROM test"))
			Expect(params).To(BeEmpty())
		})

		It("replaces one placeholder correctly", func() {
			sq := sqlb.Select("*").From("test").Where(sqlb.Eq{"id": 1})
			query, params, err := r.toSQL(sq)
			Expect(err).NotTo(HaveOccurred())
			Expect(query).To(BeEquivalentTo("SELECT * FROM test WHERE id = {:p0}"))
			Expect(params).To(HaveKeyWithValue("p0", 1))
		})

		It("replaces multiple placeholders correctly", func() {
			sq := sqlb.Select("*").From("test").Where(sqlb.Eq{"id": 1, "name": "test"})
			query, params, err := r.toSQL(sq)
			Expect(err).NotTo(HaveOccurred())
			Expect(query).To(BeEquivalentTo("SELECT * FROM test WHERE id = {:p0} AND name = {:p1}"))
			Expect(params).To(HaveKeyWithValue("p0", 1))
			Expect(params).To(HaveKeyWithValue("p1", "test"))
		})
	})

	Describe("sanitizeSort", func() {
		BeforeEach(func() {
			r.registerModel(&struct {
				Field string `structs:"field"`
			}{}, nil)
			r.sortMappings = map[string]sqlb.SQL{
				"sort1": "mappedSort1",
			}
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
			r.db = GetDBXBuilder()
			_, err := r.db.NewQuery("INSERT OR IGNORE INTO library (id, name, path) VALUES (2, 'Lib 2', '/lib2')").Execute()
			Expect(err).ToNot(HaveOccurred())
		})

		AfterEach(func() {
			_, err := r.db.NewQuery("DELETE FROM library WHERE id = 2").Execute()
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
				var ids []int
				err := r.db.NewQuery("SELECT id FROM library ORDER BY id").Column(&ids)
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
