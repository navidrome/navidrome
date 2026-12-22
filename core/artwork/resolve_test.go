package artwork

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("IsArtistImageFile", func() {

	It("matches bare and album/-prefixed glob tokens, case-insensitively", func() {
		conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "artist.*, album/artistfolder.*, external" })
		Expect(IsArtistImageFile("Artist.jpg")).To(BeTrue())
		Expect(IsArtistImageFile("artistfolder.png")).To(BeTrue())
		Expect(IsArtistImageFile("cover.jpg")).To(BeFalse())
	})

	It("matches a directory-bearing glob by its basename", func() {
		conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "images/artist.*, external" })
		Expect(IsArtistImageFile("artist.jpg")).To(BeTrue())
		Expect(IsArtistImageFile("cover.jpg")).To(BeFalse())
	})

	It("does not treat non-file tokens as globs", func() {
		conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "image-folder, external" })
		Expect(IsArtistImageFile("image-folder")).To(BeFalse())
		Expect(IsArtistImageFile("external")).To(BeFalse())
	})
})

var _ = Describe("resolveItem", func() {
	var (
		ctx      context.Context
		ds       model.DataStore
		ffm      *tests.MockFFmpeg
		ag       *agents.Agents
		repoRoot string
	)

	BeforeEach(func() {
		// The worker resolves as an admin, which is what lets it see private playlists.
		ctx = asAdmin(GinkgoT().Context())
		var err error
		repoRoot, err = os.Getwd()
		Expect(err).ToNot(HaveOccurred())

		ds = newTestDS(ctx)
		useLibrary(ctx, ds, repoRoot)
		ffm = tests.NewMockFFmpeg("")
		ag = agents.GetAgents(ds, nil)
	})

	Describe("kind dispatch", func() {
		It("returns an error for kinds the worker never enqueues", func() {
			_, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "zz", ItemID: "x"})
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("media file", func() {
		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.EnableMediaFileCoverArt = true })
		})

		It("resolves embedded art from the track file", func() {
			persistencetest.PutMediaFiles(ctx, ds, model.MediaFile{ID: "mf1", Path: fixtureAlbumDir + "/test.mp3", HasCoverArt: true})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "mf", ItemID: "mf1"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("embedded"))
			Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("tests/fixtures/artist/an-album/test.mp3"))
			Expect(res.refMtime).To(BeNumerically(">", 0))
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("resolves absent when the track has no cover art", func() {
			persistencetest.PutMediaFiles(ctx, ds, model.MediaFile{ID: "mf2", Path: fixtureAlbumDir + "/test.mp3", HasCoverArt: false})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "mf", ItemID: "mf2"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("resolves absent when media file cover art is disabled", func() {
			conf.Update(func(c *conf.Options) { c.EnableMediaFileCoverArt = false })
			persistencetest.PutMediaFiles(ctx, ds, model.MediaFile{ID: "mf3", Path: fixtureAlbumDir + "/test.mp3", HasCoverArt: true})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "mf", ItemID: "mf3"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
		})

		It("returns the error when the track is not in the DB", func() {
			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "mf", ItemID: "missing"})
			Expect(err).To(MatchError(model.ErrNotFound))
			Expect(res.reader).To(BeNil())
		})
	})

	Describe("album", func() {
		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "cover.jpg, embedded" })
		})

		It("resolves folder art from the library FS", func() {
			fid := putFolder(ctx, ds, fixtureAlbumDir, "cover.jpg")
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "al1", Name: "Album", FolderIDs: []string{fid}})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "al1"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("folder"))
			Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("tests/fixtures/artist/an-album/cover.jpg"))
			Expect(res.refMtime).To(BeNumerically(">", 0))
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("falls back to embedded art when no folder image matches", func() {
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "al2", Name: "Album", EmbedArtPath: fixtureAlbumDir + "/test.mp3", FolderIDs: []string{"f1"}})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "al2"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("embedded"))
			Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("tests/fixtures/artist/an-album/test.mp3"))
			Expect(res.refMtime).To(BeNumerically(">", 0))
		})

		It("does not set extErr when the external source reports not-found", func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "external" })
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "al4", Name: "Album"})
			// no image agents enabled -> the external step is a definitive not-found

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "al4"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("carries extErr onto a fallback folder hit after a transient external failure", func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "external, cover.jpg" })
			fid := putFolder(ctx, ds, fixtureAlbumDir, "cover.jpg")
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "al6", Name: "Album", FolderIDs: []string{fid}})
			imageAgents(&fakeImageAgent{name: "failAgent", err: errors.New("agent timed out")})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "al6"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("folder"))
			Expect(res.extErr).To(HaveOccurred())
		})

		It("does not carry extErr onto a fallback folder hit after a definitive external not-found", func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "external, cover.jpg" })
			fid := putFolder(ctx, ds, fixtureAlbumDir, "cover.jpg")
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "al7", Name: "Album", FolderIDs: []string{fid}})
			// no image agents enabled -> the external step is a definitive not-found

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "al7"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("folder"))
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("routes the external step through the injected gate, keyed by agent name", func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "external" })
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "al5", Name: "Album"})
			imageAgents(&fakeImageAgent{name: "failAgent", err: errors.New("boom")})
			var gatedNames []string
			gate := func(name string, f func() (io.ReadCloser, string, error)) (io.ReadCloser, string, error) {
				gatedNames = append(gatedNames, name)
				return f()
			}

			res, err := newResolver(ds, ag, ffm, gate).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "al5"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.extErr).To(HaveOccurred())
			Expect(gatedNames).To(Equal([]string{"failAgent"}))
		})
	})

	Describe("artist", func() {
		It("resolves the uploaded image before any priority chain lookup", func() {
			tmpDir := GinkgoT().TempDir()
			conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(tmpDir) })
			Expect(os.MkdirAll(filepath.Join(tmpDir, "artwork", "artist"), 0755)).To(Succeed())
			imgPath := filepath.Join(tmpDir, "artwork", "artist", "ar1_test.jpg")
			Expect(os.WriteFile(imgPath, []byte("uploaded artist image"), 0600)).To(Succeed())

			persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, model.Artist{ID: "ar1", Name: "Artist", UploadedImage: "ar1_test.jpg"})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar1"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("upload"))
			Expect(res.sourcePath).To(Equal(imgPath))
		})

		It("falls through to the ArtistArtPriority chain when there is no upload", func() {
			conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "album/artist.*" })
			fid := putFolder(ctx, ds, fixtureAlbumDir, "artist.png")
			putArtistAlbums(ctx, ds, model.Artist{ID: "ar2", Name: "Artist"},
				model.Album{ID: "al9", Name: "Album", FolderIDs: []string{fid}})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar2"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("folder"))
			Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("tests/fixtures/artist/an-album/artist.png"))
		})

		It("does not set extErr when the external source reports not-found", func() {
			conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "external" })
			persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, model.Artist{ID: "ar4", Name: "Artist"})
			// no image agents enabled -> the external step is a definitive not-found

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar4"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("routes the external step through the injected gate, keyed by agent name", func() {
			conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "external" })
			persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, model.Artist{ID: "ar5", Name: "Artist"})
			imageAgents(&fakeImageAgent{name: "failAgent", err: errors.New("boom")})
			var gatedNames []string
			gate := func(name string, f func() (io.ReadCloser, string, error)) (io.ReadCloser, string, error) {
				gatedNames = append(gatedNames, name)
				return f()
			}

			res, err := newResolver(ds, ag, ffm, gate).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar5"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.extErr).To(HaveOccurred())
			Expect(gatedNames).To(Equal([]string{"failAgent"}))
		})

		Describe("with albums in two libraries", func() {
			var libDirs map[int]string

			// putLibraryAlbum stores an album in libID's folder rel, creating rel and images on disk.
			putLibraryAlbum := func(libID int, albumID, rel string, images ...string) model.Album {
				dir := filepath.Join(libDirs[libID], rel)
				Expect(os.MkdirAll(dir, 0o755)).To(Succeed())
				for _, img := range images {
					Expect(os.WriteFile(filepath.Join(dir, img), []byte(img), 0o600)).To(Succeed())
				}
				fid := putLibraryFolder(ctx, ds, libID, rel, images...)
				return model.Album{ID: albumID, Name: albumID, LibraryID: libID, FolderIDs: []string{fid}}
			}

			BeforeEach(func() {
				root := GinkgoT().TempDir()
				libDirs = map[int]string{1: filepath.Join(root, "explo"), 2: filepath.Join(root, "music")}
				persistencetest.SetLibraries(ctx, ds, testFileLibPath(libDirs[1]), testFileLibPath(libDirs[2]))
			})

			It("finds artist.* in the artist folder of the library that has it", func() {
				conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "artist.*" })
				putLibraryFolder(ctx, ds, 1, ".")
				putLibraryFolder(ctx, ds, 2, "Artist")
				putArtistAlbums(ctx, ds, model.Artist{ID: "ar6", Name: "Artist"},
					putLibraryAlbum(1, "a-custom", "Custom"),
					putLibraryAlbum(2, "b-album1", "Artist/Album1"),
					putLibraryAlbum(2, "c-album2", "Artist/Album2"))
				Expect(os.WriteFile(filepath.Join(libDirs[2], "Artist", "artist.jpg"), []byte("img"), 0o600)).To(Succeed())

				res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar6"})
				Expect(err).ToNot(HaveOccurred())
				Expect(res.reader).ToNot(BeNil())
				defer res.reader.Close()
				Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("music/Artist/artist.jpg"))
			})

			It("still searches the other libraries when one cannot be opened", func() {
				conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "album/artist.*" })
				putArtistAlbums(ctx, ds, model.Artist{ID: "ar8", Name: "Artist"},
					putLibraryAlbum(1, "a-custom", "Custom"),
					putLibraryAlbum(2, "b-album1", "Artist/Album1", "artist.jpg"))
				Expect(os.RemoveAll(libDirs[1])).To(Succeed())

				res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar8"})
				Expect(err).ToNot(HaveOccurred())
				Expect(res.reader).ToNot(BeNil())
				defer res.reader.Close()
				Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("music/Artist/Album1/artist.jpg"))
			})

			It("does not settle as absent when a library that could hold the image cannot be opened", func() {
				conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "album/artist.*" })
				putArtistAlbums(ctx, ds, model.Artist{ID: "ar9", Name: "Artist"},
					putLibraryAlbum(1, "a-custom", "Custom", "artist.jpg"),
					putLibraryAlbum(2, "b-album1", "Artist/Album1"))
				Expect(os.RemoveAll(libDirs[1])).To(Succeed())
				t := &ChainTrace{}

				res, err := newResolver(ds, ag, ffm, nil).resolve(withTrace(ctx, t), model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar9"})
				Expect(err).ToNot(HaveOccurred())
				Expect(res.reader).To(BeNil())
				Expect(res.localError).To(BeTrue())
				Expect(t.Steps()).To(ContainElement(HaveField("Outcome", OutcomeUnreadable)),
					"explain must report the skipped library as indeterminate, not as a plain miss")
			})

			It("finds album/artist.* in an album folder of any library", func() {
				conf.Update(func(c *conf.Options) { c.ArtistArtPriority = "album/artist.*" })
				putArtistAlbums(ctx, ds, model.Artist{ID: "ar7", Name: "Artist"},
					putLibraryAlbum(1, "a-custom", "Custom"),
					putLibraryAlbum(2, "b-album1", "Artist/Album1", "artist.jpg"))

				res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ar", ItemID: "ar7"})
				Expect(err).ToNot(HaveOccurred())
				Expect(res.reader).ToNot(BeNil())
				defer res.reader.Close()
				Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("music/Artist/Album1/artist.jpg"))
			})
		})
	})

	Describe("radio", func() {
		It("yields an empty resolution when there is no uploaded image", func() {
			tmpDir := GinkgoT().TempDir()
			conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(tmpDir) })

			putRadio(ctx, ds, model.Radio{ID: "ra1", Name: "Radio"})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ra", ItemID: "ra1"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res).To(Equal(resolution{}))
		})

		It("resolves the uploaded image when set", func() {
			tmpDir := GinkgoT().TempDir()
			conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(tmpDir) })
			Expect(os.MkdirAll(filepath.Join(tmpDir, "artwork", "radio"), 0755)).To(Succeed())
			imgPath := filepath.Join(tmpDir, "artwork", "radio", "ra2_test.jpg")
			Expect(os.WriteFile(imgPath, []byte("uploaded radio image"), 0600)).To(Succeed())

			putRadio(ctx, ds, model.Radio{ID: "ra2", Name: "Radio", UploadedImage: "ra2_test.jpg"})

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "ra", ItemID: "ra2"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("upload"))
			Expect(res.sourcePath).To(Equal(imgPath))
		})
	})

	Describe("playlist", func() {
		// artless re-stores the albums with no folder, so they yield no grid tile.
		artless := func(ids ...string) {
			GinkgoHelper()
			for _, id := range ids {
				persistencetest.PutAlbums(ctx, ds, model.Album{ID: id, Name: id})
			}
		}

		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "cover.jpg" })
			fid := putFolder(ctx, ds, fixtureAlbumDir, "cover.jpg")
			persistencetest.PutAlbums(ctx, ds,
				model.Album{ID: "t1", Name: "T1", FolderIDs: []string{fid}},
				model.Album{ID: "t2", Name: "T2", FolderIDs: []string{fid}},
				model.Album{ID: "t3", Name: "T3", FolderIDs: []string{fid}},
				model.Album{ID: "t4", Name: "T4", FolderIDs: []string{fid}},
			)
		})

		DescribeTable("yields a generated grid from up to 4 album tiles",
			func(albumIDs []string, expectedSize int) {
				putPlaylist(ctx, ds, model.Playlist{ID: "pl1", Name: "Playlist"}, albumIDs...)

				res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pl1"})
				Expect(err).ToNot(HaveOccurred())
				Expect(res.reader).ToNot(BeNil())
				defer res.reader.Close()
				Expect(res.source).To(Equal("generated"))

				img, format, err := image.Decode(res.reader)
				Expect(err).ToNot(HaveOccurred())
				Expect(format).To(Equal("png"))
				Expect(img.Bounds().Dx()).To(Equal(expectedSize))
				Expect(img.Bounds().Dy()).To(Equal(expectedSize))
			},
			// tileSize-1: the 4-tile canvas is built as [0, tileSize-1].
			Entry("1 album -> single tile", []string{"t1"}, tileSize/2),
			Entry("2 albums -> duplicated to 4 tiles", []string{"t1", "t2"}, tileSize-1),
			Entry("3 albums -> duplicated to 4 tiles", []string{"t1", "t2", "t3"}, tileSize-1),
			Entry("4 albums -> full grid", []string{"t1", "t2", "t3", "t4"}, tileSize-1),
		)

		// The grid samples album art through the full album chain, so a playlist reaches the
		// network even with the m3u fetch off.
		It("calls the album image agents for its grid tiles when m3u art is disabled", func() {
			conf.Update(func(c *conf.Options) {
				c.EnableM3UExternalAlbumArt = false
				c.CoverArtPriority = "external"
			})
			artless("t1", "t2")
			putPlaylist(ctx, ds, model.Playlist{ID: "plgrid", Name: "Playlist"}, "t1", "t2")
			imageAgents(&fakeImageAgent{name: "failAgent", err: errors.New("boom")})
			var gatedNames []string
			gate := func(name string, f func() (io.ReadCloser, string, error)) (io.ReadCloser, string, error) {
				gatedNames = append(gatedNames, name)
				return f()
			}

			_, err := newResolver(ds, ag, ffm, gate).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plgrid"})
			Expect(err).ToNot(HaveOccurred())
			Expect(gatedNames).To(Equal([]string{"failAgent", "failAgent"}), "one lookup per sampled album")
		})

		It("resolves the uploaded image before the generated grid", func() {
			tmpDir := GinkgoT().TempDir()
			conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(tmpDir) })
			Expect(os.MkdirAll(filepath.Join(tmpDir, "artwork", "playlist"), 0755)).To(Succeed())
			imgPath := filepath.Join(tmpDir, "artwork", "playlist", "plu_test.jpg")
			Expect(os.WriteFile(imgPath, []byte("uploaded playlist image"), 0600)).To(Succeed())

			putPlaylist(ctx, ds, model.Playlist{ID: "plu", Name: "Playlist", UploadedImage: "plu_test.jpg"}, "t1", "t2")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plu"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("upload"))
			Expect(res.sourcePath).To(Equal(imgPath))
		})

		It("resolves a sidecar image next to the playlist file before the grid", func() {
			plDir := GinkgoT().TempDir()
			Expect(os.WriteFile(filepath.Join(plDir, "list.m3u"), []byte("#EXTM3U"), 0600)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(plDir, "list.jpg"), []byte("sidecar image"), 0600)).To(Succeed())

			putPlaylist(ctx, ds, model.Playlist{ID: "pls", Name: "Playlist", Path: filepath.Join(plDir, "list.m3u")}, "t1", "t2")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pls"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("folder"))
			Expect(filepath.ToSlash(res.sourcePath)).To(HaveSuffix("list.jpg"))
		})

		It("serves a local ExternalImageURL as a file-backed reference (staleness-checked)", func() {
			dir := GinkgoT().TempDir()
			imgPath := filepath.Join(dir, "cover.png")
			Expect(os.WriteFile(imgPath, []byte("local external image"), 0600)).To(Succeed())

			putPlaylist(ctx, ds, model.Playlist{ID: "pll", Name: "Playlist", ExternalImageURL: imgPath}, "t1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pll"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("folder"))
			Expect(res.sourcePath).To(Equal(imgPath))
			Expect(res.refMtime).To(BeNumerically(">", 0))
		})

		It("keeps the previous state when the libraries cannot be read to check a playlist image", func() {
			tests.SkipOnWindows("symlink semantics")
			libDir := GinkgoT().TempDir()
			Expect(ds.Library().Put(ctx, &model.Library{ID: 2, Name: "Plain", Path: libDir})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(libDir, "art"), 0700)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(libDir, "art", "real.png"), []byte("image"), 0600)).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(libDir, "lists"), 0700)).To(Succeed())
			link := filepath.Join(libDir, "lists", "cover.jpg")
			Expect(os.Symlink(filepath.Join(libDir, "art", "real.png"), link)).To(Succeed())

			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			res, ok := newResolver(ds, ag, ffm, nil).resolvePlaylistFile(cancelled, link)
			Expect(ok).To(BeFalse())
			Expect(res.localError).To(BeTrue())
		})

		It("does not treat a library with an empty path as the working directory", func() {
			tests.SkipOnWindows("symlink semantics")
			baseDir, err := filepath.EvalSymlinks(GinkgoT().TempDir())
			Expect(err).ToNot(HaveOccurred())
			GinkgoT().Chdir(baseDir)
			Expect(ds.Library().Put(ctx, &model.Library{ID: 2, Name: "Empty"})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(baseDir, "art"), 0700)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(baseDir, "art", "real.png"), []byte("image"), 0600)).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(baseDir, "lists"), 0700)).To(Succeed())
			link := filepath.Join(baseDir, "lists", "cover.jpg")
			Expect(os.Symlink(filepath.Join(baseDir, "art", "real.png"), link)).To(Succeed())

			_, ok := newResolver(ds, ag, ffm, nil).resolvePlaylistFile(ctx, link)
			Expect(ok).To(BeFalse())
		})

		It("accepts a playlist image linked to another folder of a library set with a relative path", func() {
			tests.SkipOnWindows("symlink semantics")
			libDir, err := filepath.EvalSymlinks(GinkgoT().TempDir()) // as the working directory reports it
			Expect(err).ToNot(HaveOccurred())
			GinkgoT().Chdir(filepath.Dir(libDir))
			Expect(ds.Library().Put(ctx, &model.Library{ID: 2, Name: "Relative", Path: filepath.Base(libDir)})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(libDir, "art"), 0700)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(libDir, "art", "real.png"), []byte("image"), 0600)).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(libDir, "lists"), 0700)).To(Succeed())
			link := filepath.Join(libDir, "lists", "cover.jpg")
			Expect(os.Symlink(filepath.Join(libDir, "art", "real.png"), link)).To(Succeed())

			for _, path := range []string{link, filepath.Join(filepath.Base(libDir), "lists", "cover.jpg")} {
				res, ok := newResolver(ds, ag, ffm, nil).resolvePlaylistFile(ctx, path)
				Expect(ok).To(BeTrue(), path)
				res.reader.Close()
			}
		})

		DescribeTable("checks where a symlinked playlist image points",
			func(sidecar bool, target func(libDir, outsideDir string) string, served bool) {
				tests.SkipOnWindows("symlink semantics")
				artless("t1") // no grid tiles, so only the linked image could produce a reader
				libDir, outsideDir := GinkgoT().TempDir(), GinkgoT().TempDir()
				Expect(ds.Library().Put(ctx, &model.Library{ID: 2, Name: "Plain", Path: libDir})).To(Succeed())
				Expect(os.WriteFile(filepath.Join(libDir, "real.png"), []byte("image"), 0600)).To(Succeed())
				Expect(os.WriteFile(filepath.Join(libDir, "config.ini"), []byte("password=secret"), 0600)).To(Succeed())
				Expect(os.WriteFile(filepath.Join(outsideDir, "secret.jpg"), []byte("secret"), 0600)).To(Succeed())
				Expect(os.WriteFile(filepath.Join(outsideDir, "passwd"), []byte("secret"), 0600)).To(Succeed())
				pl := model.Playlist{ID: "plsym", Name: "Playlist"}
				link := filepath.Join(libDir, "cover.jpg")
				if sidecar {
					pl.Path = filepath.Join(libDir, "list.m3u")
					Expect(os.WriteFile(pl.Path, []byte("#EXTM3U"), 0600)).To(Succeed())
					link = filepath.Join(libDir, "list.jpg")
				} else {
					pl.ExternalImageURL = link
				}
				Expect(os.Symlink(target(libDir, outsideDir), link)).To(Succeed())

				putPlaylist(ctx, ds, pl, "t1")

				res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plsym"})
				Expect(err).ToNot(HaveOccurred())
				if !served {
					Expect(res.reader).To(BeNil())
					return
				}
				Expect(res.reader).ToNot(BeNil())
				defer res.reader.Close()
				Expect(io.ReadAll(res.reader)).To(Equal([]byte("image")))
			},
			Entry("serves an ExternalImageURL image inside the library",
				false, func(lib, _ string) string { return filepath.Join(lib, "real.png") }, true),
			Entry("never serves an ExternalImageURL image outside the library",
				false, func(_, out string) string { return filepath.Join(out, "secret.jpg") }, false),
			Entry("never serves an ExternalImageURL non-image file outside the library",
				false, func(_, out string) string { return filepath.Join(out, "passwd") }, false),
			Entry("never serves an ExternalImageURL non-image file inside the library",
				false, func(lib, _ string) string { return filepath.Join(lib, "config.ini") }, false),
			Entry("serves a sidecar image inside the library",
				true, func(lib, _ string) string { return filepath.Join(lib, "real.png") }, true),
			Entry("never serves a sidecar image outside the library",
				true, func(_, out string) string { return filepath.Join(out, "secret.jpg") }, false),
		)

		It("never opens a local ExternalImageURL that is not an image file", func() {
			artless("t1") // no grid tiles, so only the local file could produce a reader
			dir := GinkgoT().TempDir()
			secretPath := filepath.Join(dir, "config.ini")
			Expect(os.WriteFile(secretPath, []byte("password=secret"), 0600)).To(Succeed())

			putPlaylist(ctx, ds, model.Playlist{ID: "plni", Name: "Playlist", ExternalImageURL: secretPath}, "t1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plni"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.sourcePath).ToNot(Equal(secretPath))
		})

		It("gates the m3u fetch and traces its transient failure even when album sampling adds its own steps", func() {
			conf.Update(func(c *conf.Options) { c.EnableM3UExternalAlbumArt = true })
			artless("t1") // the sampled album yields no tile, so the m3u failure is what forced the retry

			putPlaylist(ctx, ds, model.Playlist{ID: "plm3u", Name: "Playlist", ExternalImageURL: "http://example.com/cover.jpg"}, "t1")

			var gatedNames []string
			gate := func(name string, _ func() (io.ReadCloser, string, error)) (io.ReadCloser, string, error) {
				gatedNames = append(gatedNames, name)
				return nil, "", errors.New("network down")
			}

			trace := &ChainTrace{}
			res, err := newResolver(ds, ag, ffm, gate).resolve(withTrace(ctx, trace),
				model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plm3u"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).To(HaveOccurred())
			Expect(gatedNames).To(Equal([]string{"m3u"}), "the playlist URL fetch is gated under \"m3u\"")

			steps := trace.Steps()
			var m3u *TraceStep
			for i := range steps {
				if steps[i].Candidate == ExternalPrefix+"m3u" && steps[i].Outcome == OutcomeError {
					m3u = &steps[i]
				}
			}
			Expect(m3u).ToNot(BeNil(), "the m3u fetch error must be traced at its source, not left to the empty-trace fallback")
			Expect(m3u.Detail).To(Equal("network down"),
				"the trace must carry the underlying error so explain can tell a timeout from an HTTP error")
		})

		It("treats a missing local ExternalImageURL as a definitive miss, not extError", func() {
			artless("t1") // no grid tiles, so the local-file miss is what surfaces

			putPlaylist(ctx, ds, model.Playlist{ID: "plm", Name: "Playlist", ExternalImageURL: "/nonexistent/path/cover.jpg"}, "t1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plm"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		It("treats an ExternalImageURL 404 as a definitive miss and falls through to the grid", func() {
			conf.Update(func(c *conf.Options) { c.EnableM3UExternalAlbumArt = true })
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			putPlaylist(ctx, ds, model.Playlist{ID: "pl404", Name: "Playlist", ExternalImageURL: srv.URL}, "t1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pl404"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).ToNot(BeNil())
			defer res.reader.Close()
			Expect(res.source).To(Equal("generated"))
			Expect(res.extErr).ToNot(HaveOccurred())
		})

		// A local resolver holds no agents: reaching the external branch would panic, not degrade.
		It("skips the external step instead of dereferencing absent agents", func() {
			conf.Update(func(c *conf.Options) { c.CoverArtPriority = "external" })
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "alx", Name: "Album"})

			res, err := newLocalResolver(ds, ffm).resolve(ctx, model.ArtworkQueueItem{ItemKind: "al", ItemID: "alx"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).ToNot(HaveOccurred(), "a skipped step is not a failed one")
		})

		// The worker resolving the same playlist is asserted alongside, so this cannot pass vacuously.
		It("resolves a playlist locally without fetching remotely or building the grid", func() {
			conf.Update(func(c *conf.Options) { c.EnableM3UExternalAlbumArt = true })
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			putPlaylist(ctx, ds, model.Playlist{ID: "pllocal", Name: "Playlist", ExternalImageURL: srv.URL}, "t1")
			item := model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pllocal"}

			res, err := newLocalResolver(ds, ffm).resolve(ctx, item)
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil(), "no local source, and the grid is worker-only")
			Expect(hits.Load()).To(BeZero(), "a request must never reach the network")

			worker, err := newResolver(ds, ag, ffm, nil).resolve(ctx, item)
			Expect(err).ToNot(HaveOccurred())
			Expect(worker.reader).ToNot(BeNil())
			defer worker.reader.Close()
			Expect(worker.source).To(Equal("generated"), "the worker does build the grid")
			Expect(hits.Load()).To(Equal(int32(1)), "and the worker does fetch")
		})

		It("treats an ExternalImageURL 500 as a transient failure and sets extError", func() {
			conf.Update(func(c *conf.Options) { c.EnableM3UExternalAlbumArt = true })
			artless("t1") // no grid tiles, so the external failure is what surfaces
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer srv.Close()

			putPlaylist(ctx, ds, model.Playlist{ID: "pl500", Name: "Playlist", ExternalImageURL: srv.URL}, "t1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pl500"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.extErr).To(HaveOccurred())
		})

		It("yields an empty resolution when no album has art", func() {
			artless("empty1")
			putPlaylist(ctx, ds, model.Playlist{ID: "pl2", Name: "Playlist"}, "empty1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pl2"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.source).To(BeEmpty())
		})

		It("skips a grid tile whose declared dimensions are a decompression bomb", func() {
			libRoot := GinkgoT().TempDir()
			Expect(os.MkdirAll(filepath.Join(libRoot, "bomb"), 0755)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(libRoot, "bomb", "cover.jpg"), pngHeaderWithDims(50000, 50000), 0600)).To(Succeed())
			useLibrary(ctx, ds, libRoot)
			persistencetest.PutAlbums(ctx, ds, model.Album{ID: "t1", Name: "T1", FolderIDs: []string{putFolder(ctx, ds, "bomb", "cover.jpg")}})

			putPlaylist(ctx, ds, model.Playlist{ID: "plbomb", Name: "Playlist"}, "t1")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "plbomb"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res.reader).To(BeNil())
			Expect(res.source).To(BeEmpty())
		})

		It("does not resolve as absent when every sampled album fails to resolve", func() {
			// The tracks point at albums that are not stored, so every tile fails non-externally.
			putPlaylist(ctx, ds, model.Playlist{ID: "pl3", Name: "Playlist"}, "missing1", "missing2")

			res, err := newResolver(ds, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pl3"})
			Expect(err).To(HaveOccurred())
			Expect(res).To(Equal(resolution{}))
		})

		It("returns an error when the playlist tracks cannot be loaded", func() {
			putPlaylist(ctx, ds, model.Playlist{ID: "pl4", Name: "Playlist"})
			noTracks := persistencetest.Stub(ds, persistencetest.Repos{Playlist: func(r model.PlaylistRepository) model.PlaylistRepository {
				return &noTracksPlaylistRepo{PlaylistRepository: r}
			}})

			res, err := newResolver(noTracks, ag, ffm, nil).resolve(ctx, model.ArtworkQueueItem{ItemKind: "pl", ItemID: "pl4"})
			Expect(err).To(HaveOccurred())
			Expect(res).To(Equal(resolution{}))
		})
	})
})

// noTracksPlaylistRepo stands in for a playlist whose track repository cannot be built.
type noTracksPlaylistRepo struct{ model.PlaylistRepository }

func (noTracksPlaylistRepo) Tracks(context.Context, string, bool) model.PlaylistTrackRepository {
	return nil
}

// decodeTile runs before the processor's own guards, so it must enforce the caps itself.
var _ = Describe("decodeTile", func() {
	It("rejects a decompression bomb before the full decode", func() {
		data := pngHeaderWithDims(50000, 50000) // 2.5 gigapixels, far above the cap
		_, err := decodeTile(io.NopCloser(bytes.NewReader(data)))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("dimensions"))
	})

	It("rejects a tile larger than the size cap", func() {
		data := bytes.Repeat([]byte{0}, int(maxImageBytes())+1)
		_, err := decodeTile(io.NopCloser(bytes.NewReader(data)))
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Explainable", func() {
	It("is true for the kinds the resolver walks", func() {
		Expect(Explainable(model.KindArtistArtwork)).To(BeTrue())
		Expect(Explainable(model.KindAlbumArtwork)).To(BeTrue())
		Expect(Explainable(model.KindDiscArtwork)).To(BeTrue())
		Expect(Explainable(model.KindMediaFileArtwork)).To(BeTrue())
	})

	It("is false for the kinds resolved from a fixed internal order", func() {
		Expect(Explainable(model.KindPlaylistArtwork)).To(BeFalse())
		Expect(Explainable(model.KindRadioArtwork)).To(BeFalse())
	})
})

var _ = Describe("MayFetchExternal", func() {
	BeforeEach(func() {
		conf.Update(func(c *conf.Options) {
			c.CoverArtPriority = "cover.*, embedded"
			c.ArtistArtPriority = "artist.*"
			c.EnableM3UExternalAlbumArt = false
		})
	})

	It("is true for the kinds whose chain includes the external candidate", func() {
		conf.Update(func(c *conf.Options) {
			c.CoverArtPriority = "cover.*, external"
			c.ArtistArtPriority = "artist.*, external"
		})
		Expect(MayFetchExternal(model.KindAlbumArtwork)).To(BeTrue())
		Expect(MayFetchExternal(model.KindArtistArtwork)).To(BeTrue())
	})

	It("is false for a chain with no external candidate", func() {
		Expect(MayFetchExternal(model.KindAlbumArtwork)).To(BeFalse())
		Expect(MayFetchExternal(model.KindArtistArtwork)).To(BeFalse())
	})

	It("is true for playlists when the m3u image fetch is enabled", func() {
		conf.Update(func(c *conf.Options) { c.EnableM3UExternalAlbumArt = true })
		Expect(MayFetchExternal(model.KindPlaylistArtwork)).To(BeTrue())
	})

	It("is true for playlists whose grid tiles resolve through an external album chain", func() {
		conf.Update(func(c *conf.Options) { c.CoverArtPriority = "cover.*, external" })
		Expect(MayFetchExternal(model.KindPlaylistArtwork)).To(BeTrue())
	})

	It("is false for playlists with both paths off", func() {
		Expect(MayFetchExternal(model.KindPlaylistArtwork)).To(BeFalse())
	})

	It("is false for the kinds that only read local files", func() {
		conf.Update(func(c *conf.Options) {
			c.CoverArtPriority = "external"
			c.ArtistArtPriority = "external"
			c.EnableM3UExternalAlbumArt = true
		})
		Expect(MayFetchExternal(model.KindRadioArtwork)).To(BeFalse())
		Expect(MayFetchExternal(model.KindMediaFileArtwork)).To(BeFalse())
	})
})

var _ = Describe("ExternalLookupsPerItem", func() {
	count := ImageAgentCount{Artist: 3, Album: 2}

	BeforeEach(func() {
		conf.Update(func(c *conf.Options) {
			c.CoverArtPriority = "cover.*, external"
			c.ArtistArtPriority = "artist.*, external"
			c.EnableM3UExternalAlbumArt = false
		})
	})

	It("bills one call per agent, since the walk only stops early on a hit", func() {
		Expect(ExternalLookupsPerItem(model.KindArtistArtwork, count)).To(Equal(int64(3)))
		Expect(ExternalLookupsPerItem(model.KindAlbumArtwork, count)).To(Equal(int64(2)))
	})

	It("bills a playlist for every album its grid samples", func() {
		Expect(ExternalLookupsPerItem(model.KindPlaylistArtwork, count)).
			To(Equal(int64(PlaylistGridSamples) * 2))
	})

	It("adds the m3u image fetch on top of the grid", func() {
		conf.Update(func(c *conf.Options) { c.EnableM3UExternalAlbumArt = true })
		Expect(ExternalLookupsPerItem(model.KindPlaylistArtwork, count)).
			To(Equal(int64(PlaylistGridSamples)*2 + 1))
	})

	It("bills only the m3u fetch when the album chain stays local", func() {
		conf.Update(func(c *conf.Options) {
			c.CoverArtPriority = "cover.*"
			c.EnableM3UExternalAlbumArt = true
		})
		Expect(ExternalLookupsPerItem(model.KindPlaylistArtwork, count)).To(Equal(int64(1)))
	})

	It("still bills a call when no agent is visible, which plugins never are offline", func() {
		none := ImageAgentCount{}
		Expect(ExternalLookupsPerItem(model.KindArtistArtwork, none)).To(Equal(int64(1)))
		Expect(ExternalLookupsPerItem(model.KindAlbumArtwork, none)).To(Equal(int64(1)))
		Expect(ExternalLookupsPerItem(model.KindPlaylistArtwork, none)).
			To(Equal(int64(PlaylistGridSamples)))
	})

	It("is zero whenever the kind reaches no agent at all", func() {
		conf.Update(func(c *conf.Options) {
			c.CoverArtPriority = "cover.*"
			c.ArtistArtPriority = "artist.*"
		})
		Expect(ExternalLookupsPerItem(model.KindArtistArtwork, count)).To(BeZero())
		Expect(ExternalLookupsPerItem(model.KindAlbumArtwork, count)).To(BeZero())
		Expect(ExternalLookupsPerItem(model.KindPlaylistArtwork, count)).To(BeZero())
		Expect(ExternalLookupsPerItem(model.KindRadioArtwork, count)).To(BeZero())
	})
})

// extractHookFFmpeg runs onExtract when the tag is extracted, to land an edit mid-resolve.
type extractHookFFmpeg struct {
	*tests.MockFFmpeg
	onExtract func()
}

func (f *extractHookFFmpeg) ExtractImage(ctx context.Context, path string) (io.ReadCloser, error) {
	f.onExtract()
	return f.MockFFmpeg.ExtractImage(ctx, path)
}

// An edit that lands while the worker takes the bytes must leave refMtime older than the edit, so
// openOriginal's mtime check re-resolves instead of serving the old bytes as current.
var _ = Describe("refMtime with an edit during the resolve", func() {
	var (
		dir          string
		lib          libraryView
		before, edit time.Time
	)

	BeforeEach(func() {
		dir = GinkgoT().TempDir()
		lib = libraryView{FS: osDirFS{os.DirFS(dir)}, absRoot: dir}
		before = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		edit = before.Add(time.Hour)
	})

	writeFile := func(name, data string, mtime time.Time) {
		p := filepath.Join(dir, name)
		Expect(os.WriteFile(p, []byte(data), 0o600)).To(Succeed())
		Expect(os.Chtimes(p, mtime, mtime)).To(Succeed())
	}

	It("embedded: records the mtime from before the tag was extracted", func() {
		writeFile("track.mp3", "not audio, so the taglib read misses", before)
		ffm := &extractHookFFmpeg{MockFFmpeg: tests.NewMockFFmpeg("image bytes"), onExtract: func() {
			p := filepath.Join(dir, "track.mp3")
			Expect(os.Chtimes(p, edit, edit)).To(Succeed())
		}}

		res, ok := resolveEmbedded(GinkgoT().Context(), lib, ffm, "track.mp3")
		Expect(ok).To(BeTrue())
		defer res.reader.Close()
		Expect(res.refMtime).To(Equal(before.UnixNano()))
	})

	It("folder: records the mtime of the opened file, not of a file renamed over it", func() {
		tests.SkipOnWindows("it blocks a rename over an open file, so this race cannot happen there")
		writeFile("cover.jpg", "old image", before)
		sf := func() (io.ReadCloser, string, error) {
			f, err := lib.FS.Open("cover.jpg")
			Expect(err).ToNot(HaveOccurred())
			writeFile("cover.new", "new image", edit)
			Expect(os.Rename(filepath.Join(dir, "cover.new"), filepath.Join(dir, "cover.jpg"))).To(Succeed())
			return f, "cover.jpg", nil
		}

		res, ok := resolveFolderSource(lib, sf)
		Expect(ok).To(BeTrue())
		defer res.reader.Close()
		data, err := io.ReadAll(res.reader)
		Expect(err).ToNot(HaveOccurred())
		Expect(string(data)).To(Equal("old image"))
		Expect(res.refMtime).To(Equal(before.UnixNano()))
	})
})
