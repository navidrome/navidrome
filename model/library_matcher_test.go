package model_test

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("LibraryMatcher", func() {
	// Paths are written Unix-style and converted, so they use the OS separator, as filepath.Abs output does
	find := func(libs model.Libraries, path string) int {
		for i := range libs {
			libs[i].Path = filepath.FromSlash(libs[i].Path)
		}
		lib, ok := model.NewLibraryMatcher(libs).FindLibrary(filepath.FromSlash(path))
		if !ok {
			return 0
		}
		return lib.ID
	}

	DescribeTable("matches the longest library path",
		func(libs model.Libraries, path string, expectedID int) {
			Expect(find(libs, path)).To(Equal(expectedID))
		},
		Entry("nested library", model.Libraries{{ID: 1, Path: "/music"}, {ID: 2, Path: "/music-classical"}, {ID: 3, Path: "/music-classical/opera"}}, "/music-classical/opera/subdir/track.mp3", 3),
		Entry("sibling with a shared prefix", model.Libraries{{ID: 1, Path: "/music"}, {ID: 2, Path: "/music-classical"}}, "/music-classical/track.mp3", 2),
		Entry("shorter library", model.Libraries{{ID: 1, Path: "/music"}, {ID: 2, Path: "/music-classical"}}, "/music/track.mp3", 1),
		Entry("exact library root", model.Libraries{{ID: 1, Path: "/music"}, {ID: 2, Path: "/music-classical"}}, "/music-classical", 2),
		Entry("deeply nested libraries", model.Libraries{{ID: 1, Path: "/media"}, {ID: 2, Path: "/media/audio"}, {ID: 3, Path: "/media/audio/classical"}, {ID: 4, Path: "/media/audio/classical/baroque"}}, "/media/audio/classical/mozart/track.mp3", 3),
		Entry("prefix that is not a path boundary", model.Libraries{{ID: 1, Path: "/a"}, {ID: 2, Path: "/ab"}, {ID: 3, Path: "/abc"}}, "/ab/file.mp3", 2),
		Entry("special characters match literally", model.Libraries{{ID: 1, Path: "/music[test]"}, {ID: 2, Path: "/music(backup)"}}, "/music[test]/track.mp3", 1),
		Entry("library path with a trailing slash", model.Libraries{{ID: 1, Path: "/music/"}}, "/music/track.mp3", 1),
		Entry("library at the filesystem root", model.Libraries{{ID: 1, Path: "/"}}, "/music/track.mp3", 1),
		Entry("nested library under a root library", model.Libraries{{ID: 1, Path: "/"}, {ID: 2, Path: "/music"}}, "/music/track.mp3", 2),
	)

	It("does not match a path outside every library", func() {
		Expect(find(model.Libraries{{ID: 1, Path: "/music"}}, "/music-backup/track.mp3")).To(BeZero())
	})

	It("does not match anything without libraries", func() {
		Expect(find(nil, "/music/track.mp3")).To(BeZero())
	})

	It("does not reorder the caller's libraries", func() {
		libs := model.Libraries{{ID: 1, Path: "/a"}, {ID: 2, Path: "/abc"}}
		model.NewLibraryMatcher(libs)
		Expect(libs.IDs()).To(Equal([]int{1, 2}))
	})
})

var _ = Describe("LibraryRelativePath", func() {
	// Paths are built with filepath so the "absolute" cases stay absolute on every OS
	// (a Unix-style "/foo" is not absolute on Windows).
	libRoot, _ := filepath.Abs(filepath.Join("jukebox", "collection"))
	outside, _ := filepath.Abs(filepath.Join("somewhere", "else"))

	It("returns a relative path unchanged", func() {
		Expect(model.LibraryRelativePath(libRoot, "_Collection")).To(Equal("_Collection"))
	})

	It("rebases an absolute target when the library root is relative", func() {
		cwd, err := os.Getwd()
		Expect(err).ToNot(HaveOccurred())
		Expect(model.LibraryRelativePath(filepath.Join("music", "library"), filepath.Join(cwd, "music", "library", "rock"))).To(Equal("rock"))
	})

	It("rebases an absolute path that equals the library root to '.'", func() {
		Expect(model.LibraryRelativePath(libRoot, libRoot)).To(Equal("."))
	})

	It("rebases an absolute path under the library root", func() {
		Expect(model.LibraryRelativePath(libRoot, filepath.Join(libRoot, "_Collection"))).To(Equal("_Collection"))
	})

	It("handles a trailing slash on the library path", func() {
		Expect(model.LibraryRelativePath(libRoot+string(filepath.Separator), filepath.Join(libRoot, "_Collection"))).To(Equal("_Collection"))
	})

	It("leaves an absolute path outside the library root unchanged", func() {
		Expect(model.LibraryRelativePath(libRoot, outside)).To(Equal(outside))
	})

	It("returns an empty path unchanged", func() {
		Expect(model.LibraryRelativePath(libRoot, "")).To(Equal(""))
	})
})

var _ = Describe("CheckInLibrary", func() {
	var lib, outside string

	open := func(path string) *os.File {
		GinkgoHelper()
		f, err := os.Open(path)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(f.Close)
		return f
	}
	check := func(libPath, path string) (string, error) {
		return model.CheckInLibrary(libPath, path, open(path))
	}

	BeforeEach(func() {
		tests.SkipOnWindows("symlink semantics")
		var err error
		lib, err = filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).ToNot(HaveOccurred())
		outside, err = filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).ToNot(HaveOccurred())
		Expect(os.MkdirAll(filepath.Join(lib, "album"), 0700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(lib, "real.jpg"), nil, 0600)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(outside, "secret"), nil, 0600)).To(Succeed())
	})

	It("returns the target of a link that stays inside the library", func() {
		Expect(os.Symlink("../real.jpg", filepath.Join(lib, "album", "in.jpg"))).To(Succeed())
		Expect(check(lib, filepath.Join(lib, "album", "in.jpg"))).To(Equal(filepath.Join(lib, "real.jpg")))
	})

	It("rejects a link that leads out of the library", func() {
		Expect(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(lib, "album", "out.jpg"))).To(Succeed())
		_, err := check(lib, filepath.Join(lib, "album", "out.jpg"))
		Expect(err).To(MatchError(model.ErrOutsideLibrary))
	})

	It("accepts a file in a linked folder outside the library", func() {
		Expect(os.Symlink(outside, filepath.Join(lib, "linked"))).To(Succeed())
		Expect(check(lib, filepath.Join(lib, "linked", "secret"))).To(Equal(filepath.Join(outside, "secret")))
	})

	It("resolves a library root that is itself a link", func() {
		linkedLib := filepath.Join(outside, "music")
		Expect(os.Symlink(lib, linkedLib)).To(Succeed())
		Expect(os.Symlink(filepath.Join(lib, "real.jpg"), filepath.Join(lib, "album", "in.jpg"))).To(Succeed())
		Expect(check(linkedLib, filepath.Join(linkedLib, "album", "in.jpg"))).To(Equal(filepath.Join(lib, "real.jpg")))
	})

	It("resolves a relative library root against the working directory", func() {
		GinkgoT().Chdir(filepath.Dir(lib))
		Expect(os.Symlink("../real.jpg", filepath.Join(lib, "album", "in.jpg"))).To(Succeed())
		Expect(check(filepath.Base(lib), filepath.Join(lib, "album", "in.jpg"))).To(Equal(filepath.Join(lib, "real.jpg")))
	})

	It("does not treat the working directory as the library when no library matches", func() {
		GinkgoT().Chdir(outside)
		Expect(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(lib, "album", "out.jpg"))).To(Succeed())
		_, err := check("", filepath.Join(lib, "album", "out.jpg"))
		Expect(err).To(MatchError(model.ErrOutsideLibrary))
	})

	It("returns the error of a library root it cannot resolve, not a rejection", func() {
		Expect(os.Symlink("../real.jpg", filepath.Join(lib, "album", "in.jpg"))).To(Succeed())
		_, err := check(filepath.Join(outside, "unmounted"), filepath.Join(lib, "album", "in.jpg"))
		Expect(err).To(MatchError(fs.ErrNotExist))
	})

	It("rejects an open file that is not the one the path resolves to now", func() {
		_, err := model.CheckInLibrary(lib, filepath.Join(lib, "real.jpg"), open(filepath.Join(outside, "secret")))
		Expect(err).To(MatchError(model.ErrOutsideLibrary))
	})
})
