package scanner

import (
	"io/fs"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("folder_entry", func() {
	var (
		lib  model.Library
		job  *scanJob
		path string
	)

	BeforeEach(func() {
		lib = model.Library{
			ID:                 500,
			Path:               "/music",
			LastScanStartedAt:  time.Now().Add(-1 * time.Hour),
			FullScanInProgress: false,
		}
		job = &scanJob{
			lib:         lib,
			lastUpdates: make(map[string]model.FolderUpdateInfo),
		}
		path = "test/folder"
	})

	Describe("createFolderEntry", func() {
		It("removes the lastUpdate from the job after creation", func() {
			folderID := model.FolderID(lib, path)
			updateInfo := model.FolderUpdateInfo{
				UpdatedAt: time.Now().Add(-30 * time.Minute),
				Hash:      "previous-hash",
			}
			job.lastUpdates[folderID] = updateInfo

			entry := job.createFolderEntry(path)

			Expect(entry.updTime).To(Equal(updateInfo.UpdatedAt))
			Expect(entry.prevHash).To(Equal(updateInfo.Hash))
			Expect(job.lastUpdates).ToNot(HaveKey(folderID))
		})
	})

	Describe("folderEntry", func() {
		var entry *folderEntry

		BeforeEach(func() {
			folderID := model.FolderID(lib, path)
			entry = newFolderEntry(job, folderID, path, model.FolderUpdateInfo{})
		})

		DescribeTable("hasNoFiles",
			func(setup func(), expected bool) {
				setup()
				Expect(entry.hasNoFiles()).To(Equal(expected))
			},
			Entry("true when folder has no files or subfolders", func() {}, true),
			Entry("false when folder has audio files", func() { entry.audioFiles["test.mp3"] = &fakeDirEntry{name: "test.mp3"} }, false),
			Entry("false when folder has image files", func() { entry.imageFiles["cover.jpg"] = &fakeDirEntry{name: "cover.jpg"} }, false),
			Entry("false when folder has playlists", func() { entry.playlistFiles["list.m3u"] = &fakeDirEntry{name: "list.m3u"} }, false),
			Entry("ignores subfolders", func() { entry.numSubFolders = 1 }, true),
		)

		Describe("isEmpty", func() {
			It("returns true when folder has no files or subfolders", func() {
				Expect(entry.isEmpty()).To(BeTrue())
			})
			It("returns false when folder has audio files", func() {
				entry.audioFiles["test.mp3"] = &fakeDirEntry{name: "test.mp3"}
				Expect(entry.isEmpty()).To(BeFalse())
			})
			It("returns false when folder has subfolders", func() {
				entry.numSubFolders = 1
				Expect(entry.isEmpty()).To(BeFalse())
			})
		})

		Describe("toFolder", func() {
			BeforeEach(func() {
				entry.audioFiles = map[string]fs.DirEntry{
					"song1.mp3": &fakeDirEntry{name: "song1.mp3"},
					"song2.mp3": &fakeDirEntry{name: "song2.mp3"},
				}
				entry.imageFiles = map[string]fs.DirEntry{
					"cover.jpg":  &fakeDirEntry{name: "cover.jpg"},
					"folder.png": &fakeDirEntry{name: "folder.png"},
				}
				entry.playlistFiles = map[string]fs.DirEntry{
					"list1.m3u": &fakeDirEntry{name: "list1.m3u"},
					"list2.m3u": &fakeDirEntry{name: "list2.m3u"},
					"list3.m3u": &fakeDirEntry{name: "list3.m3u"},
				}
				entry.imagesUpdatedAt = time.Now()
			})

			It("converts folder entry to model.Folder correctly", func() {
				folder := entry.toFolder()

				Expect(folder.LibraryID).To(Equal(lib.ID))
				Expect(folder.ID).To(Equal(entry.id))
				Expect(folder.NumAudioFiles).To(Equal(2))
				Expect(folder.ImageFiles).To(ConsistOf("cover.jpg", "folder.png"))
				Expect(folder.ImagesUpdatedAt).To(Equal(entry.imagesUpdatedAt))
				Expect(folder.Hash).To(Equal(entry.hash()))
			})

			It("sets NumPlaylists when folder is in playlists path", func() {
				// An empty PlaylistsPath matches every folder
				conf.Update(func(c *conf.Options) { c.PlaylistsPath = "" })

				folder := entry.toFolder()
				Expect(folder.NumPlaylists).To(Equal(3))
			})

			It("does not set NumPlaylists when folder is not in playlists path", func() {
				conf.Update(func(c *conf.Options) { c.PlaylistsPath = "different/path" })

				folder := entry.toFolder()
				Expect(folder.NumPlaylists).To(BeZero())
			})
		})

		Describe("hash", func() {
			BeforeEach(func() {
				entry.modTime = time.Date(2023, 1, 15, 12, 0, 0, 0, time.UTC)
				entry.imagesUpdatedAt = time.Date(2023, 1, 16, 14, 30, 0, 0, time.UTC)
			})

			It("produces deterministic hash for same content", func() {
				entry.audioFiles = map[string]fs.DirEntry{
					"b.mp3": &fakeDirEntry{name: "b.mp3"},
					"a.mp3": &fakeDirEntry{name: "a.mp3"},
				}
				entry.imageFiles = map[string]fs.DirEntry{
					"z.jpg": &fakeDirEntry{name: "z.jpg"},
					"x.png": &fakeDirEntry{name: "x.png"},
				}
				entry.playlistFiles = map[string]fs.DirEntry{
					"q.m3u": &fakeDirEntry{name: "q.m3u"},
					"p.m3u": &fakeDirEntry{name: "p.m3u"},
				}
				entry.numSubFolders = 3

				hash1 := entry.hash()

				// Reverse order of maps
				entry.audioFiles = map[string]fs.DirEntry{
					"a.mp3": &fakeDirEntry{name: "a.mp3"},
					"b.mp3": &fakeDirEntry{name: "b.mp3"},
				}
				entry.imageFiles = map[string]fs.DirEntry{
					"x.png": &fakeDirEntry{name: "x.png"},
					"z.jpg": &fakeDirEntry{name: "z.jpg"},
				}
				entry.playlistFiles = map[string]fs.DirEntry{
					"p.m3u": &fakeDirEntry{name: "p.m3u"},
					"q.m3u": &fakeDirEntry{name: "q.m3u"},
				}

				hash2 := entry.hash()
				Expect(hash1).To(Equal(hash2))
			})

			DescribeTable("produces a different hash when",
				func(mutate func()) {
					baseTime := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
					file := func(name string, size int64, modTime time.Time) *fakeDirEntry {
						return &fakeDirEntry{name: name, fileInfo: &fakeFileInfo{name: name, size: size, modTime: modTime}}
					}
					entry.audioFiles["test.mp3"] = file("test.mp3", 1000, baseTime)
					entry.imageFiles["cover.jpg"] = file("cover.jpg", 5000, baseTime)
					entry.playlistFiles["list.m3u"] = file("list.m3u", 1000, baseTime)
					before := entry.hash()

					mutate()
					Expect(entry.hash()).ToNot(Equal(before))
				},
				Entry("audio files change", func() { entry.audioFiles["song2.mp3"] = &fakeDirEntry{name: "song2.mp3"} }),
				Entry("image files change", func() { entry.imageFiles["folder.png"] = &fakeDirEntry{name: "folder.png"} }),
				Entry("playlist files change", func() { entry.playlistFiles["new.m3u"] = &fakeDirEntry{name: "new.m3u"} }),
				Entry("lyrics files change", func() { entry.lyricsFiles["song.lrc"] = &fakeDirEntry{name: "song.lrc"} }),
				Entry("lyrics suffixes change", func() { job.lyricsSuffixes = []string{".lrc"} }),
				Entry("modification time changes", func() { entry.modTime = entry.modTime.Add(time.Hour) }),
				Entry("subfolder count changes", func() { entry.numSubFolders = 3 }),
				Entry("images updated time changes", func() { entry.imagesUpdatedAt = entry.imagesUpdatedAt.Add(2 * time.Hour) }),
				Entry("audio file size changes", func() {
					entry.audioFiles["test.mp3"].(*fakeDirEntry).fileInfo.(*fakeFileInfo).size = 2000
				}),
				Entry("audio file modification time changes", func() {
					entry.audioFiles["test.mp3"].(*fakeDirEntry).fileInfo.(*fakeFileInfo).modTime = time.Now()
				}),
				Entry("image file size changes", func() {
					entry.imageFiles["cover.jpg"].(*fakeDirEntry).fileInfo.(*fakeFileInfo).size = 6000
				}),
				Entry("image file modification time changes", func() {
					entry.imageFiles["cover.jpg"].(*fakeDirEntry).fileInfo.(*fakeFileInfo).modTime = time.Now()
				}),
				Entry("playlist file size changes", func() {
					entry.playlistFiles["list.m3u"].(*fakeDirEntry).fileInfo.(*fakeFileInfo).size = 2000
				}),
				Entry("playlist file modification time changes", func() {
					entry.playlistFiles["list.m3u"].(*fakeDirEntry).fileInfo.(*fakeFileInfo).modTime = time.Now()
				}),
				Entry("a playlist is renamed", func() {
					entry.playlistFiles["new.m3u"] = entry.playlistFiles["list.m3u"]
					delete(entry.playlistFiles, "list.m3u")
				}),
			)

			It("produces different hash when the folder moves in or out of PlaylistsPath", func() {
				entry.playlistFiles["list.nsp"] = &fakeDirEntry{name: "list.nsp"}
				conf.Update(func(c *conf.Options) { c.PlaylistsPath = "other" })
				outside := entry.hash()

				conf.Update(func(c *conf.Options) { c.PlaylistsPath = "test/folder" })
				inside := entry.hash()

				Expect(inside).ToNot(Equal(outside))
			})

			It("ignores PlaylistsPath when the folder has no playlist files", func() {
				conf.Update(func(c *conf.Options) { c.PlaylistsPath = "other" })
				outside := entry.hash()

				conf.Update(func(c *conf.Options) { c.PlaylistsPath = "test/folder" })
				Expect(entry.hash()).To(Equal(outside))
			})

		})

		Describe("imagesChanged", func() {
			BeforeEach(func() {
				entry.imageFiles = map[string]fs.DirEntry{"cover.jpg": &fakeDirEntry{name: "cover.jpg"}}
				entry.prevImageFiles = []string{"cover.jpg"}
				entry.imagesUpdatedAt = time.Date(2024, 5, 6, 7, 8, 9, 123_456_789, time.UTC)
			})

			It("ignores the sub-millisecond part the database drops", func() {
				entry.prevImagesUpdatedAt = time.UnixMilli(entry.imagesUpdatedAt.UnixMilli())
				changed, _ := entry.imagesChanged()
				Expect(changed).To(BeFalse())
			})

			It("reports a newer image time", func() {
				entry.prevImagesUpdatedAt = entry.imagesUpdatedAt.Add(-time.Millisecond)
				changed, _ := entry.imagesChanged()
				Expect(changed).To(BeTrue())
			})
		})

		Describe("isOutdated", func() {
			BeforeEach(func() {
				entry.prevHash = entry.hash()
			})

			Context("when full scan is in progress", func() {
				BeforeEach(func() {
					entry.job.lib.FullScanInProgress = true
					entry.job.lib.LastScanStartedAt = time.Now()
				})

				It("returns true when updTime is before LastScanStartedAt", func() {
					entry.updTime = entry.job.lib.LastScanStartedAt.Add(-1 * time.Hour)
					Expect(entry.isOutdated()).To(BeTrue())
				})

				It("returns false when updTime is after LastScanStartedAt", func() {
					entry.updTime = entry.job.lib.LastScanStartedAt.Add(1 * time.Hour)
					Expect(entry.isOutdated()).To(BeFalse())
				})

				It("returns false when updTime equals LastScanStartedAt", func() {
					entry.updTime = entry.job.lib.LastScanStartedAt
					Expect(entry.isOutdated()).To(BeFalse())
				})
			})

			Context("when full scan is not in progress", func() {
				BeforeEach(func() {
					entry.job.lib.FullScanInProgress = false
				})

				It("returns false when hash hasn't changed", func() {
					Expect(entry.isOutdated()).To(BeFalse())
				})

				It("returns true when hash has changed", func() {
					entry.playlistFiles["list.m3u"] = &fakeDirEntry{name: "list.m3u"} // Change something to change the hash
					Expect(entry.isOutdated()).To(BeTrue())
				})

				It("returns true when prevHash is empty", func() {
					entry.prevHash = ""
					Expect(entry.isOutdated()).To(BeTrue())
				})
			})

			Context("priority between conditions", func() {
				BeforeEach(func() {
					entry.job.lib.FullScanInProgress = true
					entry.job.lib.LastScanStartedAt = time.Now()
					entry.updTime = entry.job.lib.LastScanStartedAt.Add(-1 * time.Hour)
				})

				It("returns true when full scan condition is not met but hash changed", func() {
					entry.updTime = entry.job.lib.LastScanStartedAt.Add(1 * time.Hour)
					entry.playlistFiles["list.m3u"] = &fakeDirEntry{name: "list.m3u"} // Change hash
					Expect(entry.isOutdated()).To(BeTrue())
				})
			})
		})
	})
})

// fakeDirEntry implements fs.DirEntry for testing
type fakeDirEntry struct {
	name     string
	isDir    bool
	typ      fs.FileMode
	fileInfo fs.FileInfo
}

func (f *fakeDirEntry) Name() string {
	return f.name
}

func (f *fakeDirEntry) IsDir() bool {
	return f.isDir
}

func (f *fakeDirEntry) Type() fs.FileMode {
	return f.typ
}

func (f *fakeDirEntry) Info() (fs.FileInfo, error) {
	if f.fileInfo != nil {
		return f.fileInfo, nil
	}
	return &fakeFileInfo{
		name:  f.name,
		isDir: f.isDir,
		mode:  f.typ,
	}, nil
}

// fakeFileInfo implements fs.FileInfo for testing
type fakeFileInfo struct {
	name    string
	size    int64
	mode    fs.FileMode
	modTime time.Time
	isDir   bool
}

func (f *fakeFileInfo) Name() string       { return f.name }
func (f *fakeFileInfo) Size() int64        { return f.size }
func (f *fakeFileInfo) Mode() fs.FileMode  { return f.mode }
func (f *fakeFileInfo) ModTime() time.Time { return f.modTime }
func (f *fakeFileInfo) IsDir() bool        { return f.isDir }
func (f *fakeFileInfo) Sys() any           { return nil }
