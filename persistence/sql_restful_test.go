package persistence

import (
	"context"
	"strings"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("sqlRestful", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	Describe("parseRestFilters", func() {
		var r sqlRepository
		var options rest.QueryOptions

		BeforeEach(func() {
			r = newRepository[struct{ ID, Name string }](nil, "test", tableConfig{})
		})

		It("returns nil if filters is empty", func() {
			options.Filters = nil
			Expect(r.parseRestFilters(ctx, options)).To(BeNil())
		})

		It(`returns nil if tries a filter with legacySearchExpr("'")`, func() {
			conf.Update(func(c *conf.Options) { c.Search.Backend = "legacy" })
			r.filterMappings = map[string]filterFunc{
				"name": fullTextFilter("table"),
			}
			options.Filters = map[string]any{"name": "'"}
			Expect(r.parseRestFilters(ctx, options)).To(BeEmpty())
		})

		It("does not add nill filters", func() {
			r.filterMappings = map[string]filterFunc{
				"name": func(sqlb.SQL, any) sqlb.Sqlizer {
					return nil
				},
			}
			options.Filters = map[string]any{"name": "joe"}
			Expect(r.parseRestFilters(ctx, options)).To(BeEmpty())
		})

		It("returns a '=' condition for 'id' filter", func() {
			options.Filters = map[string]any{"id": "123"}
			Expect(r.parseRestFilters(ctx, options)).To(Equal(sqlb.And{sqlb.Eq{"test.id": "123"}}))
		})

		It("returns a 'in' condition for multiples 'id' filters", func() {
			options.Filters = map[string]any{"id": []string{"123", "456"}}
			Expect(r.parseRestFilters(ctx, options)).To(Equal(sqlb.And{sqlb.Eq{"test.id": []string{"123", "456"}}}))
		})

		It("returns a 'like' condition for other filters", func() {
			options.Filters = map[string]any{"name": "joe"}
			Expect(r.parseRestFilters(ctx, options)).To(Equal(sqlb.And{sqlb.Like{"test.name": "joe%"}}))
		})

		It("uses the custom filter", func() {
			r.filterMappings = map[string]filterFunc{
				"test": func(field sqlb.SQL, value any) sqlb.Sqlizer {
					return sqlb.Gt{field: value}
				},
			}
			options.Filters = map[string]any{"test": 100}
			Expect(r.parseRestFilters(ctx, options)).To(Equal(sqlb.And{sqlb.Gt{"test": 100}}))
		})

		It("accepts annotation columns only in tables whose model has annotations", func() {
			options.Filters = map[string]any{"play_date": "2026"}
			Expect(r.parseRestFilters(ctx, options)).To(BeEmpty())

			byPlayDate := Equal(sqlb.And{sqlb.Like{"play_date": "2026%"}})
			album := newRepository[model.Album](nil, "album", tableConfig{})
			Expect(album.parseRestFilters(ctx, options)).To(byPlayDate)
			track := newRepository[model.PlaylistTrack](nil, "playlist_tracks", tableConfig{})
			Expect(track.parseRestFilters(ctx, options)).To(byPlayDate, "annotations of its embedded song")
		})

		It("uses the filter of a configured tag whose name is not an identifier", func() {
			r.filterMappings = map[string]filterFunc{"custom-tag": tagIDFilter("custom-tag")}
			options.Filters = map[string]any{"custom-tag": "tag-1"}
			sql, args, err := r.parseRestFilters(ctx, options).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(ContainSubstring("json_tree(tags, '$.custom-tag')"))
			Expect(args).To(ContainElement("tag-1"))
		})
	})

	DescribeTable("filters for text accept any value a client can send",
		func(filter filterFunc, value any, expectedSQL string, expectedArgs ...any) {
			conf.Update(func(c *conf.Options) { c.Search.Backend = "legacy" })
			r := sqlRepository{filterMappings: map[string]filterFunc{"field": filter}}
			options := rest.QueryOptions{Filters: map[string]any{"field": value}}

			sql, args, err := r.parseRestFilters(ctx, options).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo(expectedSQL))
			Expect(args).To(HaveExactElements(expectedArgs...))
		},
		Entry("boolean: text", booleanFilter, "True", "(field = ?)", true),
		Entry("boolean: JSON true", booleanFilter, true, "(field = ?)", true),
		Entry("boolean: JSON false", booleanFilter, false, "(field = ?)", false),
		Entry("boolean: repeated parameter", booleanFilter, []string{"true", "false"}, "((field = ? OR field = ?))", true, false),
		Entry("boolean: JSON list", booleanFilter, []any{true, "false"}, "((field = ? OR field = ?))", true, false),
		Entry("boolean: JSON null", booleanFilter, nil, "(1=1)"),
		Entry("boolean: empty JSON list", booleanFilter, []any{}, "(1=1)"),
		Entry("full text: repeated parameter", fullTextFilter("t"), []string{"abba", "queen"},
			"(((t.full_text LIKE ?) OR (t.full_text LIKE ?)))", "% abba%", "% queen%"),
		Entry("full text: skips a value with nothing to search", fullTextFilter("t"), []string{"'", "queen"},
			"((t.full_text LIKE ?))", "% queen%"),
		Entry("playlist q: repeated parameter", playlistFilter, []string{"a", "b"},
			"((((playlist.name LIKE ?) OR (playlist.comment LIKE ?)) OR ((playlist.name LIKE ?) OR (playlist.comment LIKE ?))))",
			"%a%", "%a%", "%b%", "%b%"),
	)

	Describe("fullTextFilter function", func() {
		var filter filterFunc
		var tableName sqlb.SQL
		var mbidFields []sqlb.SQL

		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.Search.Backend = "legacy" })
			tableName = "test_table"
			mbidFields = []sqlb.SQL{"mbid", "artist_mbid"}
			filter = fullTextFilter(tableName, mbidFields...)
		})

		Context("when value is a valid UUID", func() {
			It("returns only the mbid filter (precedence over full text)", func() {
				uuid := "550e8400-e29b-41d4-a716-446655440000"
				result := filter("search", uuid)

				expected := sqlb.Or{
					sqlb.Eq{"test_table.mbid": uuid},
					sqlb.Eq{"test_table.artist_mbid": uuid},
				}
				Expect(result).To(Equal(expected))
			})

			It("falls back to full text when no mbid fields are provided", func() {
				noMbidFilter := fullTextFilter(tableName)
				uuid := "550e8400-e29b-41d4-a716-446655440000"
				result := noMbidFilter("search", uuid)

				// mbidExpr with no fields returns nil, so cmp.Or falls back to search strategy
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(ContainElement("% 550e8400-e29b-41d4-a716-446655440000%"))
			})
		})

		Context("when value is not a valid UUID", func() {
			It("returns full text search condition only", func() {
				result := filter("search", "beatles")

				// mbidExpr returns nil for non-UUIDs, so search strategy result is returned directly
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(ContainElement("% beatles%"))
			})

			It("handles multi-word search terms", func() {
				result := filter("search", "the beatles abbey road")

				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				// All words should be present as LIKE conditions
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(HaveLen(4))
				Expect(args).To(ContainElement("% the%"))
				Expect(args).To(ContainElement("% beatles%"))
				Expect(args).To(ContainElement("% abbey%"))
				Expect(args).To(ContainElement("% road%"))
			})
		})

		Context("when SearchFullString config changes behavior", func() {
			It("uses different separator with SearchFullString=false", func() {
				conf.Update(func(c *conf.Options) { c.Search.FullString = false })
				result := filter("search", "test query")

				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(HaveLen(2))
				Expect(args).To(ContainElement("% test%"))
				Expect(args).To(ContainElement("% query%"))
			})

			It("uses no separator with SearchFullString=true", func() {
				conf.Update(func(c *conf.Options) { c.Search.FullString = true })
				result := filter("search", "test query")

				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(HaveLen(2))
				Expect(args).To(ContainElement("%test%"))
				Expect(args).To(ContainElement("%query%"))
			})
		})

		Context("single-character queries (regression: must not be rejected)", func() {
			It("returns valid filter for single-char query with legacy backend", func() {
				conf.Update(func(c *conf.Options) { c.Search.Backend = "legacy" })
				result := filter("search", "a")
				Expect(result).ToNot(BeNil(), "single-char REST filter must not be dropped")
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("LIKE"))
				Expect(args).ToNot(BeEmpty())
			})

			It("returns valid filter for single-char query with FTS backend", func() {
				conf.Update(func(c *conf.Options) {
					c.Search.Backend = "fts"
					c.Search.FullString = false
				})
				ftsFilter := fullTextFilter(tableName, mbidFields...)
				result := ftsFilter("search", "a")
				Expect(result).ToNot(BeNil(), "single-char REST filter must not be dropped")
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("MATCH"))
				Expect(args).ToNot(BeEmpty())
			})
		})

		Context("edge cases", func() {
			It("returns nil for empty string", func() {
				result := filter("search", "")
				Expect(result).To(BeNil())
			})

			It("returns nil for string with only whitespace", func() {
				result := filter("search", "   ")
				Expect(result).To(BeNil())
			})

			It("handles special characters that are sanitized", func() {
				result := filter("search", "don't")

				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(ContainElement("% dont%"))
			})

			It("returns nil for single quote (SQL injection protection)", func() {
				result := filter("search", "'")
				Expect(result).To(BeNil())
			})

			It("handles mixed case UUIDs", func() {
				uuid := "550E8400-E29B-41D4-A716-446655440000"
				result := filter("search", uuid)

				// Should return only mbid filter (uppercase UUID should work)
				expected := sqlb.Or{
					sqlb.Eq{"test_table.mbid": strings.ToLower(uuid)},
					sqlb.Eq{"test_table.artist_mbid": strings.ToLower(uuid)},
				}
				Expect(result).To(Equal(expected))
			})

			It("handles invalid UUID format gracefully", func() {
				result := filter("search", "550e8400-invalid-uuid")

				// Should return full text filter since UUID is invalid
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(ContainElement("% 550e8400-invalid-uuid%"))
			})

			It("handles empty mbid fields array", func() {
				emptyMbidFilter := fullTextFilter(tableName, []sqlb.SQL{}...)
				result := emptyMbidFilter("search", "test")

				// mbidExpr with empty fields returns nil, so search strategy result is returned directly
				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(ContainElement("% test%"))
			})

			It("converts value to lowercase before processing", func() {
				result := filter("search", "TEST")

				sql, args, err := result.ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(ContainSubstring("test_table.full_text LIKE"))
				Expect(args).To(ContainElement("% test%"))
			})
		})
	})

	DescribeTable("restValues",
		func(value any, expected ...string) {
			Expect(restValues(value)).To(HaveExactElements(expected))
		},
		Entry("one value in the URL", "a", "a"),
		Entry("a repeated parameter", []string{"a", "b"}, "a", "b"),
		Entry("a JSON list", []any{"a", "b"}, "a", "b"),
		Entry("a JSON number", float64(5), "5"),
		Entry("a JSON null", nil),
	)

	Describe("filtering by a column that a joined table also has", func() {
		BeforeEach(func() {
			ctx = request.WithUser(ctx, adminUser)
		})

		It("finds the playlist by its name, not its owner's", func() {
			playlists, err := newSQLStore(testDB()).Playlist().(*playlistRepository).
				ReadAll(ctx, rest.QueryOptions{Filters: map[string]any{"name": "Best"}})
			Expect(err).ToNot(HaveOccurred())
			Expect(playlists).To(HaveExactElements(HaveField("Name", "Best")))
		})

		It("accepts every column of the model", func() {
			db := testDB()
			filterByEachColumn(ctx, newSQLStore(db).Album().(*albumRepository))
			filterByEachColumn(ctx, newSQLStore(db).Artist().(*artistRepository))
			filterByEachColumn(ctx, newSQLStore(db).MediaFile().(*mediaFileRepository))
			filterByEachColumn(ctx, newSQLStore(db).Player().(*playerRepository))
			filterByEachColumn(ctx, newSQLStore(db).Playlist().(*playlistRepository))
			filterByEachColumn(ctx, newSQLStore(db).Playlist().Tracks(ctx, plsBest.ID, false))
			filterByEachColumn(ctx, newSQLStore(db).Share().(*shareRepository))
			filterByEachColumn(ctx, newSQLStore(db).Tag().(*tagRepository))
			filterByEachColumn(ctx, newSQLStore(db).User().(*userRepository))
		})
	})
})

func filterByEachColumn[T any](ctx context.Context, repo rest.Repository[T]) {
	GinkgoHelper()
	for _, col := range sqlb.ColumnsOf[T]() {
		options := rest.QueryOptions{Filters: map[string]any{string(col): "1"}}
		_, err := repo.ReadAll(ctx, options)
		Expect(err).ToNot(HaveOccurred(), "ReadAll of %T by %s", repo, col)
		_, err = repo.Count(ctx, options)
		Expect(err).ToNot(HaveOccurred(), "Count of %T by %s", repo, col)
	}
}
