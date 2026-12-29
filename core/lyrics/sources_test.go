package lyrics

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"
	"time"

	"github.com/navidrome/navidrome/core/storage"
	"github.com/navidrome/navidrome/core/storage/storagetest"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"golang.org/x/text/unicode/norm"
)

var _ = Describe("sources", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	// captureLogs sends log entries at the given level to the returned hook, until the spec ends.
	captureLogs := func(level log.Level) *test.Hook {
		l, hook := test.NewNullLogger()
		prevLevel := log.CurrentLevel()
		// Swap the logger before raising the level, so low-level entries reach the hook.
		prevLogger := log.SetDefaultLogger(l)
		log.SetLevel(level)
		DeferCleanup(func() {
			log.SetDefaultLogger(prevLogger)
			log.SetLevel(prevLevel)
		})
		return hook
	}

	Describe("fromEmbedded", func() {
		It("should return nothing for a media file with no lyrics", func() {
			mf := model.MediaFile{}
			lyrics, err := fromEmbedded(ctx, &mf)

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(BeEmpty())
		})

		It("should return an error if somehow the JSON is bad", func() {
			mf := model.MediaFile{Lyrics: "["}
			lyrics, err := fromEmbedded(ctx, &mf)

			Expect(lyrics).To(BeEmpty())
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("fromExternalFile", func() {
		var fixturesDir string

		BeforeEach(func() {
			// tests.Init sets CWD to the repo root, so "tests/fixtures" resolves correctly.
			abs, err := filepath.Abs("tests/fixtures")
			Expect(err).ToNot(HaveOccurred())
			fixturesDir = abs
		})

		mf := func(name string) *model.MediaFile {
			return &model.MediaFile{LibraryPath: fixturesDir, Path: name}
		}

		It("should only read files from the folder's list of lyrics files", func() {
			lyrics, err := fromExternalFile(ctx, mf("test.mp3"), []string{"test.lrc"}, ".lrc")
			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).ToNot(BeEmpty())

			lyrics, err = fromExternalFile(ctx, mf("test.mp3"), []string{"test.lrc"}, ".txt")
			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(BeEmpty())

			lyrics, err = fromExternalFile(ctx, mf("test.mp3"), []string{}, ".lrc")
			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(BeEmpty())
		})

		It("should open the expected file name when the listed one differs in case", func() {
			lyrics, err := fromExternalFile(ctx, mf("test.mp3"), []string{"TEST.LRC"}, ".lrc")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).ToNot(BeEmpty())
		})

		It("should match a listed file stored in another Unicode normalization form", func() {
			dir := GinkgoT().TempDir()
			Expect(os.WriteFile(filepath.Join(dir, "Caf\u00e9.lrc"), []byte("[00:01.00]Composed name"), 0600)).To(Succeed())

			lyrics, err := fromExternalFile(ctx, &model.MediaFile{LibraryPath: dir, Path: "Caf\u00e9.mp3"}, []string{"Cafe\u0301.lrc"}, ".lrc")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).ToNot(BeEmpty())
		})

		It("should not use another track's sidecar on case-sensitive filesystems", func() {
			dir := GinkgoT().TempDir()
			Expect(os.WriteFile(filepath.Join(dir, "Song.lrc"), []byte("[00:01.00]Other track"), 0600)).To(Succeed())
			if _, err := os.Stat(filepath.Join(dir, "song.lrc")); err == nil {
				Skip("filesystem is case-insensitive")
			}

			lyrics, err := fromExternalFile(ctx, &model.MediaFile{LibraryPath: dir, Path: "song.mp3"}, []string{"Song.lrc"}, ".lrc")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(BeEmpty())
		})

		Context("with a size cap", func() {
			const lyricLine = "[00:01.00]Some line\n" // 20 bytes

			BeforeEach(func() {
				prevMax := maxLyricsFileSize
				maxLyricsFileSize = 2 * int64(len(lyricLine))
				DeferCleanup(func() { maxLyricsFileSize = prevMax })
			})

			lyricsOfSize := func(lines int) (model.LyricList, error) {
				dir := GinkgoT().TempDir()
				contents := strings.Repeat(lyricLine, lines)
				Expect(os.WriteFile(filepath.Join(dir, "song.lrc"), []byte(contents), 0600)).To(Succeed())
				return fromExternalFile(ctx, &model.MediaFile{LibraryPath: dir, Path: "song.mp3"}, nil, ".lrc")
			}

			It("reads a file at the cap", func() {
				lyrics, err := lyricsOfSize(2)

				Expect(err).ToNot(HaveOccurred())
				Expect(lyrics).To(HaveLen(1))
				Expect(lyrics[0].Line).To(HaveLen(2))
			})

			It("ignores a file over the cap and logs a warning", func() {
				hook := captureLogs(log.LevelWarn)

				lyrics, err := lyricsOfSize(3)

				Expect(err).ToNot(HaveOccurred())
				Expect(lyrics).To(BeNil())
				entry := hook.LastEntry()
				Expect(entry).ToNot(BeNil())
				Expect(entry.Level).To(Equal(logrus.WarnLevel))
				Expect(entry.Data).To(HaveKeyWithValue("file", "song.lrc"))
			})
		})

		It("should return nil when a listed file was deleted since the scan", func() {
			lyrics, err := fromExternalFile(ctx, mf("test.mp3"), []string{"test.gone"}, ".gone")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(BeEmpty())
		})

		It("should return nil for lyrics that don't exist", func() {
			lyrics, err := fromExternalFile(ctx, mf("01 Invisible (RED) Edit Version.mp3"), nil, ".lrc")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(BeEmpty())
		})

		// fromExternalFile delegates format parsing to model.ParseLyrics; the
		// per-format parser output is covered exhaustively in the model package.
		// Here we only verify each suffix is read from the library FS and routed.
		DescribeTable("should read the sidecar file and route its suffix to a parser",
			func(name, suffix string, expectSynced bool) {
				lyrics, err := fromExternalFile(ctx, mf(name), nil, suffix)

				Expect(err).ToNot(HaveOccurred())
				Expect(lyrics).ToNot(BeEmpty())
				Expect(lyrics[0].Line).ToNot(BeEmpty())
				Expect(lyrics[0].Synced).To(Equal(expectSynced))
			},
			Entry(".lrc synced", "test.mp3", ".lrc", true),
			Entry(".elrc enhanced", "test.mp3", ".elrc", true),
			Entry(".txt plain", "test.mp3", ".txt", false),
			Entry(".srt subtitles", "test.mp3", ".srt", true),
			Entry(".ttml multilingual", "test.mp3", ".ttml", true),
			Entry(".yaml lyricsfile", "test.mp3", ".yaml", true),
		)

		It("should handle LRC files with UTF-8 BOM marker (issue #4631)", func() {
			lyrics, err := fromExternalFile(ctx, mf("bom-test.mp3"), nil, ".lrc")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(HaveLen(1))
			Expect(lyrics[0].Synced).To(BeTrue(), "Lyrics with BOM marker should be recognized as synced")
			Expect(lyrics[0].Line).To(HaveLen(1))
			Expect(lyrics[0].Line[0].Start).To(Equal(new(int64(0))))
			Expect(lyrics[0].Line[0].Value).To(ContainSubstring("作曲"))
		})

		It("should handle UTF-16 LE encoded LRC files", func() {
			lyrics, err := fromExternalFile(ctx, mf("bom-utf16-test.mp3"), nil, ".lrc")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(HaveLen(1))
			Expect(lyrics[0].Synced).To(BeTrue(), "UTF-16 encoded lyrics should be recognized as synced")
			Expect(lyrics[0].Line).To(HaveLen(2))
			Expect(lyrics[0].Line[0].Start).To(Equal(new(int64(18800))))
			Expect(lyrics[0].Line[0].Value).To(Equal("We're no strangers to love"))
			Expect(lyrics[0].Line[1].Start).To(Equal(new(int64(22801))))
			Expect(lyrics[0].Line[1].Value).To(Equal("You know the rules and so do I"))
		})

		It("should handle TTML files with UTF-8 BOM marker", func() {
			lyrics, err := fromExternalFile(ctx, mf("bom-test.mp3"), nil, ".ttml")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(HaveLen(1))
			Expect(lyrics[0].Kind).To(Equal("main"))
			Expect(lyrics[0].Synced).To(BeTrue())
			Expect(lyrics[0].Line).To(HaveLen(1))
			Expect(lyrics[0].Line[0].Start).To(Equal(new(int64(0))))
			Expect(lyrics[0].Line[0].Value).To(Equal("BOM test line"))
		})

		It("should handle UTF-16 BE encoded TTML files", func() {
			lyrics, err := fromExternalFile(ctx, mf("bom-utf16-test.mp3"), nil, ".ttml")

			Expect(err).ToNot(HaveOccurred())
			Expect(lyrics).To(HaveLen(1))
			Expect(lyrics[0].Kind).To(Equal("main"))
			Expect(lyrics[0].Synced).To(BeTrue())
			Expect(lyrics[0].Line).To(HaveLen(2))
			Expect(lyrics[0].Line[0].Start).To(Equal(new(int64(18800))))
			Expect(lyrics[0].Line[0].Value).To(Equal("UTF16 line one"))
			Expect(lyrics[0].Line[1].Start).To(Equal(new(int64(22801))))
			Expect(lyrics[0].Line[1].Value).To(Equal("UTF16 line two"))
		})
	})

	Describe("FileTiming", func() {
		var libDir string

		BeforeEach(func() {
			libDir = GinkgoT().TempDir()
		})

		timingOf := func(name string) model.LyricsTiming {
			GinkgoHelper()
			store, err := storage.For(libDir)
			Expect(err).ToNot(HaveOccurred())
			fsys, err := store.FS()
			Expect(err).ToNot(HaveOccurred())
			return FileTiming(ctx, fsys, name)
		}

		DescribeTable("classifies the lyrics in a sidecar",
			func(name, contents string, want model.LyricsTiming) {
				Expect(os.WriteFile(filepath.Join(libDir, name), []byte(contents), 0600)).To(Succeed())
				Expect(timingOf(name)).To(Equal(want))
			},
			Entry("enhanced LRC", "song.lrc", "[00:01.00]<00:01.00>La <00:01.50>la", model.LyricsTimingWord),
			Entry("LRC", "song.lrc", "[00:01.00]La la", model.LyricsTimingLine),
			Entry("SRT, by its suffix", "song.srt", "1\n00:00:01,000 --> 00:00:02,000\nLa la\n", model.LyricsTimingLine),
			Entry("text", "song.txt", "La la", model.LyricsTimingPlain),
			Entry("empty file", "song.lrc", "", model.LyricsTiming("")),
		)

		It("returns no timing for a sidecar that links outside the library", func() {
			tests.SkipOnWindows("symlink semantics")
			outside := filepath.Join(GinkgoT().TempDir(), "canary.txt")
			Expect(os.WriteFile(outside, []byte("outside the library"), 0600)).To(Succeed())
			Expect(os.Symlink(outside, filepath.Join(libDir, "song.txt"))).To(Succeed())

			Expect(timingOf("song.txt")).To(BeEmpty())
		})
	})

	Describe("fromExternalFile with a symlinked sidecar", func() {
		var libDir, outsideDir string

		BeforeEach(func() {
			tests.SkipOnWindows("symlink semantics")
			libDir = GinkgoT().TempDir()
			outsideDir = GinkgoT().TempDir()
			Expect(os.WriteFile(filepath.Join(outsideDir, "canary.txt"), []byte("outside the library"), 0600)).To(Succeed())
		})

		lyricsOf := func(trackPath string, folderFiles []string) model.LyricList {
			mf := &model.MediaFile{LibraryPath: libDir, Path: trackPath}
			lyrics, err := fromExternalFile(ctx, mf, folderFiles, ".txt")
			Expect(err).ToNot(HaveOccurred())
			return lyrics
		}

		DescribeTable("does not read a sidecar that links outside the library",
			func(folderFiles []string) {
				Expect(os.Symlink(filepath.Join(outsideDir, "canary.txt"), filepath.Join(libDir, "song.txt"))).To(Succeed())

				Expect(lyricsOf("song.mp3", folderFiles)).To(BeEmpty())
			},
			Entry("when the scan listed it", []string{"song.txt"}),
			Entry("when the folder was not scanned yet", nil),
		)

		It("does not read a sidecar that links outside the library through a relative path", func() {
			rel, err := filepath.Rel(libDir, filepath.Join(outsideDir, "canary.txt"))
			Expect(err).ToNot(HaveOccurred())
			Expect(os.Symlink(rel, filepath.Join(libDir, "song.txt"))).To(Succeed())

			Expect(lyricsOf("song.mp3", nil)).To(BeEmpty())
		})

		DescribeTable("reads a sidecar that links to a file in the same library",
			func(absolute bool) {
				Expect(os.MkdirAll(filepath.Join(libDir, "lyrics"), 0700)).To(Succeed())
				Expect(os.MkdirAll(filepath.Join(libDir, "album"), 0700)).To(Succeed())
				target := filepath.Join(libDir, "lyrics", "song.txt")
				Expect(os.WriteFile(target, []byte("inside the library"), 0600)).To(Succeed())
				if !absolute {
					target = filepath.Join("..", "lyrics", "song.txt")
				}
				Expect(os.Symlink(target, filepath.Join(libDir, "album", "song.txt"))).To(Succeed())

				lyrics := lyricsOf("album/song.mp3", []string{"song.txt"})

				Expect(lyrics).To(HaveLen(1))
				Expect(lyrics[0].Line[0].Value).To(Equal("inside the library"))
			},
			Entry("relative link", false),
			Entry("absolute link", true),
		)

		It("rejects an open file that is not the one the sidecar path resolves to now", func() {
			Expect(os.WriteFile(filepath.Join(libDir, "song.txt"), []byte("inside the library"), 0600)).To(Succeed())
			// The file opened while song.txt still linked outside, before the link was swapped back.
			opened, err := os.Open(filepath.Join(outsideDir, "canary.txt"))
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(opened.Close)
			store, err := storage.For(libDir)
			Expect(err).ToNot(HaveOccurred())
			fsys, err := store.FS()
			Expect(err).ToNot(HaveOccurred())

			Expect(insideLibrary(fsys, "song.txt", opened)).To(BeFalse())
		})

		It("reads a sidecar in a linked album folder outside the library", func() {
			Expect(os.WriteFile(filepath.Join(outsideDir, "song.txt"), []byte("linked album"), 0600)).To(Succeed())
			Expect(os.Symlink(outsideDir, filepath.Join(libDir, "album"))).To(Succeed())

			lyrics := lyricsOf("album/song.mp3", []string{"song.txt"})

			Expect(lyrics).To(HaveLen(1))
			Expect(lyrics[0].Line[0].Value).To(Equal("linked album"))
		})
	})

	// The sidecar's file name can be in another Unicode form than the track's. See openSidecar.
	Describe("fromExternalFile with mismatched Unicode normalization", func() {
		const scheme = "fake-lyrics-norm"
		// "ガ" (katakana KA plus a dakuten) has distinct NFC and NFD forms.
		const base = "03. 鬱P feat. 初音ミク - ガ"
		const dir = "ビートルズ/Beyoncé/"

		var fsys *storagetest.FakeFS

		BeforeEach(func() {
			fsys = &storagetest.FakeFS{}
			storagetest.Register(scheme, fsys)
		})

		// lyricsFor stores the track and its sidecar under dir (kept byte-for-byte,
		// as the scanner reads it from disk) with the file names in the given forms.
		lyricsFor := func(dir string, trackForm, sidecarForm norm.Form) (model.LyricList, error) {
			trackBase := dir + trackForm.String(base)
			sidecarBase := dir + sidecarForm.String(base)
			Expect(trackBase).ToNot(Equal(sidecarBase))

			// A non-zero ModTime is required so the FakeFS directory-timestamp
			// bookkeeping settles instead of looping.
			modTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
			fsys.SetFiles(fstest.MapFS{
				trackBase + ".flac":  &fstest.MapFile{Data: []byte("audio"), ModTime: modTime},
				sidecarBase + ".lrc": &fstest.MapFile{Data: []byte("[00:18.80]We're no strangers to love"), ModTime: modTime},
			})

			mf := &model.MediaFile{LibraryPath: scheme + ":///music", Path: trackBase + ".flac"}
			return fromExternalFile(ctx, mf, []string{sidecarForm.String(base) + ".lrc"}, ".lrc")
		}

		// Only the sidecar's file name can differ in form: the folders come from the
		// scanner, so they are correct as stored and must not be re-normalized.
		DescribeTable("finds a sidecar stored in the other normalization form",
			func(dir string, trackForm, sidecarForm norm.Form) {
				lyrics, err := lyricsFor(dir, trackForm, sidecarForm)

				Expect(err).ToNot(HaveOccurred())
				Expect(lyrics).To(HaveLen(1))
				Expect(lyrics[0].Synced).To(BeTrue())
			},
			Entry("no folder, NFC track, NFD sidecar", "", norm.NFC, norm.NFD),
			Entry("no folder, NFD track, NFC sidecar", "", norm.NFD, norm.NFC),
			Entry("NFC folder, NFC track, NFD sidecar", norm.NFC.String(dir), norm.NFC, norm.NFD),
			Entry("NFC folder, NFD track, NFC sidecar", norm.NFC.String(dir), norm.NFD, norm.NFC),
			Entry("NFD folder, NFD track, NFC sidecar", norm.NFD.String(dir), norm.NFD, norm.NFC),
			Entry("NFD folder, NFC track, NFD sidecar", norm.NFD.String(dir), norm.NFC, norm.NFD),
		)

		It("logs the sidecar path that is really on disk", func() {
			hook := captureLogs(log.LevelTrace)

			_, err := lyricsFor("", norm.NFC, norm.NFD)

			Expect(err).ToNot(HaveOccurred())
			entry := hook.LastEntry()
			Expect(entry).ToNot(BeNil())
			Expect(entry.Level).To(Equal(logrus.TraceLevel))
			Expect(entry.Message).To(Equal("retrieved lyrics from external file"))
			Expect(entry.Data).To(HaveKeyWithValue("file", norm.NFD.String(base)+".lrc"))
		})
	})
})
