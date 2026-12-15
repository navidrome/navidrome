package persistence

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("TagRepository", func() {
	var repo model.TagRepository
	var restRepo rest.Repository[model.Tag]
	var ctx context.Context

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), model.User{ID: "userid", UserName: "johndoe", IsAdmin: true})
		tagRepo := newSQLStore(testDB()).Tag()
		repo = tagRepo
		restRepo = tagRepo

		// Clean the database before each test to ensure isolation
		db := testDB()
		_, err := sqlb.Expr("DELETE FROM tag").Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())
		_, err = sqlb.Expr("DELETE FROM library_tag").Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())

		// Ensure library 1 exists (if it doesn't already)
		_, err = sqlb.Expr("INSERT OR IGNORE INTO library (id, name, path, default_new_users) VALUES (1, 'Test Library', '/test', true)").Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())

		// Ensure the admin user has access to library 1
		_, err = sqlb.Expr("INSERT OR IGNORE INTO user_library (user_id, library_id) VALUES ('userid', 1)").Exec(ctx, db)
		Expect(err).ToNot(HaveOccurred())

		// Add comprehensive test data that covers all test scenarios
		newTag := func(name, value string) model.Tag {
			return model.Tag{ID: id.NewTagID(name, value), TagName: model.TagName(name), TagValue: value}
		}

		err = repo.Add(ctx, 1,
			// Genre tags
			newTag("genre", "rock"),
			newTag("genre", "pop"),
			newTag("genre", "jazz"),
			newTag("genre", "electronic"),
			newTag("genre", "classical"),
			newTag("genre", "ambient"),
			newTag("genre", "techno"),
			newTag("genre", "house"),
			newTag("genre", "trance"),
			newTag("genre", "Alternative Rock"),
			newTag("genre", "Blues"),
			newTag("genre", "Country"),
			// Mood tags
			newTag("mood", "happy"),
			newTag("mood", "sad"),
			newTag("mood", "energetic"),
			newTag("mood", "calm"),
			// Other tag types
			newTag("instrument", "guitar"),
			newTag("instrument", "piano"),
			newTag("decade", "1980s"),
			newTag("decade", "1990s"),
		)
		Expect(err).ToNot(HaveOccurred())
	})

	Describe("Add", func() {
		It("should handle adding new tags", func() {
			newTag := model.Tag{
				ID:       id.NewTagID("genre", "experimental"),
				TagName:  "genre",
				TagValue: "experimental",
			}

			err := repo.Add(ctx, 1, newTag)
			Expect(err).ToNot(HaveOccurred())

			// Verify tag was added
			resultTag, err := restRepo.Read(ctx, newTag.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(resultTag.TagValue).To(Equal("experimental"))

			// Check count increased
			count, err := restRepo.Count(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(count).To(Equal(int64(21))) // 20 from dataset + 1 new
		})

		It("should handle duplicate tags gracefully", func() {
			// Try to add a duplicate tag
			duplicateTag := model.Tag{
				ID:       id.NewTagID("genre", "rock"), // This already exists
				TagName:  "genre",
				TagValue: "rock",
			}

			count, err := restRepo.Count(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(count).To(Equal(int64(20))) // Still 20 tags

			err = repo.Add(ctx, 1, duplicateTag)
			Expect(err).ToNot(HaveOccurred()) // Should not error

			// Count should remain the same
			count, err = restRepo.Count(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(count).To(Equal(int64(20))) // Still 20 tags
		})
	})

	Describe("UpdateCounts", func() {
		It("should handle albums and media files with non-existent tag IDs in JSON gracefully", func() {
			// Regression test for foreign key constraint error
			db := testDB()
			badTags := func(value string) string {
				return `{"genre":[{"id":"` + id.NewTagID("genre", value) + `","value":"` + value + `"}]}`
			}
			_, err := sqlb.Expr("INSERT INTO album (id, name, library_id, tags) VALUES (?, ?, ?, ?)", "test-album-bad-tags", "Album With Bad Tags", 1, badTags("nonexistent-genre")).Exec(ctx, db)
			Expect(err).ToNot(HaveOccurred())
			_, err = sqlb.Expr("INSERT INTO media_file (id, title, library_id, tags) VALUES (?, ?, ?, ?)", "test-media-bad-tags", "Media File With Bad Tags", 1, badTags("another-nonexistent-genre")).Exec(ctx, db)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() {
				_, _ = sqlb.Expr("DELETE FROM album WHERE id = ?", "test-album-bad-tags").Exec(ctx, db)
				_, _ = sqlb.Expr("DELETE FROM media_file WHERE id = ?", "test-media-bad-tags").Exec(ctx, db)
			})

			Expect(repo.UpdateCounts(ctx)).To(Succeed())
		})
	})

	It("backfills only newly browsable tags except genre, removes tags no longer browsable, and keeps going past a failing tag", func() {
		tx, err := testDB().BeginTx(ctx, nil)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(func() { _ = tx.Rollback() })
		repo = newSQLStore(tx).Tag()
		exec := func(query string) {
			GinkgoHelper()
			_, err := tx.ExecContext(ctx, query)
			Expect(err).ToNot(HaveOccurred())
		}
		values := func() []string {
			GinkgoHelper()
			rows, err := sqlb.Expr("SELECT tag_value FROM browse_tag_value").Column[string](ctx, tx)
			Expect(err).ToNot(HaveOccurred())
			return rows
		}
		mappings := model.TagMappings()
		saved := maps.Clone(mappings)
		DeferCleanup(func() { maps.Copy(mappings, saved) })
		browsable := func(names ...model.TagName) {
			for name, c := range mappings {
				c.Browsable = slices.Contains(names, name)
				mappings[name] = c
			}
		}

		insert := func(trackID string, missing bool, tags model.Tags) {
			GinkgoHelper()
			stored, err := marshalTags(tags)
			Expect(err).ToNot(HaveOccurred())
			_, err = sqlb.Expr("INSERT INTO media_file (id, path, missing, tags) VALUES (?, ?, ?, ?)", trackID, trackID, missing, stored).Exec(ctx, tx)
			Expect(err).ToNot(HaveOccurred())
		}

		insert("a", false, model.Tags{"mood": {"calm", "calm"}, "isrc": {"EX1"}, "genre": {"rock"}})
		insert("b", false, model.Tags{"mood": {"CALM"}, "isrc": {"EX2"}})
		insert("c", true, model.Tags{"mood": {"missing"}})
		Expect(values()).To(BeEmpty())
		browsable(model.TagMood, model.TagGenre)
		Expect(repo.SyncBrowsableTags(ctx)).To(Succeed())
		counts, err := sqlb.Select("id || ':' || track_count").From("browse_tag_value").Column[string](ctx, tx)
		Expect(err).ToNot(HaveOccurred())
		Expect(counts).To(ConsistOf(id.NewTagID("mood", "calm") + ":2"))
		exec("DELETE FROM media_file WHERE id = 'a'")
		Expect(values()).To(ConsistOf("CALM"))

		exec(`CREATE TRIGGER keep_mood BEFORE DELETE ON browse_tag_value WHEN OLD.tag_name = 'mood'
			BEGIN SELECT RAISE(ABORT, 'unchanged mood was deleted'); END`)
		browsable(model.TagISRC, model.TagMood)
		Expect(repo.SyncBrowsableTags(ctx)).To(Succeed())
		Expect(values()).To(ConsistOf("CALM", "EX2"))
		exec("DROP TRIGGER keep_mood")
		browsable(model.TagISRC)
		Expect(repo.SyncBrowsableTags(ctx)).To(Succeed())
		insert("d", false, model.Tags{"mood": {"bright"}})
		Expect(values()).To(ConsistOf("EX2"))

		insert("e", false, model.Tags{"language": {"eng"}})
		exec(`CREATE TRIGGER fail_language BEFORE INSERT ON browse_tag WHEN NEW.name = 'language'
			BEGIN SELECT RAISE(ABORT, 'language failed'); END`)
		browsable(model.TagISRC, model.TagMood, "language")
		Expect(repo.SyncBrowsableTags(ctx)).To(MatchError(ContainSubstring("indexing tag language")))
		Expect(values()).To(ConsistOf("EX2", "CALM", "bright"))
	})

	Describe("ListValues", func() {
		var store *SQLStore

		BeforeEach(func() {
			tx, err := testDB().BeginTx(ctx, nil)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() { _ = tx.Rollback() })
			store = newSQLStore(tx)
			repo = store.Tag()
			Expect(repo.SyncBrowsableTags(ctx)).To(Succeed())
			_, err = sqlb.Expr("INSERT INTO library (id, name, path) VALUES (987, 'Tag Values', '/tag-values')").Exec(ctx, tx)
			Expect(err).ToNot(HaveOccurred())
			Expect(store.User().SetUserLibraries(ctx, regularUser.ID, []int{1})).To(Succeed())

			for _, track := range []model.MediaFile{
				{ID: "tag-visible", LibraryID: 1, Tags: model.Tags{
					"genre": {"rock", "Country", "ambient", "Blues", "house"},
					"mood":  {"happy", "calm"},
				}},
				{ID: "tag-hidden", LibraryID: 987, Tags: model.Tags{"genre": {"rock", "jazz"}, "mood": {"sad"}}},
				{ID: "tag-missing", LibraryID: 1, Missing: true, Tags: model.Tags{"genre": {"pop"}, "mood": {"energetic"}}},
			} {
				track.Path = track.ID + ".mp3"
				Expect(repo.Add(ctx, track.LibraryID, track.Tags.FlattenAll()...)).To(Succeed())
				Expect(store.MediaFile().Put(ctx, &track)).To(Succeed())
			}
		})

		It("lists each genre once across libraries in case-insensitive order, excluding missing and unused genres", func() {
			tags, total, err := repo.ListValues(ctx, model.TagGenre, model.TagValueOptions{})
			Expect(err).ToNot(HaveOccurred())
			Expect(total).To(Equal(int64(6)))
			Expect(tags).To(Equal(model.TagList{
				model.NewTag("genre", "ambient"), model.NewTag("genre", "Blues"),
				model.NewTag("genre", "Country"), model.NewTag("genre", "house"),
				model.NewTag("genre", "jazz"), model.NewTag("genre", "rock"),
			}))
		})

		It("filters genre IDs by library access before counting and paging in descending order", func() {
			opts := model.TagValueOptions{
				IDs: []string{
					id.NewTagID("genre", "jazz"), id.NewTagID("genre", "Country"), id.NewTagID("genre", "rock"),
					id.NewTagID("genre", "house"), id.NewTagID("genre", "Blues"),
				},
				Offset: 1, Limit: 1, Descending: true,
			}
			tags, total, err := repo.ListValues(request.WithUser(ctx, regularUser), model.TagGenre, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(total).To(Equal(int64(4)))
			Expect(tags).To(Equal(model.TagList{model.NewTag("genre", "house")}))
		})

		It("lists only moods on accessible, non-missing tracks even when library_tag still contains the others", func() {
			tags, total, err := repo.ListValues(request.WithUser(ctx, regularUser), model.TagMood, model.TagValueOptions{})
			Expect(err).ToNot(HaveOccurred())
			Expect(total).To(Equal(int64(2)))
			Expect(tags).To(Equal(model.TagList{model.NewTag("mood", "calm"), model.NewTag("mood", "happy")}))
		})

		It("keeps a shared value until its last visible track is edited, missing or deleted", func() {
			tracks := store.MediaFile()
			a := model.MediaFile{ID: "a", Path: "a.mp3", LibraryID: 1, Tags: model.Tags{"grouping": {"A", "A", "B"}}}
			b := model.MediaFile{ID: "b", Path: "b.mp3", LibraryID: 1, Tags: model.Tags{"grouping": {"A"}}}
			expectGroups := func(names ...string) {
				GinkgoHelper()
				groups, total, err := repo.ListValues(ctx, model.TagGrouping, model.TagValueOptions{})
				Expect(err).ToNot(HaveOccurred())
				Expect(total).To(Equal(int64(len(names))))
				for i, name := range names {
					Expect(groups[i].TagValue).To(Equal(name))
					Expect(groups[i].ID).To(Equal(id.NewTagID("grouping", name)))
				}
			}
			Expect(tracks.Put(ctx, &a)).To(Succeed())
			Expect(tracks.Put(ctx, &b)).To(Succeed())
			expectGroups("A", "B")
			a.Tags = model.Tags{"grouping": {"C"}}
			Expect(tracks.Put(ctx, &a)).To(Succeed())
			expectGroups("A", "C")
			Expect(tracks.MarkMissing(ctx, true, &b)).To(Succeed())
			expectGroups("C")
			Expect(tracks.MarkMissing(ctx, false, &b)).To(Succeed())
			expectGroups("A", "C")
			Expect(tracks.Delete(ctx, a.ID)).To(Succeed())
			expectGroups("A")
			Expect(tracks.Delete(ctx, b.ID)).To(Succeed())
			expectGroups()
		})

		It("moves values between library grants without duplicating a shared value", func() {
			track := model.MediaFile{ID: "move", Path: "move.mp3", LibraryID: 1, Tags: model.Tags{"mood": {"sad", "bright"}}}
			Expect(store.MediaFile().Put(ctx, &track)).To(Succeed())
			restricted := request.WithUser(ctx, regularUser)
			moods := func(user context.Context) model.TagList {
				GinkgoHelper()
				values, _, err := repo.ListValues(user, model.TagMood, model.TagValueOptions{})
				Expect(err).ToNot(HaveOccurred())
				return values
			}
			Expect(moods(restricted)).To(ContainElement(HaveField("TagValue", "bright")))
			Expect(moods(ctx)).To(HaveLen(4))
			track.LibraryID = 987
			Expect(store.MediaFile().Put(ctx, &track)).To(Succeed())
			Expect(moods(restricted)).To(Equal(model.TagList{model.NewTag("mood", "calm"), model.NewTag("mood", "happy")}))
			Expect(store.User().SetUserLibraries(ctx, regularUser.ID, []int{987})).To(Succeed())
			Expect(moods(restricted)).To(Equal(model.TagList{model.NewTag("mood", "bright"), model.NewTag("mood", "sad")}))
		})

		It("lists case variants of a value once, under its stored id, until the last variant is gone", func() {
			tracks := store.MediaFile()
			for _, t := range []model.MediaFile{
				{ID: "variant-a", Path: "variant-a.mp3", LibraryID: 1, Tags: model.Tags{"mood": {"CALM"}}},
				{ID: "variant-b", Path: "variant-b.mp3", LibraryID: 987, Tags: model.Tags{"mood": {"Calm"}}},
			} {
				Expect(tracks.Put(ctx, &t)).To(Succeed())
			}
			calm := func() model.TagList {
				GinkgoHelper()
				values, total, err := repo.ListValues(ctx, model.TagMood, model.TagValueOptions{IDs: []string{id.NewTagID("mood", "calm")}})
				Expect(err).ToNot(HaveOccurred())
				Expect(total).To(Equal(int64(len(values))))
				return values
			}
			Expect(calm()).To(ConsistOf(SatisfyAll(HaveField("ID", id.NewTagID("mood", "calm")), HaveField("TagValue", "CALM"))))
			Expect(tracks.Delete(ctx, "tag-visible")).To(Succeed())
			Expect(tracks.Delete(ctx, "variant-a")).To(Succeed())
			Expect(calm()).To(HaveLen(1))
			Expect(tracks.Delete(ctx, "variant-b")).To(Succeed())
			Expect(calm()).To(BeEmpty())
		})

		It("keeps the filtered total when the offset is past the last value", func() {
			opts := model.TagValueOptions{IDs: []string{id.NewTagID("mood", "happy")}, Offset: 2, Limit: 1}
			tags, total, err := repo.ListValues(ctx, model.TagMood, opts)
			Expect(err).ToNot(HaveOccurred())
			Expect(tags).To(BeEmpty())
			Expect(total).To(Equal(int64(1)))
		})
	})

	Describe("Read", func() {
		It("should return existing tag", func() {
			rockID := id.NewTagID("genre", "rock")
			resultTag, err := restRepo.Read(ctx, rockID)
			Expect(err).ToNot(HaveOccurred())
			Expect(resultTag.ID).To(Equal(rockID))
			Expect(resultTag.TagName).To(Equal(model.TagName("genre")))
			Expect(resultTag.TagValue).To(Equal("rock"))
		})

		It("should return error for non-existent tag", func() {
			_, err := restRepo.Read(ctx, "non-existent-id")
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("ReadAll", func() {
		It("should filter tags by partial value correctly", func() {
			options := rest.QueryOptions{
				Filters: map[string]any{"name": "%rock%"}, // Tags containing 'rock'
			}
			tags, err := restRepo.ReadAll(ctx, options)
			Expect(err).ToNot(HaveOccurred())
			Expect(tags).To(HaveLen(2)) // "rock" and "Alternative Rock"

			// Verify all returned tags contain 'rock' in their value
			for _, tag := range tags {
				Expect(strings.ToLower(tag.TagValue)).To(ContainSubstring("rock"))
			}
		})

		It("should sort tags by value ascending", func() {
			options := rest.QueryOptions{
				Filters: map[string]any{"name": "%r%"}, // Tags containing 'r'
				Sort:    "name",
				Order:   "asc",
			}
			tags, err := restRepo.ReadAll(ctx, options)
			Expect(err).ToNot(HaveOccurred())
			Expect(tags).To(HaveLen(7))

			Expect(slices.IsSortedFunc(tags, func(a, b model.Tag) int {
				return strings.Compare(strings.ToLower(a.TagValue), strings.ToLower(b.TagValue))
			})).To(BeTrue())
		})
	})
})
