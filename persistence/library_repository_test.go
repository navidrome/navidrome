package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("LibraryRepository", func() {
	var repo model.LibraryRepository
	var ctx context.Context
	var conn *sql.DB

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), model.User{ID: "userid"})
		conn = testDB()
		repo = newSQLStore(conn).Library()
	})

	AfterEach(func() {
		// Clean up test libraries (keep ID 1 which is the default library)
		_, _ = sqlb.Expr("DELETE FROM library WHERE id > 1").Exec(ctx, conn)
	})

	seedArtworkSources := func(sources map[string]string) {
		clearArtworkTables(ctx)
		DeferCleanup(clearArtworkTables)
		for id, path := range sources {
			_, err := sqlb.Expr("INSERT INTO item_artwork (item_kind, item_id, source_path) VALUES ('al', ?, ?)", id, path).Exec(ctx, conn)
			Expect(err).ToNot(HaveOccurred())
		}
	}
	artworkSources := func() map[string]string {
		rows, err := sqlb.Expr("SELECT item_id, source_path FROM item_artwork").All[[]struct{ ItemID, SourcePath string }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		got := map[string]string{}
		for _, r := range rows {
			got[r.ItemID] = r.SourcePath
		}
		return got
	}

	Describe("GetAll", func() {
		names := func(libs model.Libraries) []string {
			return slice.Map(libs, func(l model.Library) string { return l.Name })
		}

		BeforeEach(func() {
			// Other test files can leave libraries behind, and these specs check the full list.
			_, err := sqlb.Expr("DELETE FROM library WHERE id > 1").Exec(ctx, conn)
			Expect(err).ToNot(HaveOccurred())
			for i, name := range []string{"beta", "Zeta", "Alpha", "000-gamma"} {
				Expect(repo.Put(ctx, &model.Library{Name: name, Path: fmt.Sprintf("/sorted/%d", i)})).To(Succeed())
			}
		})

		It("lists libraries by name, ignoring case, when no sort is given", func() {
			libs, err := repo.GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(names(libs)).To(Equal([]string{"000-gamma", "Alpha", "beta", "Music Library", "Zeta"}))

			libs, err = repo.GetAll(ctx, model.QueryOptions{Max: 2})
			Expect(err).ToNot(HaveOccurred())
			Expect(names(libs)).To(Equal([]string{"000-gamma", "Alpha"}))
		})

		It("sorts by name ignoring case when the caller asks for it", func() {
			libs, err := repo.GetAll(ctx, model.QueryOptions{Sort: "name", Order: "desc"})
			Expect(err).ToNot(HaveOccurred())
			Expect(names(libs)).To(Equal([]string{"Zeta", "Music Library", "beta", "Alpha", "000-gamma"}))
		})
	})

	Describe("Put", func() {
		It("inserts every field of a new library", func() {
			scanned := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			lib := &model.Library{
				Name: "All Fields", Path: "/music/all", RemotePath: "/remote/all",
				LastScanAt: scanned, LastScanStartedAt: scanned, FullScanInProgress: true,
				TotalSongs: 1, TotalAlbums: 2, TotalArtists: 3, TotalFolders: 4, TotalFiles: 5,
				TotalMissingFiles: 6, TotalSize: 7, TotalDuration: 8.5, DefaultNewUsers: true,
				PIDAlbum: "album_pid", PIDTrack: "track_pid", ScannedPIDAlbum: "s_album", ScannedPIDTrack: "s_track",
			}
			Expect(repo.Put(ctx, lib)).To(Succeed())

			saved, err := repo.Get(ctx, lib.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(saved.LastScanAt).To(BeTemporally("==", scanned))
			Expect(saved.LastScanStartedAt).To(BeTemporally("==", scanned))
			saved.LastScanAt, saved.LastScanStartedAt = lib.LastScanAt, lib.LastScanStartedAt
			saved.CreatedAt, saved.UpdatedAt = lib.CreatedAt, lib.UpdatedAt
			Expect(*saved).To(Equal(*lib))
		})

		Describe("artwork sources", func() {
			oldRoot := filepath.FromSlash("/moved/old")
			newRoot := filepath.FromSlash("/moved/new")
			var lib *model.Library

			BeforeEach(func() {
				lib = &model.Library{Name: "Moved", Path: oldRoot}
				Expect(repo.Put(ctx, lib)).To(Succeed())
				seedArtworkSources(map[string]string{
					"under":     filepath.Join(oldRoot, "Album", "cover.jpg"),
					"sibling":   filepath.Join(oldRoot+"2", "Album", "cover.jpg"),
					"unrelated": filepath.FromSlash("/uploads/cover.jpg"),
				})
				_, err := sqlb.Expr("INSERT INTO item_artwork (item_kind, item_id, source, source_path) VALUES ('ar', 'upload', 'upload', ?)",
					filepath.Join(oldRoot, "data", "artist.jpg")).Exec(ctx, conn)
				Expect(err).ToNot(HaveOccurred())
			})
			unmoved := func() map[string]string {
				return map[string]string{
					"under":     filepath.Join(oldRoot, "Album", "cover.jpg"),
					"sibling":   filepath.Join(oldRoot+"2", "Album", "cover.jpg"),
					"unrelated": filepath.FromSlash("/uploads/cover.jpg"),
					"upload":    filepath.Join(oldRoot, "data", "artist.jpg"),
				}
			}

			DescribeTable("move from the old path to the new one",
				func(suffix string) {
					Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: lib.Name, Path: lib.Path + suffix})).To(Succeed())

					Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: lib.Name, Path: newRoot + suffix})).To(Succeed())

					want := unmoved()
					want["under"] = filepath.Join(newRoot, "Album", "cover.jpg")
					Expect(artworkSources()).To(Equal(want))
				},
				Entry("with clean paths", ""),
				Entry("with paths ending in a separator", string(filepath.Separator)),
			)

			It("stay when the path is not among the updated columns", func() {
				Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: "Renamed", Path: newRoot}, "name")).To(Succeed())

				Expect(artworkSources()).To(Equal(unmoved()))
			})

			DescribeTable("stay when the library is re-pointed inside or around its old path",
				func(newPath string) {
					Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: lib.Name, Path: newPath})).To(Succeed())

					Expect(artworkSources()).To(Equal(unmoved()))
				},
				Entry("to a subfolder", filepath.Join(oldRoot, "Album")),
				Entry("to the parent folder", filepath.Dir(oldRoot)),
			)

			It("do not block the path change when they cannot be moved", func() {
				_, err := sqlb.Expr("CREATE TRIGGER fail_artwork_move BEFORE UPDATE ON item_artwork BEGIN SELECT RAISE(ABORT, 'blocked'); END").Exec(ctx, conn)
				Expect(err).ToNot(HaveOccurred())
				DeferCleanup(func(ctx SpecContext) {
					_, _ = sqlb.Expr("DROP TRIGGER fail_artwork_move").Exec(ctx, conn)
				})

				Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: lib.Name, Path: newRoot})).To(Succeed())

				saved, err := repo.Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(saved.Path).To(Equal(newRoot))
			})

			It("stay when the new path is rejected", func() {
				other := &model.Library{Name: "Other", Path: newRoot}
				Expect(repo.Put(ctx, other)).To(Succeed())

				Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: lib.Name, Path: newRoot})).ToNot(Succeed())

				Expect(artworkSources()).To(Equal(unmoved()))
			})
		})

		Context("when colsToUpdate is specified", func() {
			It("only writes the requested columns", func() {
				lib := &model.Library{
					Name:            "Original Library",
					Path:            "/music/original",
					RemotePath:      "/remote/original",
					DefaultNewUsers: true,
				}
				Expect(repo.Put(ctx, lib)).To(Succeed())

				Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: "Renamed", Path: lib.Path}, "name", "path")).To(Succeed())

				saved, err := repo.Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(saved.Name).To(Equal("Renamed"))
				Expect(saved.RemotePath).To(Equal("/remote/original"))
				Expect(saved.DefaultNewUsers).To(BeTrue())
			})
		})

		Context("when ID is non-zero and record exists", func() {
			It("updates the existing record", func() {
				// First create a library
				lib := &model.Library{
					ID:   0,
					Name: "Original Library",
					Path: "/music/original",
				}
				err := repo.Put(ctx, lib)
				Expect(err).ToNot(HaveOccurred())

				originalID := lib.ID
				originalCreatedAt := lib.CreatedAt

				// Ensure the update's timestamp is strictly greater than the
				// create's timestamp on platforms with coarse clock resolution
				// (Windows' time.Now() is millisecond-granular).
				time.Sleep(2 * time.Millisecond)

				// Now update it
				lib.Name = "Updated Library"
				lib.Path = "/music/updated"
				err = repo.Put(ctx, lib)
				Expect(err).ToNot(HaveOccurred())

				// Verify it was updated, not inserted
				Expect(lib.ID).To(Equal(originalID))
				Expect(lib.CreatedAt).To(Equal(originalCreatedAt))
				Expect(lib.UpdatedAt).To(BeTemporally(">", originalCreatedAt))

				// Verify the changes were saved
				savedLib, err := repo.Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(savedLib.Name).To(Equal("Updated Library"))
				Expect(savedLib.Path).To(Equal("/music/updated"))
			})
		})

		Context("when ID is non-zero but record doesn't exist", func() {
			It("inserts a new record with the specified ID", func() {
				lib := &model.Library{
					ID:   999,
					Name: "New Library with ID",
					Path: "/music/new",
				}

				// Ensure the record doesn't exist
				_, err := repo.Get(ctx, 999)
				Expect(err).To(HaveOccurred())

				// Put should insert it
				err = repo.Put(ctx, lib)
				Expect(err).ToNot(HaveOccurred())
				Expect(lib.ID).To(Equal(999))
				Expect(lib.CreatedAt).ToNot(BeZero())
				Expect(lib.UpdatedAt).ToNot(BeZero())

				// Verify it was inserted with the correct ID
				savedLib, err := repo.Get(ctx, 999)
				Expect(err).ToNot(HaveOccurred())
				Expect(savedLib.ID).To(Equal(999))
				Expect(savedLib.Name).To(Equal("New Library with ID"))
				Expect(savedLib.Path).To(Equal("/music/new"))
			})
		})
	})

	Describe("StoreMusicFolder", func() {
		var libBefore *model.Library

		BeforeEach(func() {
			var err error
			libBefore, err = repo.Get(ctx, model.DefaultLibraryID)
			Expect(err).ToNot(HaveOccurred())

			DeferCleanup(func() {
				_, _ = sqlb.Expr("update library set path = ?, updated_at = ? where id = ?", libBefore.Path, libBefore.UpdatedAt, model.DefaultLibraryID).Exec(ctx, conn)
				libLock.Lock()
				defer libLock.Unlock()
				delete(libCache, model.DefaultLibraryID)
			})
		})

		It("skips updating the default library when the configured path is unchanged", func() {
			conf.Update(func(c *conf.Options) { c.MusicFolder = libBefore.Path })
			Expect(repo.StoreMusicFolder(ctx)).To(Succeed())

			libAfter, err := repo.Get(ctx, model.DefaultLibraryID)
			Expect(err).ToNot(HaveOccurred())
			Expect(libAfter.Path).To(Equal(libBefore.Path))
			Expect(libAfter.UpdatedAt).To(Equal(libBefore.UpdatedAt))
		})

		It("does not need the write lock when the configured path is unchanged", func() {
			conf.Update(func(c *conf.Options) { c.MusicFolder = libBefore.Path })
			lockConn, err := db.Db().Conn(ctx)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(lockConn.Close)
			_, err = lockConn.ExecContext(ctx, "BEGIN IMMEDIATE")
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() { _, _ = lockConn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK") })

			Expect(repo.StoreMusicFolder(ctx)).To(Succeed())
		})

		It("updates the default library only when the configured path changes", func() {
			conf.Update(func(c *conf.Options) { c.MusicFolder = libBefore.Path + "-updated" })
			Expect(repo.StoreMusicFolder(ctx)).To(Succeed())

			libAfter, err := repo.Get(ctx, model.DefaultLibraryID)
			Expect(err).ToNot(HaveOccurred())
			Expect(libAfter.Path).To(Equal(conf.Server().MusicFolder))
			Expect(libAfter.UpdatedAt).ToNot(Equal(libBefore.UpdatedAt))
		})

		It("moves the default library's artwork sources to the new MusicFolder", func() {
			newRoot := libBefore.Path + "-moved"
			seedArtworkSources(map[string]string{"under": filepath.Join(libBefore.Path, "Album", "cover.jpg")})
			conf.Update(func(c *conf.Options) { c.MusicFolder = newRoot })

			Expect(repo.StoreMusicFolder(ctx)).To(Succeed())

			Expect(artworkSources()).To(Equal(map[string]string{"under": filepath.Join(newRoot, "Album", "cover.jpg")}))
		})

		It("keeps the default library's artwork sources when the new MusicFolder is a storage URL", func() {
			under := filepath.Join(libBefore.Path, "Album", "cover.jpg")
			seedArtworkSources(map[string]string{"under": under})
			conf.Update(func(c *conf.Options) { c.MusicFolder = "file://" + filepath.ToSlash(libBefore.Path) })

			Expect(repo.StoreMusicFolder(ctx)).To(Succeed())

			Expect(artworkSources()).To(Equal(map[string]string{"under": under}))
		})

		It("fails with an actionable error when another library already uses the configured path", func() {
			other := &model.Library{Name: "Other Library", Path: libBefore.Path + "-other"}
			Expect(repo.Put(ctx, other)).To(Succeed())
			conf.Update(func(c *conf.Options) { c.MusicFolder = other.Path })

			err := repo.StoreMusicFolder(ctx)

			Expect(err).To(MatchError(And(
				ContainSubstring(`library "Other Library"`),
				ContainSubstring(`set MusicFolder back to "`+libBefore.Path+`"`),
			)))
			libAfter, err := repo.Get(ctx, model.DefaultLibraryID)
			Expect(err).ToNot(HaveOccurred())
			Expect(libAfter.Path).To(Equal(libBefore.Path))
		})
	})

	It("refreshes stats", func() {
		libBefore, err := repo.Get(ctx, 1)
		Expect(err).ToNot(HaveOccurred())
		Expect(repo.RefreshStats(ctx, 1)).To(Succeed())
		libAfter, err := repo.Get(ctx, 1)
		Expect(err).ToNot(HaveOccurred())
		Expect(libAfter.UpdatedAt).To(BeTemporally(">", libBefore.UpdatedAt))

		songsRes, err := sqlb.Expr("select count(*) as count from media_file where library_id = ? and missing = 0", 1).One[struct{ Count int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		albumsRes, err := sqlb.Expr("select count(*) as count from album where library_id = ? and missing = 0", 1).One[struct{ Count int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		artistsRes, err := sqlb.Expr("select count(*) as count from library_artist la join artist a on la.artist_id = a.id where la.library_id = ? and a.missing = 0", 1).One[struct{ Count int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		foldersRes, err := sqlb.Expr("select count(*) as count from folder where library_id = ? and missing = 0", 1).One[struct{ Count int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		filesRes, err := sqlb.Expr("select ifnull(sum(num_audio_files + num_playlists + json_array_length(image_files)),0) as count from folder where library_id = ? and missing = 0", 1).One[struct{ Count int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		missingRes, err := sqlb.Expr("select count(*) as count from media_file where library_id = ? and missing = 1", 1).One[struct{ Count int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		sizeRes, err := sqlb.Expr("select ifnull(sum(size),0) as sum from album where library_id = ? and missing = 0", 1).One[struct{ Sum int64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())
		durationRes, err := sqlb.Expr("select ifnull(sum(duration),0) as sum from album where library_id = ? and missing = 0", 1).One[struct{ Sum float64 }](ctx, conn)
		Expect(err).ToNot(HaveOccurred())

		Expect(libAfter.TotalSongs).To(Equal(int(songsRes.Count)))
		Expect(libAfter.TotalAlbums).To(Equal(int(albumsRes.Count)))
		Expect(libAfter.TotalArtists).To(Equal(int(artistsRes.Count)))
		Expect(libAfter.TotalFolders).To(Equal(int(foldersRes.Count)))
		Expect(libAfter.TotalFiles).To(Equal(int(filesRes.Count)))
		Expect(libAfter.TotalMissingFiles).To(Equal(int(missingRes.Count)))
		Expect(libAfter.TotalSize).To(Equal(sizeRes.Sum))
		Expect(libAfter.TotalDuration).To(Equal(durationRes.Sum))
	})

	Describe("ScanBegin and ScanEnd", func() {
		var lib *model.Library

		BeforeEach(func() {
			lib = &model.Library{
				ID:   0,
				Name: "Test Scan Library",
				Path: "/music/test-scan",
			}
			err := repo.Put(ctx, lib)
			Expect(err).ToNot(HaveOccurred())
		})

		DescribeTable("ScanBegin",
			func(fullScan bool, expectedFullScanInProgress bool) {
				err := repo.ScanBegin(ctx, lib.ID, fullScan)
				Expect(err).ToNot(HaveOccurred())

				updatedLib, err := repo.Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(updatedLib.LastScanStartedAt).ToNot(BeZero())
				Expect(updatedLib.FullScanInProgress).To(Equal(expectedFullScanInProgress))
			},
			Entry("sets FullScanInProgress to true for full scan", true, true),
			Entry("sets FullScanInProgress to false for quick scan", false, false),
		)

		It("makes ScanInProgress report the scan", func() {
			Expect(repo.ScanBegin(ctx, lib.ID, false)).To(Succeed())

			Expect(repo.ScanInProgress(ctx)).To(BeTrue())
		})

		Context("ScanEnd", func() {
			BeforeEach(func() {
				err := repo.ScanBegin(ctx, lib.ID, true)
				Expect(err).ToNot(HaveOccurred())
			})

			It("sets LastScanAt and clears FullScanInProgress and LastScanStartedAt", func() {
				libBefore, err := repo.Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())

				Expect(repo.ScanEnd(ctx, lib.ID)).To(Succeed())

				updatedLib, err := repo.Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(updatedLib.LastScanAt).To(BeTemporally(">=", libBefore.LastScanStartedAt))
				Expect(updatedLib.FullScanInProgress).To(BeFalse())
				Expect(updatedLib.LastScanStartedAt).To(BeZero())
			})
		})
	})

	Describe("PID config", func() {
		It("stores the overrides, and Put never touches the scanned specs", func() {
			lib := &model.Library{Name: "PID Library", Path: "/music/pid", PIDAlbum: "folder", PIDTrack: "title"}
			Expect(repo.Put(ctx, lib)).To(Succeed())
			Expect(repo.SetScannedPID(ctx, lib.ID, model.PIDConfig{Album: "folder", Track: "title"})).To(Succeed())

			// An update coming from the REST API has no scanned specs. It must not clear them
			update := &model.Library{ID: lib.ID, Name: "PID Library", Path: "/music/pid", PIDTrack: "title"}
			Expect(repo.Put(ctx, update)).To(Succeed())

			saved, err := repo.Get(ctx, lib.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(saved.PIDAlbum).To(BeEmpty())
			Expect(saved.PIDTrack).To(Equal("title"))
			Expect(saved.ScannedPIDAlbum).To(Equal("folder"))
			Expect(saved.ScannedPIDTrack).To(Equal("title"))
		})

		It("keeps the overrides when a partial update does not send them", func() {
			lib := &model.Library{Name: "Partial", Path: "/music/partial", PIDAlbum: "folder", PIDTrack: "title"}
			Expect(repo.Put(ctx, lib)).To(Succeed())

			Expect(repo.Put(ctx, &model.Library{ID: lib.ID, Name: "Renamed"}, "name")).To(Succeed())

			saved, err := repo.Get(ctx, lib.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(saved.Name).To(Equal("Renamed"))
			Expect(saved.PIDAlbum).To(Equal("folder"))
			Expect(saved.PIDTrack).To(Equal("title"))
		})
	})

	Describe("Delete", func() {
		var adminRepo model.LibraryRepository
		var artistRepo model.ArtistRepository
		var adminCtx context.Context

		artistMissing := func(id string) bool {
			var missing bool
			err := conn.QueryRowContext(ctx, "SELECT missing FROM artist WHERE id = ?", id).Scan(&missing)
			Expect(err).ToNot(HaveOccurred())
			return missing
		}

		BeforeEach(func() {
			adminCtx = request.WithUser(log.NewContext(GinkgoT().Context()), adminUser)
			adminRepo = newSQLStore(conn).Library()
			artistRepo = newSQLStore(conn).Artist()
		})

		It("marks artists orphaned by the delete as missing", func() {
			lib := model.Library{Name: "Doomed Library", Path: "/doomed"}
			Expect(adminRepo.Put(adminCtx, &lib)).To(Succeed())

			orphanArtist := model.Artist{ID: "delete-orphan", Name: "Orphan To Be"}
			sharedArtist := model.Artist{ID: "delete-shared", Name: "Shared Artist"}
			Expect(artistRepo.Put(adminCtx, &orphanArtist)).To(Succeed())
			Expect(artistRepo.Put(adminCtx, &sharedArtist)).To(Succeed())
			Expect(adminRepo.AddArtist(adminCtx, lib.ID, orphanArtist.ID)).To(Succeed())
			Expect(adminRepo.AddArtist(adminCtx, lib.ID, sharedArtist.ID)).To(Succeed())
			Expect(adminRepo.AddArtist(adminCtx, 1, sharedArtist.ID)).To(Succeed())
			DeferCleanup(func() {
				if raw, ok := artistRepo.(*artistRepository); ok {
					_, _ = raw.executeSQL(adminCtx, sqlb.Delete("artist").
						Where(sqlb.Eq{"id": []string{orphanArtist.ID, sharedArtist.ID}}))
				}
			})

			Expect(artistMissing(orphanArtist.ID)).To(BeFalse())

			Expect(adminRepo.Delete(adminCtx, lib.ID)).To(Succeed())

			Expect(artistMissing(orphanArtist.ID)).To(BeTrue(), "orphaned artist should be marked missing")
			Expect(artistMissing(sharedArtist.ID)).To(BeFalse(), "artist still in another library must stay visible")
		})
	})
})
