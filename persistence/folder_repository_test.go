package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("FolderRepository", func() {
	var repo model.FolderRepository
	var ctx context.Context
	var conn *sql.DB
	var testLib, otherLib model.Library

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), model.User{ID: "userid"})
		conn = testDB()
		repo = newSQLStore(conn).Folder()

		// Use existing library ID 1 from test fixtures
		libRepo := newSQLStore(conn).Library()
		lib, err := libRepo.Get(ctx, 1)
		Expect(err).ToNot(HaveOccurred())
		testLib = *lib

		// Create a second library with its own folder to verify isolation
		otherLib = model.Library{Name: "Other Library", Path: "/other/path"}
		Expect(libRepo.Put(ctx, &otherLib)).To(Succeed())
	})

	AfterEach(func() {
		// Clean up only test folders created by our tests (paths starting with "Test")
		// This prevents interference with fixture data needed by other tests
		_, _ = sqlb.Expr("DELETE FROM folder WHERE library_id = 1 AND path LIKE 'Test%'").Exec(ctx, conn)
		_, _ = sqlb.Expr("DELETE FROM library WHERE id = ?", otherLib.ID).Exec(ctx, conn)
	})

	Describe("folderSubtreeFilter", func() {
		var parent, child, grandchild, other *model.Folder

		matching := func(paths ...string) []string {
			GinkgoHelper()
			folders, err := repo.GetAll(ctx, model.QueryOptions{Filters: folderSubtreeFilter(testLib, paths)})
			Expect(err).ToNot(HaveOccurred())
			return slice.Map(folders, func(f model.Folder) string { return f.ID })
		}

		BeforeEach(func() {
			parent = model.NewFolder(testLib, "TestSubtree")
			child = model.NewFolder(testLib, "TestSubtree/Child")
			grandchild = model.NewFolder(testLib, "TestSubtree/Child/Grandchild")
			other = model.NewFolder(testLib, "TestSubtreeOther")
			for _, f := range []*model.Folder{parent, child, grandchild, other} {
				Expect(repo.Put(ctx, f)).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = sqlb.Expr("DELETE FROM folder WHERE name LIKE 'TestSubtree%' OR path LIKE 'TestSubtree%'").Exec(ctx, conn)
			})
		})

		It("matches a folder and all its descendants", func() {
			Expect(matching("TestSubtree")).To(ConsistOf(parent.ID, child.ID, grandchild.ID))
		})

		It("matches the descendants of a nested slash-form path", func() {
			Expect(matching("TestSubtree/Child")).To(ConsistOf(child.ID, grandchild.ID))
		})

		It("matches the whole library for the root path", func() {
			Expect(matching(".")).To(ContainElements(parent.ID, child.ID, grandchild.ID, other.ID))
		})
	})

	Describe("Put", func() {
		It("keeps CreatedAt when updating an existing folder", func() {
			original := time.Date(2019, 6, 1, 12, 0, 0, 0, time.UTC)
			f := model.NewFolder(testLib, "TestCreatedAt/Album")
			f.CreatedAt = original
			Expect(repo.Put(ctx, f)).To(Succeed())

			f.CreatedAt = time.Now()
			f.Hash = "changed"
			Expect(repo.Put(ctx, f)).To(Succeed())

			saved, err := repo.Get(ctx, f.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(saved.Hash).To(Equal("changed"))
			Expect(saved.CreatedAt).To(BeTemporally("~", original, time.Second))
		})
	})

	Describe("LyricsFiles", func() {
		get := func(f *model.Folder) map[string]model.LyricsTiming {
			GinkgoHelper()
			Expect(repo.Put(ctx, f)).To(Succeed())
			res, err := repo.Get(ctx, f.ID)
			Expect(err).ToNot(HaveOccurred())
			return res.LyricsFiles
		}

		It("persists the lyrics files with their timing", func() {
			f := model.NewFolder(testLib, "TestLyrics/Album")
			Expect(get(f)).To(BeEmpty())
			Expect(get(f)).ToNot(BeNil())

			f.LyricsFiles = map[string]model.LyricsTiming{"01.lrc": model.LyricsTimingLine, "02.txt": ""}
			Expect(get(f)).To(Equal(map[string]model.LyricsTiming{"01.lrc": "line", "02.txt": ""}))
		})

		It("keeps nil for folders not scanned for lyrics files", func() {
			f := model.NewFolder(testLib, "TestLyrics/Legacy")
			f.LyricsFiles = nil
			Expect(get(f)).To(BeNil())
		})
	})

	Describe("GetFolderUpdateInfo", func() {
		Context("with no target paths", func() {
			It("returns all folders in the library", func() {
				// Create test folders with unique names to avoid conflicts
				folder1 := model.NewFolder(testLib, "TestGetLastUpdates/Folder1")
				folder2 := model.NewFolder(testLib, "TestGetLastUpdates/Folder2")

				err := repo.Put(ctx, folder1)
				Expect(err).ToNot(HaveOccurred())
				err = repo.Put(ctx, folder2)
				Expect(err).ToNot(HaveOccurred())

				otherFolder := model.NewFolder(otherLib, "TestOtherLib/Folder")
				err = repo.Put(ctx, otherFolder)
				Expect(err).ToNot(HaveOccurred())

				// Query all folders (no target paths) - should only return folders from testLib
				results, err := repo.GetFolderUpdateInfo(ctx, testLib)
				Expect(err).ToNot(HaveOccurred())
				// Should include folders from testLib
				Expect(results).To(HaveKey(folder1.ID))
				Expect(results).To(HaveKey(folder2.ID))
				// Should NOT include folders from other library
				Expect(results).ToNot(HaveKey(otherFolder.ID))
			})
		})

		Context("with specific target paths", func() {
			It("returns folder info for existing folders", func() {
				// Create test folders with unique names
				folder1 := model.NewFolder(testLib, "TestSpecific/Rock")
				folder2 := model.NewFolder(testLib, "TestSpecific/Jazz")
				folder3 := model.NewFolder(testLib, "TestSpecific/Classical")

				err := repo.Put(ctx, folder1)
				Expect(err).ToNot(HaveOccurred())
				err = repo.Put(ctx, folder2)
				Expect(err).ToNot(HaveOccurred())
				err = repo.Put(ctx, folder3)
				Expect(err).ToNot(HaveOccurred())

				// Query specific paths
				results, err := repo.GetFolderUpdateInfo(ctx, testLib, "TestSpecific/Rock", "TestSpecific/Classical")
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(2))

				// Verify folder IDs are in results
				Expect(results).To(HaveKey(folder1.ID))
				Expect(results).To(HaveKey(folder3.ID))
				Expect(results).ToNot(HaveKey(folder2.ID))

				// Verify update info is populated
				Expect(results[folder1.ID].UpdatedAt).ToNot(BeZero())
				Expect(results[folder1.ID].Hash).To(Equal(folder1.Hash))
			})

			DescribeTable("matches literal scan targets", func(target, sibling string) {
				child := model.NewFolder(testLib, "TestLiteral/"+target+"/sub/deep")
				other := model.NewFolder(testLib, "TestLiteral/"+sibling+"/sub/deep")
				Expect(repo.Put(ctx, child)).To(Succeed())
				Expect(repo.Put(ctx, other)).To(Succeed())
				results, err := repo.GetFolderUpdateInfo(ctx, testLib, "TestLiteral/"+target)
				Expect(err).NotTo(HaveOccurred())
				Expect(results).To(HaveKey(child.ID))
				Expect(results).NotTo(HaveKey(other.ID))
			}, Entry("underscore", "A_B", "AXB"), Entry("percent", "A%B", "AxyzB"), Entry("case", "Album", "ALBUM"))

			It("includes all child folders when querying parent", func() {
				// Create a parent folder with multiple children
				parent := model.NewFolder(testLib, "TestParent/Music")
				child1 := model.NewFolder(testLib, "TestParent/Music/Rock/Queen")
				child2 := model.NewFolder(testLib, "TestParent/Music/Jazz")
				otherParent := model.NewFolder(testLib, "TestParent2/Music/Jazz")

				Expect(repo.Put(ctx, parent)).To(Succeed())
				Expect(repo.Put(ctx, child1)).To(Succeed())
				Expect(repo.Put(ctx, child2)).To(Succeed())

				// Query the parent folder - should return parent and all children
				results, err := repo.GetFolderUpdateInfo(ctx, testLib, "TestParent/Music")
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(3))
				Expect(results).To(HaveKey(parent.ID))
				Expect(results).To(HaveKey(child1.ID))
				Expect(results).To(HaveKey(child2.ID))
				Expect(results).ToNot(HaveKey(otherParent.ID))
			})

			It("excludes children from other libraries", func() {
				// Create parent in testLib
				parent := model.NewFolder(testLib, "TestIsolation/Parent")
				child := model.NewFolder(testLib, "TestIsolation/Parent/Child")

				Expect(repo.Put(ctx, parent)).To(Succeed())
				Expect(repo.Put(ctx, child)).To(Succeed())

				// Create similar path in other library
				otherParent := model.NewFolder(otherLib, "TestIsolation/Parent")
				otherChild := model.NewFolder(otherLib, "TestIsolation/Parent/Child")

				Expect(repo.Put(ctx, otherParent)).To(Succeed())
				Expect(repo.Put(ctx, otherChild)).To(Succeed())

				// Query should only return folders from testLib
				results, err := repo.GetFolderUpdateInfo(ctx, testLib, "TestIsolation/Parent")
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(2))
				Expect(results).To(HaveKey(parent.ID))
				Expect(results).To(HaveKey(child.ID))
				Expect(results).ToNot(HaveKey(otherParent.ID))
				Expect(results).ToNot(HaveKey(otherChild.ID))
			})

			It("excludes missing children when querying parent", func() {
				// Create parent and children, mark one as missing
				parent := model.NewFolder(testLib, "TestMissingChild/Parent")
				child1 := model.NewFolder(testLib, "TestMissingChild/Parent/Child1")
				child2 := model.NewFolder(testLib, "TestMissingChild/Parent/Child2")
				child2.Missing = true

				Expect(repo.Put(ctx, parent)).To(Succeed())
				Expect(repo.Put(ctx, child1)).To(Succeed())
				Expect(repo.Put(ctx, child2)).To(Succeed())

				// Query parent - should only return parent and non-missing child
				results, err := repo.GetFolderUpdateInfo(ctx, testLib, "TestMissingChild/Parent")
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(2))
				Expect(results).To(HaveKey(parent.ID))
				Expect(results).To(HaveKey(child1.ID))
				Expect(results).ToNot(HaveKey(child2.ID))
			})

			It("handles mix of existing and non-existing target paths", func() {
				// Create folders for one path but not the other
				existingParent := model.NewFolder(testLib, "TestMixed/Exists")
				existingChild := model.NewFolder(testLib, "TestMixed/Exists/Child")

				Expect(repo.Put(ctx, existingParent)).To(Succeed())
				Expect(repo.Put(ctx, existingChild)).To(Succeed())

				// Query both existing and non-existing paths
				results, err := repo.GetFolderUpdateInfo(ctx, testLib, "TestMixed/Exists", "TestMixed/DoesNotExist")
				Expect(err).ToNot(HaveOccurred())
				Expect(results).To(HaveLen(2))
				Expect(results).To(HaveKey(existingParent.ID))
				Expect(results).To(HaveKey(existingChild.ID))
			})

			It("handles empty folder path as root", func() {
				Expect(repo.Put(ctx, model.NewFolder(testLib, "TestRoot/Folder"))).To(Succeed())
				all, err := repo.GetFolderUpdateInfo(ctx, testLib)
				Expect(err).ToNot(HaveOccurred())
				Expect(all).ToNot(BeEmpty())

				Expect(repo.GetFolderUpdateInfo(ctx, testLib, "TestNotThere", "")).To(Equal(all))
			})
		})
	})

	Describe("HasAudioOutsideFolders", func() {
		var albumRoot, disc1, disc2 *model.Folder

		// TestHasAudio/Album/
		// ├── CD1/   (audio, belongs to the album)
		// └── CD2/   (audio, belongs to the album)
		BeforeEach(func() {
			albumRoot = model.NewFolder(testLib, "TestHasAudio/Album")
			disc1 = model.NewFolder(testLib, "TestHasAudio/Album/CD1")
			disc1.NumAudioFiles = 5
			disc2 = model.NewFolder(testLib, "TestHasAudio/Album/CD2")
			disc2.NumAudioFiles = 5
			for _, f := range []*model.Folder{albumRoot, disc1, disc2} {
				Expect(repo.Put(ctx, f)).To(Succeed())
			}
		})

		It("returns false when all audio under the parent belongs to the given folders", func() {
			Expect(repo.HasAudioOutsideFolders(ctx, *albumRoot, []string{disc1.ID, disc2.ID})).To(BeFalse())
		})

		It("returns true when another folder under the parent has audio", func() {
			bonus := model.NewFolder(testLib, "TestHasAudio/Album/Bonus")
			bonus.NumAudioFiles = 1
			Expect(repo.Put(ctx, bonus)).To(Succeed())

			Expect(repo.HasAudioOutsideFolders(ctx, *albumRoot, []string{disc1.ID, disc2.ID})).To(BeTrue())
		})

		It("returns true when the parent itself contains audio files", func() {
			albumRoot.NumAudioFiles = 2

			Expect(repo.HasAudioOutsideFolders(ctx, *albumRoot, []string{disc1.ID, disc2.ID})).To(BeTrue())
		})

		It("ignores audio outside the parent's subtree", func() {
			other := model.NewFolder(testLib, "TestHasAudio/Other Album")
			other.NumAudioFiles = 10
			Expect(repo.Put(ctx, other)).To(Succeed())

			Expect(repo.HasAudioOutsideFolders(ctx, *albumRoot, []string{disc1.ID, disc2.ID})).To(BeFalse())
		})

		It("ignores missing folders", func() {
			gone := model.NewFolder(testLib, "TestHasAudio/Album/Gone")
			gone.NumAudioFiles = 3
			gone.Missing = true
			Expect(repo.Put(ctx, gone)).To(Succeed())

			Expect(repo.HasAudioOutsideFolders(ctx, *albumRoot, []string{disc1.ID, disc2.ID})).To(BeFalse())
		})

		It("does not treat LIKE wildcards in the parent path as patterns", func() {
			// "TestHas_udio" would LIKE-match "TestHasAudio" if "_" were not escaped
			wildcardRoot := model.NewFolder(testLib, "TestHas_udio/Album")
			Expect(repo.Put(ctx, wildcardRoot)).To(Succeed())

			Expect(repo.HasAudioOutsideFolders(ctx, *wildcardRoot, []string{"none"})).To(BeFalse())
		})
	})

	Describe("dbFolder.String", func() {
		It("does not dereference a nil Folder", func() {
			Expect(fmt.Sprint(dbFolder{})).To(Equal("<nil>"))
			Expect(fmt.Sprint(&dbFolder{})).To(Equal("<nil>"))
		})
	})

	Describe("GetTouchedWithPlaylists", func() {
		It("returns the folders with playlists of a library that was never scanned", func() {
			withPls := model.NewFolder(otherLib, "TestTouched/WithPls")
			withPls.NumPlaylists = 1
			Expect(repo.Put(ctx, withPls)).To(Succeed())
			DeferCleanup(func() { _, _ = sqlb.Delete("folder").Where(sqlb.Eq{"id": withPls.ID}).Exec(ctx, conn) })

			var ids []string
			cursor, err := repo.GetTouchedWithPlaylists(ctx)
			Expect(err).ToNot(HaveOccurred())
			for f, err := range cursor {
				Expect(err).ToNot(HaveOccurred())
				ids = append(ids, f.ID)
			}
			Expect(ids).To(ContainElement(withPls.ID))
		})
	})

	Describe("GetAllWithPlaylists", func() {
		It("returns all non-missing folders with playlists, ignoring the scan-timestamp gate", func() {
			withPls := model.NewFolder(testLib, "TestAllPls/WithPls")
			withPls.NumPlaylists = 2
			noPls := model.NewFolder(testLib, "TestAllPls/NoPls")
			noPls.NumPlaylists = 0
			missingWithPls := model.NewFolder(testLib, "TestAllPls/Missing")
			missingWithPls.NumPlaylists = 1
			missingWithPls.Missing = true

			Expect(repo.Put(ctx, withPls)).To(Succeed())
			Expect(repo.Put(ctx, noPls)).To(Succeed())
			Expect(repo.Put(ctx, missingWithPls)).To(Succeed())

			// Force the folder's updated_at to the past so GetTouchedWithPlaylists
			// (which gates on updated_at > last_scan_at) would NOT return it.
			_, err := sqlb.Expr("UPDATE folder SET updated_at = ? WHERE id = ?", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), withPls.ID).Exec(ctx, conn)
			Expect(err).ToNot(HaveOccurred())

			var ids []string
			cursor, err := repo.GetAllWithPlaylists(ctx)
			Expect(err).ToNot(HaveOccurred())
			for f, err := range cursor {
				Expect(err).ToNot(HaveOccurred())
				ids = append(ids, f.ID)
			}

			Expect(ids).To(ConsistOf(withPls.ID)) // only the non-missing folder with playlists
		})
	})
})
