package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Test helper functions to reduce duplication
func createTestArtistWithMBID(id, name, mbid string) model.Artist {
	return model.Artist{
		ID:          id,
		Name:        name,
		MbzArtistID: mbid,
	}
}

func createUserWithLibraries(userID string, libraryIDs []int) model.User {
	user := model.User{
		ID:       userID,
		UserName: userID,
		Name:     userID,
		Email:    userID + "@test.com",
		IsAdmin:  false,
	}

	if len(libraryIDs) > 0 {
		user.Libraries = make(model.Libraries, len(libraryIDs))
		for i, libID := range libraryIDs {
			user.Libraries[i] = model.Library{ID: libID, Name: "Test Library", Path: "/test"}
		}
	}

	return user
}

var _ = Describe("ArtistRepository", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	Context("Core Functionality", func() {
		Describe("GetIndexKey", func() {
			// Note: OrderArtistName should never be empty, so we don't need to test for that
			r := artistRepository{indexGroups: utils.ParseIndexGroups(conf.Server().IndexGroups)}

			DescribeTable("returns correct index key based on PreferSortTags setting",
				func(preferSortTags bool, sortArtistName, orderArtistName, expectedKey string) {
					conf.Update(func(c *conf.Options) { c.PreferSortTags = preferSortTags })
					a := model.Artist{SortArtistName: sortArtistName, OrderArtistName: orderArtistName, Name: "Test"}
					idx := GetIndexKey(&r, a)
					Expect(idx).To(Equal(expectedKey))
				},
				Entry("PreferSortTags=false, SortArtistName empty -> uses OrderArtistName", false, "", "Bar", "B"),
				Entry("PreferSortTags=false, SortArtistName not empty -> still uses OrderArtistName", false, "Foo", "Bar", "B"),
				Entry("PreferSortTags=true, SortArtistName not empty -> uses SortArtistName", true, "Foo", "Bar", "F"),
				Entry("PreferSortTags=true, SortArtistName empty -> falls back to OrderArtistName", true, "", "Bar", "B"),
			)
		})

		Describe("roleFilter", func() {
			DescribeTable("validates roles and returns appropriate SQL expressions",
				func(role string, shouldBeValid bool) {
					result := roleFilter("", role)
					if shouldBeValid {
						sql, args, err := result.ToSQL()
						Expect(err).ToNot(HaveOccurred())
						Expect(sql).To(BeEquivalentTo("JSON_EXTRACT(library_artist.stats, '$." + role + ".m') IS NOT NULL"))
						Expect(args).To(BeEmpty())
					} else {
						expectedInvalid := sqlb.Eq{"1": 2}
						Expect(result).To(Equal(expectedInvalid))
					}
				},
				// Valid roles from model.AllRoles
				Entry("artist role", "artist", true),
				Entry("maincredit role", "maincredit", true),
				// Invalid roles
				Entry("invalid role - wizard", "wizard", false),
				Entry("invalid role - songanddanceman", "songanddanceman", false),
				Entry("empty string", "", false),
				Entry("SQL injection attempt", "artist') SELECT LIKE(CHAR(65,66,67,68,69,70,71),UPPER(HEX(RANDOMBLOB(500000000/2))))--", false),
			)

			It("handles non-string input types", func() {
				expectedInvalid := sqlb.Eq{"1": 2}
				Expect(roleFilter("", 123)).To(Equal(expectedInvalid))
				Expect(roleFilter("", nil)).To(Equal(expectedInvalid))
				Expect(roleFilter("", []string{"artist"})).To(Equal(expectedInvalid))
			})
		})

		Describe("sanitizeArtistStatsRole", func() {
			It("allowlists total and registered roles", func() {
				role, ok := sanitizeArtistStatsRole("total")
				Expect(ok).To(BeTrue())
				Expect(role).To(Equal("total"))
				role, ok = sanitizeArtistStatsRole("albumartist")
				Expect(ok).To(BeTrue())
				Expect(role).To(Equal("albumartist"))
			})

			It("rejects SQL injection payloads used in sort mappings", func() {
				payload := "total'||(SELECT password FROM user LIMIT 1)||'"
				role, ok := sanitizeArtistStatsRole(payload)
				Expect(ok).To(BeFalse())
				Expect(role).To(BeEmpty())
			})
		})

		Describe("ReadAll role sort", func() {
			payload := "total') OR 1=1--"

			songCountSortFor := func(role any) string {
				repo := newSQLStore(testDB()).Artist().(*artistRepository)
				return string(repo.sortMappingsForRole(rest.QueryOptions{Filters: map[string]any{"role": role}})["song_count"])
			}

			It("falls back to the total stats role for an attacker-controlled role", func() {
				Expect(songCountSortFor(payload)).To(Equal("sum(stats->>'total'->>'m')"))
				Expect(songCountSortFor("bogus")).To(Equal("sum(stats->>'total'->>'m')"))
				Expect(songCountSortFor(42)).To(Equal("sum(stats->>'total'->>'m')"))
			})

			It("keeps valid role sort paths", func() {
				Expect(songCountSortFor("composer")).To(Equal("sum(stats->>'composer'->>'m')"))
				Expect(songCountSortFor("albumartist")).To(Equal("sum(stats->>'albumartist'->>'m')"))
			})

			It("orders by the requested role's stats, not the total", func() {
				ctx := request.WithUser(GinkgoT().Context(), adminUser)
				repo := newSQLStore(testDB()).Artist().(*artistRepository)
				// Composer and total counts rank the two artists in opposite orders, so the
				// resulting order alone proves which mapping the sort used.
				seed := func(artistID, stats string) {
					_, err := repo.executeSQL(ctx, sqlb.Insert("library_artist").
						Columns("library_id", "artist_id", "stats").
						Values(1, artistID, stats).
						Suffix("ON CONFLICT(library_id, artist_id) DO UPDATE SET stats = excluded.stats"))
					Expect(err).ToNot(HaveOccurred())
					DeferCleanup(func() {
						_, _ = repo.executeSQL(ctx, sqlb.Update("library_artist").Set("stats", "{}").
							Where(sqlb.Eq{"library_id": 1, "artist_id": artistID}))
					})
				}
				seed(artistBeatles.ID, `{"composer": {"s": 1, "m": 1, "a": 1}, "total": {"s": 1, "m": 100, "a": 1}}`)
				seed(artistKraftwerk.ID, `{"composer": {"s": 1, "m": 9, "a": 1}, "total": {"s": 1, "m": 2, "a": 1}}`)

				res, err := repo.ReadAll(ctx, rest.QueryOptions{
					Sort:    "songCount",
					Order:   "DESC",
					Filters: map[string]any{"role": "composer"},
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(slice.Map(res, func(a model.Artist) string { return a.ID })).
					To(Equal([]string{artistKraftwerk.ID, artistBeatles.ID}))
			})

			It("still returns results when the role is an injection payload", func() {
				ctx := request.WithUser(GinkgoT().Context(), adminUser)
				repo := newSQLStore(testDB()).Artist().(*artistRepository)
				_, err := repo.ReadAll(ctx, rest.QueryOptions{
					Sort:    "songCount",
					Order:   "ASC",
					Filters: map[string]any{"role": payload},
				})
				Expect(err).ToNot(HaveOccurred())
			})
		})

		Describe("searchScope", func() {
			// Resolves the library IDs a search must be restricted to (nil = fast-path / no filter),
			// the way Search() does, for a repo whose context carries the given user.
			scope := func(user model.User, filter sqlb.Sqlizer) []int {
				ctx := request.WithUser(GinkgoT().Context(), user)
				r := newSQLStore(testDB()).Artist().(*artistRepository)
				return r.searchScope(ctx, filter)
			}
			subsetUser := model.User{ID: "u", Libraries: model.Libraries{{ID: 1}, {ID: 2}, {ID: 3}}}

			It("scopes to a strict subset of the user's libraries", func() {
				Expect(scope(subsetUser, sqlb.Eq{"library_id": []int{1, 2}})).To(Equal([]int{1, 2}))
			})

			It("treats duplicate IDs as a set so a real subset still narrows", func() {
				// An admin sees every library, so only the membership check can narrow here. The request
				// has as many entries as there are libraries but misses the first one.
				_, _, _ = restrictedFixture("dupscope")
				allLibs, err := sqlb.Select("id").From("library").Column[int](ctx, testDB())
				Expect(err).ToNot(HaveOccurred())
				Expect(allLibs).To(HaveLen(BeNumerically(">", 1)))
				req := append(slices.Clone(allLibs[1:]), allLibs[1])
				admin := model.User{ID: "a", IsAdmin: true}
				Expect(scope(admin, sqlb.Eq{"library_id": req})).To(Equal(req))
			})

			It("still narrows when the request covers all the user's libraries but not every library", func() {
				_, _, _ = restrictedFixture("coverscope")
				allLibs, err := sqlb.Select("id").From("library").Column[int](ctx, testDB())
				Expect(err).ToNot(HaveOccurred())
				Expect(allLibs).To(HaveLen(BeNumerically(">", 1)))
				granted := allLibs[1:]
				user := model.User{ID: "c", Libraries: slice.Map(granted, func(id int) model.Library { return model.Library{ID: id} })}
				Expect(scope(user, sqlb.Eq{"library_id": granted})).To(Equal(granted))
			})

			It("scopes to the user's libraries when no library filter is given", func() {
				// A restricted user (strictly fewer libs than exist) with no musicFolderId is still
				// confined to their granted libs. Build the user with total-1 libraries derived from
				// the real DB total, so the "sees all" fast-path can't kick in regardless of count.
				total, err := newSQLStore(testDB()).Library().CountAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(total).To(BeNumerically(">", 0))
				libs := make(model.Libraries, 0, total-1)
				for i := int64(1); i < total; i++ { // total-1 distinct libraries → a strict subset
					libs = append(libs, model.Library{ID: int(i)})
				}
				restricted := model.User{ID: "r", Libraries: libs}
				got := scope(restricted, nil)
				Expect(got).To(HaveLen(int(total) - 1))
			})

			It("returns nil (fast-path) for an admin requesting all existing libraries", func() {
				// Admins see every library, so the visible set is the whole library table — derive
				// it from the DB rather than assuming a count.
				allLibs, err := sqlb.Select("id").From("library").Column[int](ctx, testDB())
				Expect(err).ToNot(HaveOccurred())
				admin := model.User{ID: "a", IsAdmin: true}
				Expect(scope(admin, sqlb.Eq{"library_id": allLibs})).To(BeNil())
				Expect(scope(admin, nil)).To(BeNil())
			})

			It("narrows for an admin explicitly requesting a subset via musicFolderId", func() {
				// An admin scoping to a single, non-existent-as-the-whole-set library must still be
				// narrowed (regression: search3?musicFolderId=lib2 was leaking lib1 content).
				admin := model.User{ID: "a", IsAdmin: true}
				Expect(scope(admin, sqlb.Eq{"library_id": []int{-1}})).To(Equal([]int{-1}))
			})

			It("returns nil for a non-library_id filter (no library scoping requested)", func() {
				// Such a filter carries no library intent; for this fully-granted-style user the
				// search needs no extra library restriction.
				allUser := model.User{ID: "u2", IsAdmin: true}
				Expect(scope(allUser, sqlb.Eq{"name": "x"})).To(BeNil())
			})

			It("falls back to the visible scope for a malformed library_id value (no crash)", func() {
				// A library_id filter whose value isn't []int is still recognized as a library
				// filter (so Search consumes it and it never reaches the bare artist table), and
				// searchScope falls back to exactly the no-filter behavior rather than crashing.
				malformed := sqlb.Eq{"library_id": "not-a-slice"}
				Expect(isLibraryIDFilter(malformed)).To(BeTrue())
				Expect(scope(subsetUser, malformed)).To(Equal(scope(subsetUser, nil)))
			})
		})

		Describe("dbArtist mapping", func() {
			var (
				artist *model.Artist
				dba    *dbArtist
			)

			BeforeEach(func() {
				artist = &model.Artist{ID: "1", Name: "Eddie Van Halen", SortArtistName: "Van Halen, Eddie"}
				dba = &dbArtist{Artist: artist}
			})

			Describe("PostScan", func() {
				It("parses stats and similar artists correctly", func() {
					stats := map[string]map[string]map[string]int64{
						"1": {
							"total":    {"s": 1000, "m": 10, "a": 2},
							"composer": {"s": 500, "m": 5, "a": 1},
						},
					}
					statsJSON, err := json.Marshal(stats)
					Expect(err).ToNot(HaveOccurred())
					dba.LibraryStatsJSON = string(statsJSON)
					dba.SimilarArtists = `[{"id":"2","Name":"AC/DC"},{"name":"Test;With:Sep,Chars"}]`

					err = dba.PostScan()
					Expect(err).ToNot(HaveOccurred())
					Expect(dba.Artist.Size).To(Equal(int64(1000)))
					Expect(dba.Artist.SongCount).To(Equal(10))
					Expect(dba.Artist.AlbumCount).To(Equal(2))
					Expect(dba.Artist.Stats).To(HaveLen(1))
					Expect(dba.Artist.Stats[model.RoleFromString("composer")].Size).To(Equal(int64(500)))
					Expect(dba.Artist.Stats[model.RoleFromString("composer")].SongCount).To(Equal(5))
					Expect(dba.Artist.Stats[model.RoleFromString("composer")].AlbumCount).To(Equal(1))
					Expect(dba.Artist.SimilarArtists).To(HaveLen(2))
					Expect(dba.Artist.SimilarArtists[0].ID).To(Equal("2"))
					Expect(dba.Artist.SimilarArtists[0].Name).To(Equal("AC/DC"))
					Expect(dba.Artist.SimilarArtists[1].ID).To(BeEmpty())
					Expect(dba.Artist.SimilarArtists[1].Name).To(Equal("Test;With:Sep,Chars"))
				})
			})

			Describe("PostValues", func() {
				It("maps empty similar artists correctly", func() {
					m := make(map[sqlb.SQL]any)
					err := dba.PostValues(m)
					Expect(err).ToNot(HaveOccurred())
					Expect(m).To(HaveKeyWithValue(sqlb.SQL("similar_artists"), "[]"))
				})

				It("maps similar artists and full text correctly", func() {
					artist.SimilarArtists = []model.Artist{
						{ID: "2", Name: "AC/DC"},
						{Name: "Test;With:Sep,Chars"},
					}
					m := make(map[sqlb.SQL]any)
					err := dba.PostValues(m)
					Expect(err).ToNot(HaveOccurred())
					Expect(m).To(HaveKeyWithValue(sqlb.SQL("similar_artists"), `[{"id":"2","name":"AC/DC"},{"name":"Test;With:Sep,Chars"}]`))
					Expect(m).To(HaveKeyWithValue(sqlb.SQL("full_text"), " eddie halen van"))
				})

				It("does not override empty sort_artist_name and mbz_artist_id", func() {
					artist.SortArtistName = ""
					sql, _, err := sqlb.Insert("artist").Model(dba).ToSQL()
					Expect(err).ToNot(HaveOccurred())
					Expect(sql).ToNot(ContainSubstring("sort_artist_name"))
					Expect(sql).ToNot(ContainSubstring("mbz_artist_id"))
					Expect(sql).To(ContainSubstring(",name,"))
				})
			})
		})
	})

	Describe("GetAllByCriteria", func() {
		var repo *artistRepository
		var adminCtx, userCtx context.Context
		var second model.Library
		var ids []string

		list := func(ctx context.Context, c criteria.Criteria) model.Artists {
			GinkgoHelper()
			artists, err := repo.GetAllByCriteria(ctx, c, model.ArtistFields{SongCount: true, AlbumCount: true, Roles: true})
			Expect(err).ToNot(HaveOccurred())
			return artists
		}
		artistIDs := func(artists model.Artists) []string {
			return slice.Map(artists, func(a model.Artist) string { return a.ID })
		}

		BeforeEach(func() {
			admin, lib, user := restrictedFixture("artistcriteria")
			second = lib
			adminCtx, userCtx = admin, request.WithUser(ctx, user)
			repo = newSQLStore(testDB()).Artist().(*artistRepository)
			ids = nil
			DeferCleanup(func() {
				_, err := repo.executeSQL(ctx, sqlb.Delete("artist").Where(sqlb.Eq{"id": ids}))
				Expect(err).ToNot(HaveOccurred())
			})
			for _, a := range []model.Artist{
				{ID: "ca2", Name: "Fox", OrderArtistName: "fox"},
				{ID: "ca3", Name: "The Echoes", OrderArtistName: "echoes"},
				{ID: "ca1", Name: "Ink", OrderArtistName: "ink"},
				{ID: "ca4", Name: "Secret", OrderArtistName: "secret"},
				{ID: "ca5", Name: "Zero", OrderArtistName: "zero"},
				{ID: "ca6", Name: "Missing", OrderArtistName: "missing", Missing: true},
			} {
				Expect(repo.Put(ctx, &a)).To(Succeed())
				ids = append(ids, a.ID)
			}
			_, err := repo.executeSQL(ctx, sqlb.Insert("library_artist").Columns("library_id", "artist_id", "stats").
				Values(1, "ca3", `{"total":{"m":3,"a":2,"r":1},"artist":{"m":3,"a":2,"r":1}}`).
				Values(lib.ID, "ca3", `{"total":{"m":5,"a":2,"r":2},"composer":{"m":5,"a":2,"r":2}}`).
				Values(1, "ca2", `{"total":{"m":8,"a":1,"r":1}}`).
				Values(1, "ca1", `{"total":{"m":8,"a":1,"r":1}}`).
				Values(lib.ID, "ca4", `{"total":{"m":9,"a":3,"r":3}}`).
				Values(1, "ca5", "{}").
				Values(1, "ca6", "{}"))
			Expect(err).ToNot(HaveOccurred())
		})

		It("filters and pages grouped totals with ties settled by the next key then insertion order", func() {
			c := criteria.Criteria{
				Expression: criteria.All{criteria.Is{"id": ids}, criteria.Gt{"artistsongcount": 7}, criteria.Lt{"artistalbumcount": 4}},
				Sort:       "-artistsongcount,-artistalbumcount", Offset: 1, Limit: 2,
			}
			page := list(adminCtx, c)
			Expect(artistIDs(page)).To(Equal([]string{"ca3", "ca2"}))
			Expect(page[0].SongCount).To(Equal(8))
			Expect(page[0].AlbumCount).To(Equal(3))
			Expect(repo.CountByCriteria(adminCtx, c)).To(Equal(int64(4)))
			Expect(repo.CountByCriteria(userCtx, c)).To(Equal(int64(2)))

			c = criteria.Criteria{Expression: criteria.All{criteria.Is{"id": ids}, criteria.Gt{"artistalbumcount": 2}}}
			Expect(artistIDs(list(adminCtx, c))).To(Equal([]string{"ca3", "ca4"}))
			Expect(list(userCtx, c)).To(BeEmpty())
		})

		It("loads only the requested statistics even when a different count determines the page", func() {
			c := criteria.Criteria{Expression: criteria.Is{"id": ids}, Sort: "-artistalbumcount,artistname", Limit: 1}
			page, err := repo.GetAllByCriteria(adminCtx, c, model.ArtistFields{SongCount: true})
			Expect(err).NotTo(HaveOccurred())
			Expect(artistIDs(page)).To(Equal([]string{"ca3"}))
			Expect(page[0].SongCount).To(Equal(8))
			Expect(page[0].AlbumCount).To(BeZero())
			Expect(page[0].Roles()).To(BeEmpty())
		})

		It("uses the requested role's counts for sorting and loading a page without changing later queries", func() {
			_, err := repo.executeSQL(ctx, sqlb.Update("library_artist").
				Set("stats", `{"total":{"m":8,"a":3,"r":3},"maincredit":{"m":2,"a":1,"r":1},"artist":{"m":2,"a":1,"r":1},"composer":{"m":6,"a":2,"r":2}}`).
				Where(sqlb.Eq{"artist_id": "ca2"}))
			Expect(err).ToNot(HaveOccurred())
			c := criteria.Criteria{
				Expression: criteria.All{criteria.Is{"id": ids}, criteria.Any{criteria.Is{"artistrole": "artist"}}},
				Sort:       "-artistsongcount", Limit: 1, Offset: 1,
			}
			page := list(adminCtx, c)
			Expect(artistIDs(page)).To(Equal([]string{"ca2"}))
			Expect(page[0].SongCount).To(Equal(2))
			Expect(page[0].AlbumCount).To(Equal(1))
			Expect(page[0].Roles()).To(ConsistOf(model.RoleArtist, model.RoleComposer))
			Expect(repo.CountByCriteria(adminCtx, c)).To(Equal(int64(2)))
			all := list(adminCtx, criteria.Criteria{Expression: criteria.Is{"id": "ca2"}})
			Expect(all[0].SongCount).To(Equal(8))
			Expect(all[0].AlbumCount).To(Equal(3))
		})

		It("excludes roles across selected libraries without considering inaccessible or filtered libraries", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": "ca3"},
				criteria.Any{criteria.IsNot{"artistrole": []any{"composer", "conductor"}}},
			}, Limit: 1}
			Expect(repo.CountByCriteria(adminCtx, c)).To(BeZero())
			Expect(artistIDs(list(userCtx, c))).To(Equal([]string{"ca3"}))
			c.Expression = criteria.All{criteria.Is{"id": "ca3"}, criteria.IsNot{"library_id": "1"},
				criteria.IsNot{"artistrole": "artist"}, criteria.Gt{"artistalbumcount": 1}}
			Expect(list(userCtx, c)).To(BeEmpty())
			page, err := repo.GetAllByCriteria(adminCtx, c, model.ArtistFields{Libraries: true, Roles: true})
			Expect(err).ToNot(HaveOccurred())
			Expect(artistIDs(page)).To(Equal([]string{"ca3"}))
			Expect(page[0].Roles()).To(ConsistOf(model.RoleComposer))
			Expect(page[0].Libraries).To(Equal([]model.Library{{ID: second.ID, Name: second.Name}}))
		})

		It("keeps all selected libraries only when the negative role alternative matches", func() {
			_, err := repo.executeSQL(ctx, sqlb.Insert("library_artist").Columns("library_id", "artist_id", "stats").
				Values(second.ID, "ca2", `{"total":{"m":1,"a":1,"r":1},"producer":{"m":1,"a":1,"r":1}}`))
			Expect(err).ToNot(HaveOccurred())
			c := criteria.Criteria{Expression: criteria.All{
				criteria.Is{"id": []string{"ca3", "ca2"}},
				criteria.Any{criteria.Is{"artistrole": "composer"}, criteria.IsNot{"artistrole": "artist"}},
			}, Limit: 2}
			page, err := repo.GetAllByCriteria(adminCtx, c, model.ArtistFields{Libraries: true})
			Expect(err).ToNot(HaveOccurred())
			Expect(artistIDs(page)).To(Equal([]string{"ca3", "ca2"}))
			Expect(page[0].Libraries).To(Equal([]model.Library{{ID: second.ID, Name: second.Name}}))
			Expect(page[1].Libraries).To(Equal([]model.Library{
				{ID: 1, Name: model.DefaultLibraryName}, {ID: second.ID, Name: second.Name},
			}))
			Expect(repo.CountByCriteria(userCtx, c)).To(Equal(int64(1)))
		})

		It("looks up libraries and releases for overlapping credits without loading full tracks", func() {
			tx, err := testDB().BeginTx(ctx, nil)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				Expect(tx.Rollback()).To(Succeed())
				_, err := testDB().ExecContext(ctx, "ANALYZE sqlite_schema")
				Expect(err).NotTo(HaveOccurred())
			})
			_, err = tx.ExecContext(ctx, "ANALYZE media_file")
			Expect(err).NotTo(HaveOccurred())
			spy := &querySpy{DBTX: tx}
			c := criteria.Criteria{Expression: criteria.Is{"artistrole": []any{"composer", "producer"}}, Sort: "-artistalbumcount", Limit: 1}
			_, err = newSQLStore(spy).Artist().GetAllByCriteria(userCtx, c, model.ArtistFields{})
			Expect(err).NotTo(HaveOccurred())
			stmt := spy.last()
			plan, err := queryPlan(tx, stmt.query, stmt.args...)
			Expect(err).NotTo(HaveOccurred())
			Expect(plan).To(ContainElement(ContainSubstring("USING COVERING INDEX media_file_id_missing")))
		})

		It("counts overlapping roles and performer subroles once per track and release", func() {
			_, err := repo.executeSQL(ctx, sqlb.Insert("media_file_artists").Columns("media_file_id", "artist_id", "role", "sub_role").
				Values("1003", "ca2", "composer", "").
				Values("1003", "ca2", "performer", "guitar").
				Values("1003", "ca2", "performer", "bass").
				Values("1004", "ca2", "performer", "guitar").
				Values("1002", "ca2", "artist", ""))
			Expect(err).ToNot(HaveOccurred())
			_, err = repo.executeSQL(ctx, sqlb.Update("library_artist").
				Set("stats", `{"total":{"m":3,"a":2,"r":2},"composer":{"m":1,"a":1,"r":1},"performer":{"m":2,"a":1,"r":1},"artist":{"m":1,"a":1,"r":1}}`).
				Where(sqlb.Eq{"artist_id": "ca2"}))
			Expect(err).ToNot(HaveOccurred())
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": ids},
				criteria.Any{criteria.Is{"artistrole": "composer"}, criteria.Is{"artistrole": "performer"}},
				criteria.Is{"artistsongcount": 2}, criteria.Is{"artistalbumcount": 1},
			}, Limit: 1, Sort: "-artistalbumcount,-artistsongcount"}
			page := list(userCtx, c)
			Expect(artistIDs(page)).To(Equal([]string{"ca2"}))
			Expect(page[0].SongCount).To(Equal(2))
			Expect(page[0].AlbumCount).To(Equal(1))
			Expect(repo.CountByCriteria(userCtx, c)).To(Equal(int64(1)))
		})

		It("restricts artist membership, roles and totals to accessible libraries", func() {
			c := criteria.Criteria{Expression: criteria.Is{"id": ids}}
			artists := list(userCtx, c)
			Expect(artistIDs(artists)).To(Equal([]string{"ca3", "ca2", "ca1", "ca5"}))
			Expect(artists[0].Roles()).To(ConsistOf(model.RoleArtist))
			Expect(artists[0].SongCount).To(Equal(3))
			Expect(artists[0].AlbumCount).To(Equal(1))
			Expect(repo.CountByCriteria(userCtx, c)).To(Equal(int64(4)))
			Expect(repo.CountByCriteria(adminCtx, c)).To(Equal(int64(5)))
		})

		It("combines name and zero-count alternatives and excludes missing artists unless requested", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": ids},
				criteria.Any{criteria.Is{"artistname": "The Echoes"}, criteria.Is{"artistalbumcount": 0}},
			}}
			Expect(artistIDs(list(adminCtx, c))).To(Equal([]string{"ca3", "ca5"}))
			c.Expression = criteria.All{criteria.Is{"id": ids}, criteria.Is{"artistsongcount": 0}, criteria.Is{"missing": true}}
			Expect(artistIDs(list(adminCtx, c))).To(Equal([]string{"ca6"}))
		})

		It("uses creation time for artist date added even when recently added uses modification time", func() {
			conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByModTime })
			_, err := repo.executeSQL(ctx, sqlb.Update("artist").Set("created_at", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).
				Where(sqlb.Eq{"id": "ca2"}))
			Expect(err).ToNot(HaveOccurred())
			c := criteria.Criteria{Expression: criteria.All{criteria.Is{"id": ids}, criteria.Before{"dateadded": "2001-01-01"}}}
			Expect(artistIDs(list(adminCtx, c))).To(Equal([]string{"ca2"}))
		})

		It("keeps seeded order across pages", func() {
			c := criteria.Criteria{Expression: criteria.Is{"id": ids}, Sort: "random", Seed: "abc"}
			all := artistIDs(list(adminCtx, c))
			c.Limit = 3
			first := artistIDs(list(adminCtx, c))
			c.Offset = 3
			Expect(append(first, artistIDs(list(adminCtx, c))...)).To(Equal(all))
			c.Seed = "xyz"
			Expect(artistIDs(list(adminCtx, c))).ToNot(Equal(all[3:]))
		})
	})

	Context("Admin User Operations", func() {
		var repo model.ArtistRepository

		BeforeEach(func() {
			ctx = request.WithUser(ctx, adminUser)
			repo = newSQLStore(testDB()).Artist()
		})

		Describe("ReadAll with role sort", func() {
			It("does not change the shared sort mappings", func() {
				original := repo.(*artistRepository).sortMappings["song_count"]
				var wg sync.WaitGroup
				for i := range 20 {
					role := "artist"
					if i%2 == 1 {
						role = "composer"
					}
					wg.Add(1)
					go func() {
						defer GinkgoRecover()
						defer wg.Done()
						_, err := repo.ReadAll(ctx, rest.QueryOptions{Sort: "song_count", Filters: map[string]any{"role": role}})
						Expect(err).ToNot(HaveOccurred())
					}()
				}
				wg.Wait()
				Expect(repo.(*artistRepository).sortMappings["song_count"]).To(Equal(original))
			})
		})

		Describe("GetCursor", func() {
			It("yields the same artists as GetAll", func() {
				opts := model.QueryOptions{Sort: "name"}
				want, err := repo.GetAll(ctx, opts)
				Expect(err).ToNot(HaveOccurred())
				Expect(collectCursor(repo.GetCursor(ctx, opts))).To(Equal([]model.Artist(want)))
			})

			It("honors Max/Offset like GetAll", func() {
				opts := model.QueryOptions{Sort: "name", Max: 2, Offset: 1}
				want, err := repo.GetAll(ctx, opts)
				Expect(err).ToNot(HaveOccurred())
				Expect(collectCursor(repo.GetCursor(ctx, opts))).To(Equal([]model.Artist(want)))
			})
		})

		Describe("getAllIDs", func() {
			It("returns the same id set as GetAll", func() {
				want, err := repo.GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(want).ToNot(BeEmpty())
				ids, err := repo.(*artistRepository).getAllIDs(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(ids).To(ConsistOf(slice.Map(want, func(a model.Artist) string { return a.ID })))
			})
		})

		Describe("Basic Operations", func() {
			Describe("Count", func() {
				It("returns the number of artists in the DB", func() {
					Expect(repo.CountAll(ctx)).To(Equal(int64(4)))
				})

				It("counts starred artists when an annotation filter is present", func() {
					// The Beatles (id 3) is starred for the admin user in the seed data
					count, err := repo.CountAll(ctx, model.QueryOptions{
						Filters: annotationBoolFilter("starred")("starred", "true"),
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(count).To(Equal(int64(1)))
				})

				It("counts with has_rating=false without a 'no such column' error (join kept)", func() {
					count, err := repo.CountAll(ctx, model.QueryOptions{
						Filters: annotationBoolFilter("rating")("rating", "false"),
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(count).To(Equal(int64(4)))
				})
			})

			Describe("Exists", func() {
				It("returns true for an artist that is in the DB", func() {
					Expect(repo.Exists(ctx, "3")).To(BeTrue())
				})
				It("returns false for an artist that is NOT in the DB", func() {
					Expect(repo.Exists(ctx, "666")).To(BeFalse())
				})
			})

			Describe("Get", func() {
				It("retrieves existing artist data", func() {
					artist, err := repo.Get(ctx, "2")
					Expect(err).ToNot(HaveOccurred())
					Expect(artist.Name).To(Equal(artistKraftwerk.Name))
				})
			})
		})

		Describe("GetIndex", func() {
			When("PreferSortTags is true", func() {
				BeforeEach(func() {
					conf.Update(func(c *conf.Options) { c.PreferSortTags = true })
				})
				It("returns the index when PreferSortTags is true and SortArtistName is not empty", func() {
					// Set SortArtistName to "Foo" for Beatles
					artistBeatles.SortArtistName = "Foo"
					er := repo.Put(ctx, &artistBeatles)
					Expect(er).ToNot(HaveOccurred())

					idx, err := repo.GetIndex(ctx, false, []int{1})
					Expect(err).ToNot(HaveOccurred())
					Expect(indexKeys(idx)).To(Equal([]string{"F:The Beatles", "K:Kraftwerk", "R:" + artistPunctuation.Name, "S:" + artistCJK.Name}))

					// Restore the original value
					artistBeatles.SortArtistName = ""
					er = repo.Put(ctx, &artistBeatles)
					Expect(er).ToNot(HaveOccurred())
				})

			})

			When("PreferSortTags is false", func() {
				BeforeEach(func() {
					conf.Update(func(c *conf.Options) { c.PreferSortTags = false })
				})
				It("returns the index when SortArtistName is NOT empty", func() {
					// Set SortArtistName to "Foo" for Beatles
					artistBeatles.SortArtistName = "Foo"
					er := repo.Put(ctx, &artistBeatles)
					Expect(er).ToNot(HaveOccurred())

					idx, err := repo.GetIndex(ctx, false, []int{1})
					Expect(err).ToNot(HaveOccurred())
					Expect(indexKeys(idx)).To(Equal([]string{"B:The Beatles", "K:Kraftwerk", "R:" + artistPunctuation.Name, "S:" + artistCJK.Name}))

					// Restore the original value
					artistBeatles.SortArtistName = ""
					er = repo.Put(ctx, &artistBeatles)
					Expect(er).ToNot(HaveOccurred())
				})

			})

			When("filtering by role", func() {
				var raw *artistRepository

				BeforeEach(func() {
					raw = repo.(*artistRepository)
					// Add stats to library_artist table since stats are now stored per-library
					composerStats := `{"composer": {"s": 1000, "m": 5, "a": 2}}`
					producerStats := `{"producer": {"s": 500, "m": 3, "a": 1}}`

					// Set Beatles as composer in library 1
					_, err := raw.executeSQL(ctx, sqlb.Insert("library_artist").
						Columns("library_id", "artist_id", "stats").
						Values(1, artistBeatles.ID, composerStats).
						Suffix("ON CONFLICT(library_id, artist_id) DO UPDATE SET stats = excluded.stats"))
					Expect(err).ToNot(HaveOccurred())

					// Set Kraftwerk as producer in library 1
					_, err = raw.executeSQL(ctx, sqlb.Insert("library_artist").
						Columns("library_id", "artist_id", "stats").
						Values(1, artistKraftwerk.ID, producerStats).
						Suffix("ON CONFLICT(library_id, artist_id) DO UPDATE SET stats = excluded.stats"))
					Expect(err).ToNot(HaveOccurred())
				})

				AfterEach(func() {
					// Clean up stats from library_artist table
					_, _ = raw.executeSQL(ctx, sqlb.Update("library_artist").
						Set("stats", "{}").
						Where(sqlb.Eq{"artist_id": artistBeatles.ID, "library_id": 1}))
					_, _ = raw.executeSQL(ctx, sqlb.Update("library_artist").
						Set("stats", "{}").
						Where(sqlb.Eq{"artist_id": artistKraftwerk.ID, "library_id": 1}))
				})

				It("returns only artists with the specified role", func() {
					idx, err := repo.GetIndex(ctx, false, []int{1}, model.RoleComposer)
					Expect(err).ToNot(HaveOccurred())
					Expect(idx).To(HaveLen(1))
					Expect(idx[0].ID).To(Equal("B"))
					Expect(idx[0].Artists).To(HaveLen(1))
					Expect(idx[0].Artists[0].Name).To(Equal(artistBeatles.Name))
				})

				It("returns artists with any of the specified roles", func() {
					idx, err := repo.GetIndex(ctx, false, []int{1}, model.RoleComposer, model.RoleProducer)
					Expect(err).ToNot(HaveOccurred())
					Expect(idx).To(HaveLen(2))

					// Find Beatles and Kraftwerk in the results
					var beatlesFound, kraftwerkFound bool
					for _, index := range idx {
						for _, artist := range index.Artists {
							if artist.Name == artistBeatles.Name {
								beatlesFound = true
							}
							if artist.Name == artistKraftwerk.Name {
								kraftwerkFound = true
							}
						}
					}
					Expect(beatlesFound).To(BeTrue())
					Expect(kraftwerkFound).To(BeTrue())
				})

				It("returns empty index when no artists have the specified role", func() {
					idx, err := repo.GetIndex(ctx, false, []int{1}, model.RoleDirector)
					Expect(err).ToNot(HaveOccurred())
					Expect(idx).To(BeEmpty())
				})
			})

			When("validating library IDs", func() {
				It("returns nil when no library IDs are provided", func() {
					idx, err := repo.GetIndex(ctx, false, []int{})
					Expect(err).ToNot(HaveOccurred())
					Expect(idx).To(BeNil())
				})

				It("returns artists when library IDs are provided (admin user sees all content)", func() {
					// Admin users can see all content when valid library IDs are provided
					idx, err := repo.GetIndex(ctx, false, []int{1})
					Expect(err).ToNot(HaveOccurred())
					Expect(idx).To(HaveLen(4))

					// With non-existent library ID, admin users see no content because no artists are associated with that library
					idx, err = repo.GetIndex(ctx, false, []int{999})
					Expect(err).ToNot(HaveOccurred())
					Expect(idx).To(BeEmpty()) // Even admin users need valid library associations
				})
			})
		})

		Describe("MBID and Text Search", func() {
			var lib2 model.Library
			var lr model.LibraryRepository
			var lrCtx context.Context
			var restrictedUser model.User
			var restrictedRepo model.ArtistRepository
			var restrictedCtx context.Context
			var headlessRepo model.ArtistRepository
			var headlessCtx context.Context

			BeforeEach(func() {
				// Set up headless repo (no user context)
				headlessCtx = GinkgoT().Context()
				headlessRepo = newSQLStore(testDB()).Artist()

				// Create library for testing access restrictions
				lib2 = model.Library{ID: 0, Name: "Artist Test Library", Path: "/artist/test/lib"}
				lrCtx = request.WithUser(ctx, adminUser)
				lr = newSQLStore(testDB()).Library()
				err := lr.Put(lrCtx, &lib2)
				Expect(err).ToNot(HaveOccurred())

				// Create a user with access to only library 1
				restrictedUser = createUserWithLibraries("search_user", []int{1})

				// Create repository context for the restricted user
				restrictedCtx = request.WithUser(ctx, restrictedUser)
				restrictedRepo = newSQLStore(testDB()).Artist()

				// Ensure both test artists are associated with library 1
				err = lr.AddArtist(lrCtx, 1, artistBeatles.ID)
				Expect(err).ToNot(HaveOccurred())
				err = lr.AddArtist(lrCtx, 1, artistKraftwerk.ID)
				Expect(err).ToNot(HaveOccurred())

				// Create the restricted user in the database
				urCtx := request.WithUser(ctx, adminUser)
				ur := newSQLStore(testDB()).User()
				err = ur.Put(urCtx, &restrictedUser)
				Expect(err).ToNot(HaveOccurred())
				err = ur.SetUserLibraries(urCtx, restrictedUser.ID, []int{1})
				Expect(err).ToNot(HaveOccurred())
			})

			AfterEach(func() {
				// Clean up library 2
				lr := newSQLStore(testDB()).Library()
				_ = lr.(*libraryRepository).delete(ctx, sqlb.Eq{"id": lib2.ID})
			})

			DescribeTable("MBID search behavior across different user types",
				func(testRepo *model.ArtistRepository, testCtx *context.Context, shouldFind bool, testDesc string) {
					// Create test artist with MBID
					artistWithMBID := createTestArtistWithMBID("test-mbid-artist", "Test MBID Artist", "550e8400-e29b-41d4-a716-446655440010")

					err := createArtistWithLibrary(*testCtx, *testRepo, &artistWithMBID, 1)
					Expect(err).ToNot(HaveOccurred())

					// Test the search
					results, err := (*testRepo).Search(*testCtx, "550e8400-e29b-41d4-a716-446655440010", model.QueryOptions{Max: 10})
					Expect(err).ToNot(HaveOccurred())

					if shouldFind {
						Expect(results).To(HaveLen(1), testDesc)
						Expect(results[0].ID).To(Equal("test-mbid-artist"))
					} else {
						Expect(results).To(BeEmpty(), testDesc)
					}

					// Clean up
					if raw, ok := (*testRepo).(*artistRepository); ok {
						_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": artistWithMBID.ID}))
					}
				},
				Entry("Admin user can find artist by MBID", &repo, &ctx, true, "Admin should find MBID artist"),
				Entry("Restricted user can find artist by MBID in accessible library", &restrictedRepo, &restrictedCtx, true, "Restricted user should find MBID artist in accessible library"),
				Entry("Headless process can find artist by MBID", &headlessRepo, &headlessCtx, true, "Headless process should find MBID artist"),
			)

			It("prevents restricted user from finding artist by MBID when not in accessible library", func() {
				// Create an artist in library 2 (not accessible to restricted user)
				inaccessibleArtist := createTestArtistWithMBID("inaccessible-mbid-artist", "Inaccessible MBID Artist", "a74b1b7f-71a5-4011-9441-d0b5e4122711")
				err := repo.Put(ctx, &inaccessibleArtist)
				Expect(err).ToNot(HaveOccurred())

				// Add to library 2 (not accessible to restricted user)
				err = lr.AddArtist(lrCtx, lib2.ID, inaccessibleArtist.ID)
				Expect(err).ToNot(HaveOccurred())

				// Restricted user should not find this artist
				results, err := restrictedRepo.Search(restrictedCtx, "a74b1b7f-71a5-4011-9441-d0b5e4122711", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty())

				// But admin should find it
				results, err = repo.Search(ctx, "a74b1b7f-71a5-4011-9441-d0b5e4122711", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(1))

				// Clean up
				if raw, ok := repo.(*artistRepository); ok {
					_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": inaccessibleArtist.ID}))
				}
			})

			Context("Text Search", func() {
				It("allows admin to find artists by name regardless of library", func() {
					results, err := repo.Search(ctx, "Beatles", model.QueryOptions{Max: 10})
					Expect(err).ToNot(HaveOccurred())
					Expect(results).To(HaveLen(1))
					Expect(results[0].Name).To(Equal("The Beatles"))
				})

				It("correctly prevents restricted user from finding artists by name when not in accessible library", func() {
					// Create an artist in library 2 (not accessible to restricted user)
					inaccessibleArtist := model.Artist{
						ID:   "inaccessible-text-artist",
						Name: "Unique Search Name Artist",
					}
					err := repo.Put(ctx, &inaccessibleArtist)
					Expect(err).ToNot(HaveOccurred())

					// Add to library 2 (not accessible to restricted user)
					err = lr.AddArtist(lrCtx, lib2.ID, inaccessibleArtist.ID)
					Expect(err).ToNot(HaveOccurred())

					// Restricted user should not find this artist
					results, err := restrictedRepo.Search(restrictedCtx, "Unique Search Name", model.QueryOptions{Max: 10})
					Expect(err).ToNot(HaveOccurred())
					Expect(results).To(BeEmpty(), "Text search should respect library filtering")

					// Clean up
					if raw, ok := repo.(*artistRepository); ok {
						_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": inaccessibleArtist.ID}))
					}
				})

				DescribeTable("narrows artist search to the requested library",
					func(backend string, artist model.Artist, query string) {
						if backend != "" {
							conf.Update(func(c *conf.Options) { c.Search.Backend = backend })
						}
						Expect(createArtistWithLibrary(ctx, repo, &artist, lib2.ID)).To(Succeed())
						DeferCleanup(func() {
							raw := repo.(*artistRepository)
							_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": artist.ID}))
						})

						search := func(filters sqlb.Sqlizer) model.Artists {
							results, err := repo.Search(ctx, query, model.QueryOptions{Max: 100, Filters: filters})
							Expect(err).ToNot(HaveOccurred())
							return results
						}
						Expect(search(nil)).To(HaveLen(1))
						Expect(search(sqlb.Eq{"library_id": []int{1}})).To(BeEmpty())
						Expect(search(sqlb.Eq{"library_id": []int{lib2.ID}})).To(HaveLen(1))
					},
					Entry("legacy (LIKE) backend", "legacy",
						model.Artist{ID: "legacy-search-lib2-artist", Name: "Folder Scope Zeta Artist"}, "Folder Scope"),
					Entry("CJK LIKE fallback", "",
						model.Artist{ID: "cjk-search-lib2-artist", Name: "文件夹范围测试艺术家"}, "文件夹"),
					Entry("MBID match", "",
						createTestArtistWithMBID("mbid-search-lib2-artist", "Folder Scope MBID Artist", "3f2b1e58-8a4c-4a1b-9c3d-7e2f5a1b9c04"),
						"3f2b1e58-8a4c-4a1b-9c3d-7e2f5a1b9c04"),
				)

				Describe("library-scoped counts", func() {
					const scopedMBID = "0b8e5d2a-6c1f-4e7b-9a3d-2f4c6e8a0b1d"

					seedArtist := func(id, name, mbid string, statsByLib map[int]string) {
						raw := repo.(*artistRepository)
						artist := createTestArtistWithMBID(id, name, mbid)
						Expect(raw.Put(ctx, &artist)).To(Succeed())
						for libID, stats := range statsByLib {
							_, err := raw.executeSQL(ctx, sqlb.Insert("library_artist").
								Columns("library_id", "artist_id", "stats").
								Values(libID, id, stats))
							Expect(err).ToNot(HaveOccurred())
						}
						DeferCleanup(func() {
							_, _ = raw.executeSQL(ctx, sqlb.Delete("library_artist").Where(sqlb.Eq{"artist_id": id}))
							_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": id}))
						})
					}

					BeforeEach(func() {
						seedArtist("scoped-counts-artist", "Scoped Counts Artist", scopedMBID, map[int]string{
							1:       `{"total":{"m":3,"a":1,"s":300}}`,
							lib2.ID: `{"total":{"m":50,"a":5,"s":5000}}`,
						})
					})

					DescribeTable("reports only the requested libraries' songs and albums",
						func(backend, query string) {
							conf.Update(func(c *conf.Options) { c.Search.Backend = backend })

							counts := func(libIDs ...int) []int64 {
								opts := model.QueryOptions{Max: 100}
								if len(libIDs) > 0 {
									opts.Filters = sqlb.Eq{"library_id": libIDs}
								}
								results, err := repo.Search(ctx, query, opts)
								Expect(err).ToNot(HaveOccurred())
								Expect(results).To(HaveLen(1))
								a := results[0]
								return []int64{int64(a.SongCount), int64(a.AlbumCount), a.Size}
							}

							Expect(counts(1)).To(Equal([]int64{3, 1, 300}))
							Expect(counts(lib2.ID)).To(Equal([]int64{50, 5, 5000}))
							Expect(counts()).To(Equal([]int64{53, 6, 5300}))
						},
						Entry("FTS", "fts", "Scoped Counts"),
						Entry("legacy LIKE", "legacy", "Scoped Counts"),
						Entry("MBID", "fts", scopedMBID),
					)

					It("ranks LIKE results by the requested library's song count", func() {
						conf.Update(func(c *conf.Options) { c.Search.Backend = "legacy" })
						seedArtist("scoped-counts-artist-b", "Scoped Counts Artist B", "", map[int]string{
							1: `{"total":{"m":10,"a":2,"s":1000}}`,
						})

						results, err := repo.Search(ctx, "Scoped Counts", model.QueryOptions{
							Max:     100,
							Filters: sqlb.Eq{"library_id": []int{1}},
						})
						Expect(err).ToNot(HaveOccurred())
						Expect(results).To(HaveLen(2))
						Expect(results[0].ID).To(Equal("scoped-counts-artist-b"))
					})
				})
			})

			Context("Empty Query (sync pagination)", func() {
				It("does not duplicate artists that belong to multiple libraries", func() {
					// An artist in two libraries has two library_artist rows; pagination
					// must still enumerate it exactly once, at a stable offset.
					Expect(lr.AddArtist(lrCtx, lib2.ID, artistBeatles.ID)).To(Succeed())

					all, err := repo.Search(ctx, "", model.QueryOptions{Max: 1000})
					Expect(err).ToNot(HaveOccurred())

					seen := map[string]bool{}
					var paged model.Artists
					for offset := range len(all) {
						page, err := repo.Search(ctx, "", model.QueryOptions{Max: 1, Offset: offset})
						Expect(err).ToNot(HaveOccurred())
						for _, a := range page {
							Expect(seen[a.ID]).To(BeFalse(), fmt.Sprintf("artist %s returned twice", a.ID))
							seen[a.ID] = true
						}
						paged = append(paged, page...)
					}
					Expect(paged).To(HaveLen(len(all)))
				})

				It("paginates all artists in natural order without overlaps or gaps", func() {
					all, err := repo.Search(ctx, "", model.QueryOptions{Max: 1000})
					Expect(err).ToNot(HaveOccurred())
					Expect(all).To(HaveLen(BeNumerically(">", 1)))

					var paged model.Artists
					pageSize := 2
					for offset := 0; offset < len(all); offset += pageSize {
						page, err := repo.Search(ctx, "", model.QueryOptions{Max: pageSize, Offset: offset})
						Expect(err).ToNot(HaveOccurred())
						paged = append(paged, page...)
					}
					Expect(paged).To(HaveLen(len(all)))
					for i := range all {
						Expect(paged[i].ID).To(Equal(all[i].ID))
					}
				})

				It("respects library filtering for restricted users", func() {
					// Create an artist only in library 2 (not accessible to restricted user)
					lib2Artist := model.Artist{ID: "empty-query-lib2-artist", Name: "Empty Query Lib2 Artist"}
					Expect(repo.Put(ctx, &lib2Artist)).To(Succeed())
					Expect(lr.AddArtist(lrCtx, lib2.ID, lib2Artist.ID)).To(Succeed())

					results, err := restrictedRepo.Search(restrictedCtx, "", model.QueryOptions{Max: 1000})
					Expect(err).ToNot(HaveOccurred())
					for _, a := range results {
						Expect(a.ID).ToNot(Equal(lib2Artist.ID), "Empty query search should respect library filtering")
					}

					// Clean up
					if raw, ok := repo.(*artistRepository); ok {
						_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": lib2Artist.ID}))
					}
				})

				DescribeTable("paginates a restricted user's visible artists without gaps",
					func(filter sqlb.Sqlizer) {
						// ID "25" sorts between base fixtures "2" and "3", so this lib2-only artist lands
						// inside the restricted user's visible range — exercising the no-gap guarantee.
						lib2Artist := model.Artist{ID: "25", Name: "Restricted Lib2 Artist"}
						Expect(createArtistWithLibrary(ctx, repo, &lib2Artist, lib2.ID)).To(Succeed())
						DeferCleanup(func() {
							if raw, ok := repo.(*artistRepository); ok {
								_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": lib2Artist.ID}))
							}
						})

						all, err := restrictedRepo.Search(restrictedCtx, "", model.QueryOptions{Max: 1000, Filters: filter})
						Expect(err).ToNot(HaveOccurred())
						Expect(all).To(HaveLen(BeNumerically(">", 1)))
						for _, a := range all {
							Expect(a.ID).ToNot(Equal(lib2Artist.ID))
						}

						var paged model.Artists
						for offset := range len(all) {
							page, err := restrictedRepo.Search(restrictedCtx, "", model.QueryOptions{Max: 1, Offset: offset, Filters: filter})
							Expect(err).ToNot(HaveOccurred())
							Expect(page).To(HaveLen(1), fmt.Sprintf("page at offset %d should be full", offset))
							paged = append(paged, page...)
						}
						Expect(paged).To(HaveLen(len(all)))
						for i := range all {
							Expect(paged[i].ID).To(Equal(all[i].ID))
						}
					},
					Entry("with no library filter", nil),
					// search3 sends the user's libraries as the filter when musicFolderId is absent.
					Entry("filtered by all of the user's libraries", sqlb.Eq{"library_id": []int{1}}),
				)
			})

			Context("Headless Processes (No User Context)", func() {
				It("should see all artists from all libraries when no user is in context", func() {
					// Add artists to different libraries
					err := lr.AddArtist(lrCtx, lib2.ID, artistBeatles.ID)
					Expect(err).ToNot(HaveOccurred())

					// Headless processes should see all artists regardless of library
					artists, err := headlessRepo.GetAll(headlessCtx)
					Expect(err).ToNot(HaveOccurred())

					// Should see all artists from all libraries
					found := false
					for _, artist := range artists {
						if artist.ID == artistBeatles.ID {
							found = true
							break
						}
					}
					Expect(found).To(BeTrue(), "Headless process should see artists from all libraries")
				})

				It("should allow headless processes to apply explicit library_id filters", func() {
					// Add artists to different libraries
					err := lr.AddArtist(lrCtx, lib2.ID, artistBeatles.ID)
					Expect(err).ToNot(HaveOccurred())

					// Filter by specific library
					artists, err := headlessRepo.GetAll(headlessCtx, model.QueryOptions{
						Filters: sqlb.Eq{"library_id": lib2.ID},
					})
					Expect(err).ToNot(HaveOccurred())

					// Should see only artists from the specified library
					for _, artist := range artists {
						if artist.ID == artistBeatles.ID {
							return // Found the expected artist
						}
					}
					Expect(false).To(BeTrue(), "Should find artist from specified library")
				})

				It("should get individual artists when no user is in context", func() {
					// Add artist to a library
					err := lr.AddArtist(lrCtx, lib2.ID, artistBeatles.ID)
					Expect(err).ToNot(HaveOccurred())

					// Headless process should be able to get the artist
					artist, err := headlessRepo.Get(headlessCtx, artistBeatles.ID)
					Expect(err).ToNot(HaveOccurred())
					Expect(artist.ID).To(Equal(artistBeatles.ID))
				})
			})
		})

		Describe("Admin User Library Access", func() {
			It("sees all artists regardless of library permissions", func() {
				count, err := repo.CountAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(count).To(Equal(int64(4)))

				artists, err := repo.GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(artists).To(HaveLen(4))

				exists, err := repo.Exists(ctx, artistBeatles.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(exists).To(BeTrue())
			})
		})

		Describe("Missing Artist Handling", func() {
			var missingArtist model.Artist
			var raw *artistRepository

			BeforeEach(func() {
				raw = repo.(*artistRepository)
				missingArtist = model.Artist{ID: "missing_test", Name: "Missing Artist", OrderArtistName: "missing artist"}

				// Create and mark as missing
				err := createArtistWithLibrary(ctx, repo, &missingArtist, 1)
				Expect(err).ToNot(HaveOccurred())

				_, err = raw.executeSQL(ctx, sqlb.Update(raw.tableName).Set("missing", true).Where(sqlb.Eq{"id": missingArtist.ID}))
				Expect(err).ToNot(HaveOccurred())
			})

			AfterEach(func() {
				_, _ = raw.executeSQL(ctx, sqlb.Delete(raw.tableName).Where(sqlb.Eq{"id": missingArtist.ID}))
			})

			It("missing artists are never returned by search", func() {
				// Should see missing artist in GetAll by default for admin users
				artists, err := repo.GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(artists).To(HaveLen(5)) // Including the missing artist

				// Search never returns missing artists (hardcoded behavior)
				results, err := repo.Search(ctx, "Missing Artist", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty())
			})
		})
	})

	Context("Regular User Operations", func() {
		var restrictedRepo model.ArtistRepository
		var restrictedCtx context.Context
		var unauthorizedUser model.User

		BeforeEach(func() {
			// Create a user without access to any libraries
			unauthorizedUser = model.User{ID: "restricted_user", UserName: "restricted", Name: "Restricted User", Email: "restricted@test.com", IsAdmin: false}

			// Create repository context for the unauthorized user
			restrictedCtx = request.WithUser(ctx, unauthorizedUser)
			restrictedRepo = newSQLStore(testDB()).Artist()
		})

		Describe("Library Access Restrictions", func() {
			It("CountAll returns 0 for users without library access", func() {
				count, err := restrictedRepo.CountAll(restrictedCtx)
				Expect(err).ToNot(HaveOccurred())
				Expect(count).To(Equal(int64(0)))
			})

			It("GetAll returns empty list for users without library access", func() {
				artists, err := restrictedRepo.GetAll(restrictedCtx)
				Expect(err).ToNot(HaveOccurred())
				Expect(artists).To(BeEmpty())
			})

			It("Exists returns false for existing artists when user has no library access", func() {
				// These artists exist in the DB but the user has no access to them
				exists, err := restrictedRepo.Exists(restrictedCtx, artistBeatles.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(exists).To(BeFalse())

				exists, err = restrictedRepo.Exists(restrictedCtx, artistKraftwerk.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(exists).To(BeFalse())
			})

			It("Get returns ErrNotFound for existing artists when user has no library access", func() {
				_, err := restrictedRepo.Get(restrictedCtx, artistBeatles.ID)
				Expect(err).To(Equal(model.ErrNotFound))

				_, err = restrictedRepo.Get(restrictedCtx, artistKraftwerk.ID)
				Expect(err).To(Equal(model.ErrNotFound))
			})

			It("Search returns empty results for users without library access", func() {
				results, err := restrictedRepo.Search(restrictedCtx, "Beatles", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty())

				results, err = restrictedRepo.Search(restrictedCtx, "Kraftwerk", model.QueryOptions{Max: 10})
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(BeEmpty())
			})

			It("GetIndex returns empty index for users without library access", func() {
				idx, err := restrictedRepo.GetIndex(restrictedCtx, false, []int{1})
				Expect(err).ToNot(HaveOccurred())
				Expect(idx).To(BeEmpty())
			})
		})

		Context("when user gains library access", func() {
			BeforeEach(func() {
				// Give the user access to library 1
				urCtx := request.WithUser(ctx, adminUser)
				ur := newSQLStore(testDB()).User()

				// First create the user if not exists
				err := ur.Put(urCtx, &unauthorizedUser)
				Expect(err).ToNot(HaveOccurred())

				// Then add library access
				err = ur.SetUserLibraries(urCtx, unauthorizedUser.ID, []int{1})
				Expect(err).ToNot(HaveOccurred())

				// Update the user object with the libraries to simulate middleware behavior
				libraries, err := ur.GetUserLibraries(urCtx, unauthorizedUser.ID)
				Expect(err).ToNot(HaveOccurred())
				unauthorizedUser.Libraries = libraries

				// Recreate repository context with updated user
				restrictedCtx = request.WithUser(ctx, unauthorizedUser)
				restrictedRepo = newSQLStore(testDB()).Artist()
			})

			AfterEach(func() {
				// Clean up: remove the user's library access
				urCtx := request.WithUser(ctx, adminUser)
				ur := newSQLStore(testDB()).User()
				_ = ur.SetUserLibraries(urCtx, unauthorizedUser.ID, []int{})
			})

			It("CountAll returns correct count after gaining access", func() {
				count, err := restrictedRepo.CountAll(restrictedCtx)
				Expect(err).ToNot(HaveOccurred())
				Expect(count).To(Equal(int64(4))) // Beatles, Kraftwerk, Seatbelts, and The Roots
			})

			It("GetAll returns artists after gaining access", func() {
				artists, err := restrictedRepo.GetAll(restrictedCtx)
				Expect(err).ToNot(HaveOccurred())
				Expect(artists).To(HaveLen(4))

				var names []string
				for _, artist := range artists {
					names = append(names, artist.Name)
				}
				Expect(names).To(ContainElements("The Beatles", "Kraftwerk", "シートベルツ", "The Roots"))
			})

			It("Exists returns true for accessible artists", func() {
				exists, err := restrictedRepo.Exists(restrictedCtx, artistBeatles.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(exists).To(BeTrue())

				exists, err = restrictedRepo.Exists(restrictedCtx, artistKraftwerk.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(exists).To(BeTrue())
			})

			It("GetIndex returns artists with proper library filtering", func() {
				// With valid library access, should see artists
				idx, err := restrictedRepo.GetIndex(restrictedCtx, false, []int{1})
				Expect(err).ToNot(HaveOccurred())
				Expect(idx).To(HaveLen(4))

				// With non-existent library ID, should see nothing (non-admin user)
				idx, err = restrictedRepo.GetIndex(restrictedCtx, false, []int{999})
				Expect(err).ToNot(HaveOccurred())
				Expect(idx).To(BeEmpty())
			})

			It("takes the unfiltered fast-path when the user can access every library", func() {
				// The fixture DB has a single library and the user was granted it, so it has access
				// to all libraries: search results must match what an admin sees.
				adminCtx := request.WithUser(ctx, adminUser)
				adminRepo := newSQLStore(testDB()).Artist()
				adminAll, err := adminRepo.Search(adminCtx, "", model.QueryOptions{Max: 1000})
				Expect(err).ToNot(HaveOccurred())

				userAll, err := restrictedRepo.Search(restrictedCtx, "", model.QueryOptions{Max: 1000})
				Expect(err).ToNot(HaveOccurred())

				ids := func(artists model.Artists) []string {
					out := make([]string, len(artists))
					for i, a := range artists {
						out[i] = a.ID
					}
					return out
				}
				Expect(ids(userAll)).To(Equal(ids(adminAll)))
				Expect(userAll).ToNot(BeEmpty())
			})

			It("detects all-library access regardless of result equivalence", func() {
				// userSeesAllLibraries drives the search fast-path for a non-admin: true when the
				// visible-library count reaches the DB total. Derive the total from the DB so the
				// assertion doesn't depend on how many libraries other specs left behind.
				raw := restrictedRepo.(*artistRepository) // context carries a non-admin user
				total, err := newSQLStore(testDB()).Library().CountAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(total).To(BeNumerically(">", 0))

				allLibs := make([]int, total)
				for i := range allLibs {
					allLibs[i] = i + 1
				}
				Expect(raw.userSeesAllLibraries(restrictedCtx, allLibs)).To(BeTrue())
				Expect(raw.userSeesAllLibraries(restrictedCtx, allLibs[:total-1])).To(BeFalse())
				Expect(raw.userSeesAllLibraries(restrictedCtx, []int{})).To(BeFalse())
			})
		})
	})

	Describe("Put", func() {
		It("keeps CreatedAt when updating an existing artist", func() {
			ctx = request.WithUser(ctx, adminUser)
			repo := newSQLStore(testDB()).Artist()
			original := time.Date(2019, 6, 1, 12, 0, 0, 0, time.UTC)
			artist := model.Artist{ID: "created-at-artist", Name: "Created At"}
			Expect(repo.Put(ctx, &artist)).To(Succeed())
			DeferCleanup(func() {
				_, _ = sqlb.Delete("artist").Where(sqlb.Eq{"id": artist.ID}).Exec(ctx, testDB())
			})
			_, err := sqlb.Update("artist").Set("created_at", original).Where(sqlb.Eq{"id": artist.ID}).Exec(ctx, testDB())
			Expect(err).ToNot(HaveOccurred())

			artist.Name = "Created At (renamed)"
			Expect(repo.Put(ctx, &artist)).To(Succeed())

			saved, err := sqlb.Select("name", "created_at").From("artist").Where(sqlb.Eq{"id": artist.ID}).
				One[struct {
				Name      string
				CreatedAt time.Time
			}](ctx, testDB())
			Expect(err).ToNot(HaveOccurred())
			Expect(saved.Name).To(Equal("Created At (renamed)"))
			Expect(saved.CreatedAt).To(BeTemporally("~", original, time.Second))
		})
	})

	Describe("purgeEmpty", func() {
		var repo *artistRepository
		var tmpDir string

		BeforeEach(func() {
			tmpDir = GinkgoT().TempDir()
			conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(tmpDir) })

			ctx = request.WithUser(ctx, adminUser)
			repo = newSQLStore(testDB()).Artist().(*artistRepository)
		})

		// Helper to create an artist image file on disk and return its path
		createImageFile := func(filename string) string {
			dir := filepath.Join(tmpDir, consts.ArtworkFolder, consts.EntityArtist)
			Expect(os.MkdirAll(dir, 0755)).To(Succeed())
			path := filepath.Join(dir, filename)
			Expect(os.WriteFile(path, []byte("fake image data"), 0600)).To(Succeed())
			return path
		}

		It("removes uploaded image files for purged artists", func() {
			// Create an orphan artist (not in album_artists) with an uploaded image
			orphanArtist := model.Artist{ID: "orphan-with-image", Name: "Orphan Artist", UploadedImage: "orphan-with-image_Orphan_Artist.jpg"}
			Expect(repo.Put(ctx, &orphanArtist)).To(Succeed())
			imgPath := createImageFile("orphan-with-image_Orphan_Artist.jpg")

			Expect(repo.purgeEmpty(ctx)).To(Succeed())

			// Artist should be gone from DB
			exists, err := repo.Exists(ctx, "orphan-with-image")
			Expect(err).ToNot(HaveOccurred())
			Expect(exists).To(BeFalse())

			// Image file should be removed from disk
			_, err = os.Stat(imgPath)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})

		It("handles missing image files gracefully", func() {
			// Artist has UploadedImage set but no actual file on disk
			orphanArtist := model.Artist{ID: "orphan-no-file", Name: "Ghost Image", UploadedImage: "orphan-no-file_Ghost_Image.jpg"}
			Expect(repo.Put(ctx, &orphanArtist)).To(Succeed())

			Expect(repo.purgeEmpty(ctx)).To(Succeed())

			// Artist should be gone from DB
			exists, err := repo.Exists(ctx, "orphan-no-file")
			Expect(err).ToNot(HaveOccurred())
			Expect(exists).To(BeFalse())
		})

		It("does not delete images for artists that are kept", func() {
			// Create an artist with an uploaded image AND an album_artists entry so it won't be purged
			keptArtist := model.Artist{ID: "kept-artist", Name: "Kept Artist", UploadedImage: "kept-artist_Kept_Artist.jpg"}
			Expect(repo.Put(ctx, &keptArtist)).To(Succeed())
			imgPath := createImageFile("kept-artist_Kept_Artist.jpg")

			// Insert an album_artists record to keep this artist from being purged
			_, err := repo.executeSQL(ctx, sqlb.Insert("album_artists").
				SetMap(map[sqlb.SQL]any{"album_id": "101", "artist_id": "kept-artist", "role": "artist", "sub_role": ""}))
			Expect(err).ToNot(HaveOccurred())

			DeferCleanup(func() {
				_, _ = repo.executeSQL(ctx, sqlb.Delete("album_artists").Where(sqlb.Eq{"artist_id": "kept-artist"}))
				_ = repo.delete(ctx, sqlb.Eq{"id": "kept-artist"})
			})

			Expect(repo.purgeEmpty(ctx)).To(Succeed())

			// Artist should still exist (check directly, bypassing library filter)
			ids, err := sqlb.Select("id").From("artist").Where(sqlb.Eq{"id": "kept-artist"}).Column[string](ctx, repo.db)
			Expect(err).ToNot(HaveOccurred())
			Expect(ids).To(HaveLen(1))

			// Image file should still be on disk
			_, err = os.Stat(imgPath)
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("RefreshStats", func() {
		var repo *artistRepository

		missing := func(id string) bool {
			vals, err := sqlb.Select("missing").From("artist").Where(sqlb.Eq{"id": id}).Column[bool](ctx, repo.db)
			Expect(err).ToNot(HaveOccurred())
			Expect(vals).To(HaveLen(1))
			return vals[0]
		}

		BeforeEach(func() {
			ctx = request.WithUser(ctx, adminUser)
			repo = newSQLStore(testDB()).Artist().(*artistRepository)
		})

		It("marks artists missing when the empty-stats cleanup drops their last library_artist row", func() {
			// A library_artist row with stats '{}' (no content) gets deleted by the cleanup,
			// which would orphan this non-missing artist.
			emptyArtist := model.Artist{ID: "refresh-empty", Name: "No Content Artist"}
			Expect(repo.Put(ctx, &emptyArtist)).To(Succeed())
			_, err := repo.executeSQL(ctx, sqlb.Insert("library_artist").
				SetMap(map[sqlb.SQL]any{"library_id": 1, "artist_id": emptyArtist.ID, "stats": "{}"}))
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() {
				_, _ = repo.executeSQL(ctx, sqlb.Delete("library_artist").Where(sqlb.Eq{"artist_id": emptyArtist.ID}))
				_ = repo.delete(ctx, sqlb.Eq{"id": emptyArtist.ID})
			})

			Expect(missing(emptyArtist.ID)).To(BeFalse())

			_, err = repo.RefreshStats(ctx, true)
			Expect(err).ToNot(HaveOccurred())

			Expect(missing(emptyArtist.ID)).To(BeTrue())
			orphanIDs, err := sqlb.Select("id").From("artist").
				Where(sqlb.Expr("missing = false")).
				Where(sqlb.Expr("id not in (select artist_id from library_artist)")).Column[string](ctx, repo.db)
			Expect(err).ToNot(HaveOccurred())
			Expect(orphanIDs).ToNot(ContainElement(emptyArtist.ID))
		})

		It("refreshes every artist while a library was never scanned", func() {
			lib := model.Library{Name: "Never Scanned Artists", Path: "/music/never-scanned-artists"}
			Expect(newSQLStore(repo.db).Library().Put(ctx, &lib)).To(Succeed())
			emptyArtist := model.Artist{ID: "refresh-never-scanned", Name: "Never Scanned Artist"}
			Expect(repo.Put(ctx, &emptyArtist)).To(Succeed())
			_, err := repo.executeSQL(ctx, sqlb.Insert("library_artist").
				SetMap(map[sqlb.SQL]any{"library_id": 1, "artist_id": emptyArtist.ID, "stats": "{}"}))
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() {
				_, _ = repo.executeSQL(ctx, sqlb.Delete("library_artist").Where(sqlb.Eq{"artist_id": emptyArtist.ID}))
				_ = repo.delete(ctx, sqlb.Eq{"id": emptyArtist.ID})
				_, _ = repo.executeSQL(ctx, sqlb.Delete("library").Where(sqlb.Eq{"id": lib.ID}))
			})

			_, err = repo.RefreshStats(ctx, false)
			Expect(err).ToNot(HaveOccurred())

			Expect(missing(emptyArtist.ID)).To(BeTrue())
		})

		It("heals a pre-existing orphan (no library_artist row) on a full refresh", func() {
			// A legacy orphan left by an older version: non-missing, with no library_artist row at
			// all. The cleanup deletes nothing for it, so a full refresh (allArtists) must still
			// reconcile it.
			legacyOrphan := model.Artist{ID: "refresh-legacy-orphan", Name: "Legacy Orphan"}
			Expect(repo.Put(ctx, &legacyOrphan)).To(Succeed())
			DeferCleanup(func() {
				_ = repo.delete(ctx, sqlb.Eq{"id": legacyOrphan.ID})
			})

			Expect(missing(legacyOrphan.ID)).To(BeFalse())

			_, err := repo.RefreshStats(ctx, true)
			Expect(err).ToNot(HaveOccurred())

			Expect(missing(legacyOrphan.ID)).To(BeTrue())
		})

		It("reads credited track sizes from the covering index during refresh", func() {
			tx, err := testDB().BeginTx(ctx, nil)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				Expect(tx.Rollback()).To(Succeed())
				_, err := testDB().ExecContext(ctx, "ANALYZE sqlite_schema")
				Expect(err).NotTo(HaveOccurred())
			})
			_, err = tx.ExecContext(ctx, "ANALYZE media_file; ANALYZE media_file_artists")
			Expect(err).NotTo(HaveOccurred())
			spy := &querySpy{DBTX: tx}
			_, err = newSQLStore(spy).Artist().RefreshStats(ctx, true)
			Expect(err).NotTo(HaveOccurred())
			i := slices.IndexFunc(spy.statements, func(s spiedStatement) bool {
				return strings.Contains(s.query, "UPDATE library_artist")
			})
			Expect(i).To(BeNumerically(">=", 0))
			stmt := spy.statements[i]
			plan, err := queryPlan(tx, stmt.query, stmt.args...)
			Expect(err).NotTo(HaveOccurred())
			Expect(plan).To(ContainElement(ContainSubstring("USING COVERING INDEX media_file_id_missing")))
		})

		Describe("when an artist has several credits on the same file", func() {
			var artist model.Artist

			credits := func(roles ...model.Role) model.Participants {
				p := model.Participants{}
				for _, role := range roles {
					p.Add(role, artist)
				}
				return p
			}

			putFile := func(id string, libID int, albumID string, size int64, participants model.Participants) {
				mf := model.MediaFile{ID: "refresh-multi-" + id, LibraryID: libID, AlbumID: albumID,
					Path: "/multi/" + id + ".mp3", Size: size, Participants: participants}
				Expect(newSQLStore(testDB()).MediaFile().Put(ctx, &mf)).To(Succeed())
			}

			refreshAndGet := func() *model.Artist {
				_, err := repo.RefreshStats(ctx, true)
				Expect(err).ToNot(HaveOccurred())
				got, err := repo.Get(ctx, artist.ID)
				Expect(err).ToNot(HaveOccurred())
				return got
			}

			BeforeEach(func() {
				artist = model.Artist{ID: "refresh-multi-role", Name: "Multi Role Artist"}
				Expect(createArtistWithLibrary(ctx, repo, &artist, 1)).To(Succeed())
				DeferCleanup(func() {
					_, _ = repo.executeSQL(ctx, sqlb.Delete("media_file").Where(sqlb.Like{"id": "refresh-multi-%"}))
					_, _ = repo.executeSQL(ctx, sqlb.Delete("library_artist").Where(sqlb.Eq{"artist_id": artist.ID}))
					_ = repo.delete(ctx, sqlb.Eq{"id": artist.ID})
				})
			})

			It("counts the file once in total and maincredit", func() {
				putFile("1", 1, "al-1", 1000, credits(model.RoleAlbumArtist, model.RoleArtist, model.RoleComposer))
				putFile("2", 1, "al-1", 300, credits(model.RoleArtist))

				got := refreshAndGet()
				Expect(got.Size).To(Equal(int64(1300)))
				Expect(got.SongCount).To(Equal(2))
				Expect(got.AlbumCount).To(Equal(1))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleMainCredit, model.ArtistStats{SongCount: 2, AlbumCount: 1, Size: 1300}))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleAlbumArtist, model.ArtistStats{SongCount: 1, AlbumCount: 1, Size: 1000}))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleArtist, model.ArtistStats{SongCount: 2, AlbumCount: 1, Size: 1300}))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleComposer, model.ArtistStats{SongCount: 1, AlbumCount: 1, Size: 1000}))
			})

			It("counts the file once for a role with several sub-roles", func() {
				p := model.Participants{}
				p.AddWithSubRole(model.RolePerformer, "guitar", artist)
				p.AddWithSubRole(model.RolePerformer, "vocals", artist)
				putFile("1", 1, "al-1", 1000, p)

				got := refreshAndGet()
				Expect(got.Size).To(Equal(int64(1000)))
				Expect(got.Stats).To(HaveKeyWithValue(model.RolePerformer, model.ArtistStats{SongCount: 1, AlbumCount: 1, Size: 1000}))
			})

			It("has no maincredit stats when the artist has no album artist or artist credits", func() {
				putFile("1", 1, "al-1", 1000, credits(model.RoleComposer, model.RoleLyricist))

				got := refreshAndGet()
				Expect(got.Size).To(Equal(int64(1000)))
				Expect(got.SongCount).To(Equal(1))
				Expect(got.Stats).ToNot(HaveKey(model.RoleMainCredit))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleComposer, model.ArtistStats{SongCount: 1, AlbumCount: 1, Size: 1000}))
			})

			It("leaves files and albums with only other credits out of maincredit", func() {
				putFile("1", 1, "al-1", 1000, credits(model.RoleArtist, model.RoleComposer))
				putFile("2", 1, "al-2", 300, credits(model.RoleComposer))

				got := refreshAndGet()
				Expect(got.Size).To(Equal(int64(1300)))
				Expect(got.AlbumCount).To(Equal(2))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleMainCredit, model.ArtistStats{SongCount: 1, AlbumCount: 1, Size: 1000}))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleComposer, model.ArtistStats{SongCount: 2, AlbumCount: 2, Size: 1300}))
			})

			It("counts every file for each artist credited on it, even when the files have the same size", func() {
				other := model.Artist{ID: "refresh-multi-other", Name: "Multi Role Guest"}
				Expect(createArtistWithLibrary(ctx, repo, &other, 1)).To(Succeed())
				DeferCleanup(func() {
					_, _ = repo.executeSQL(ctx, sqlb.Delete("library_artist").Where(sqlb.Eq{"artist_id": other.ID}))
					_ = repo.delete(ctx, sqlb.Eq{"id": other.ID})
				})
				p := credits(model.RoleAlbumArtist, model.RoleArtist)
				p.Add(model.RoleArtist, other)
				putFile("1", 1, "al-1", 1000, p)
				putFile("2", 1, "al-1", 1000, p)

				got := refreshAndGet()
				Expect(got.Size).To(Equal(int64(2000)))
				Expect(got.SongCount).To(Equal(2))
				guest, err := repo.Get(ctx, other.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(guest.Size).To(Equal(int64(2000)))
				Expect(guest.Stats).To(HaveKeyWithValue(model.RoleMainCredit, model.ArtistStats{SongCount: 2, AlbumCount: 1, Size: 2000}))
			})

			It("counts the file once in each library", func() {
				_, lib2, _ := restrictedFixture("refresh-multi")
				Expect(newSQLStore(testDB()).Library().AddArtist(ctx, lib2.ID, artist.ID)).To(Succeed())
				putFile("1", 1, "al-1", 1000, credits(model.RoleAlbumArtist, model.RoleArtist))
				putFile("2", lib2.ID, "al-2", 300, credits(model.RoleAlbumArtist, model.RoleArtist))

				got := refreshAndGet()
				Expect(got.Size).To(Equal(int64(1300)))
				Expect(got.Stats).To(HaveKeyWithValue(model.RoleMainCredit, model.ArtistStats{SongCount: 2, AlbumCount: 2, Size: 1300}))

				sizes, err := sqlb.Select("json_extract(stats, '$.total.s')").From("library_artist").
					Where(sqlb.Eq{"artist_id": artist.ID}).OrderBy("library_id").Column[int64](ctx, repo.db)
				Expect(err).ToNot(HaveOccurred())
				Expect(sizes).To(Equal([]int64{1000, 300}))
			})

			It("counts repeated tracks on an unnamed album without adding a named release", func() {
				unnamed := model.Album{ID: "refresh-unnamed", Name: consts.UnknownAlbum, LibraryID: 1}
				Expect(newSQLStore(testDB()).Album().Put(ctx, &unnamed)).To(Succeed())
				DeferCleanup(func() {
					_, _ = repo.executeSQL(ctx, sqlb.Delete("album").Where(sqlb.Eq{"id": unnamed.ID}))
				})
				putFile("named", 1, "al-1", 100, credits(model.RoleArtist))
				putFile("unnamed-1", 1, unnamed.ID, 200, credits(model.RoleArtist))
				putFile("unnamed-2", 1, unnamed.ID, 300, credits(model.RoleArtist))

				got := refreshAndGet()
				Expect(got.AlbumCount).To(Equal(2))
				stats, err := sqlb.Select("stats").From("library_artist").
					Where(sqlb.Eq{"artist_id": artist.ID, "library_id": 1}).Value[string](ctx, repo.db)
				Expect(err).NotTo(HaveOccurred())
				Expect(stats).To(MatchJSON(`{
					"artist": {"a":2,"r":1,"m":3,"s":600},
					"maincredit": {"a":2,"r":1,"m":3,"s":600},
					"total": {"a":2,"r":1,"m":3,"s":600}
				}`))
			})

			It("skips unchanged rows on a repeated refresh", func() {
				putFile("1", 1, "al-1", 1000, credits(model.RoleArtist))
				n, err := repo.RefreshStats(ctx, true)
				Expect(err).NotTo(HaveOccurred())
				Expect(n).To(BeNumerically(">", 0))

				n, err = repo.RefreshStats(ctx, true)
				Expect(err).NotTo(HaveOccurred())
				Expect(n).To(BeZero())
			})

			It("refreshes only artists changed since the last scan", func() {
				putFile("1", 1, "al-1", 1000, credits(model.RoleAlbumArtist, model.RoleArtist))
				tx, err := testDB().BeginTx(ctx, nil)
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(func() { Expect(tx.Rollback()).To(Succeed()) })
				artists := newSQLStore(tx).Artist()
				other := model.Artist{ID: "refresh-untouched", Name: "Untouched"}
				Expect(artists.Put(ctx, &other)).To(Succeed())
				const cached = `{"total":{"a":1,"r":1,"m":1,"s":99}}`
				_, err = sqlb.Insert("library_artist").Columns("library_id", "artist_id", "stats").
					Values(1, other.ID, cached).Exec(ctx, tx)
				Expect(err).NotTo(HaveOccurred())

				scanned := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
				_, err = sqlb.Update("library").Set("last_scan_at", scanned).Exec(ctx, tx)
				Expect(err).NotTo(HaveOccurred())
				_, err = sqlb.Update("artist").Set("updated_at", scanned).Exec(ctx, tx)
				Expect(err).NotTo(HaveOccurred())
				_, err = sqlb.Update("artist").Set("updated_at", scanned.Add(time.Second)).
					Where(sqlb.Eq{"id": artist.ID}).Exec(ctx, tx)
				Expect(err).NotTo(HaveOccurred())

				n, err := artists.RefreshStats(ctx, false)
				Expect(err).NotTo(HaveOccurred())
				Expect(n).To(Equal(int64(1)))
				got, err := artists.Get(ctx, artist.ID)
				Expect(err).NotTo(HaveOccurred())
				Expect(got.Size).To(Equal(int64(1000)))
				stats, err := sqlb.Select("stats").From("library_artist").
					Where(sqlb.Eq{"artist_id": other.ID}).Value[string](ctx, tx)
				Expect(err).NotTo(HaveOccurred())
				Expect(stats).To(Equal(cached))
			})
		})
	})
})

func indexKeys(idx model.ArtistIndexes) []string {
	var keys []string
	for _, i := range idx {
		for _, a := range i.Artists {
			keys = append(keys, i.ID+":"+a.Name)
		}
	}
	return keys
}

// Helper function to create an artist with proper library association.
// This ensures test artists always have library_artist associations to avoid orphaned artists in tests.
func createArtistWithLibrary(ctx context.Context, repo model.ArtistRepository, artist *model.Artist, libraryID int) error {
	err := repo.Put(ctx, artist)
	if err != nil {
		return err
	}

	// Add the artist to the specified library
	lr := newSQLStore(testDB()).Library()
	return lr.AddArtist(request.WithUser(ctx, adminUser), libraryID, artist.ID)
}
