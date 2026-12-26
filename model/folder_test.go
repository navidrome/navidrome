package model_test

import (
	"path/filepath"
	"time"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Folder", func() {
	var (
		lib model.Library
	)

	BeforeEach(func() {
		lib = model.Library{
			ID:   1,
			Path: filepath.FromSlash("/music"),
		}
	})

	DescribeTable("FolderID",
		func(folderPath string, expected string) {
			Expect(model.FolderID(lib, filepath.FromSlash(folderPath))).To(Equal(id.NewHash(expected)))
		},
		Entry("library root", "/music", "1:."),
		Entry("'.' (library root)", ".", "1:."),
		Entry("relative path", "rock", "1:rock"),
		Entry("path starting with '.'", "./rock", "1:rock"),
		Entry("absolute path", "/music/rock", "1:rock"),
	)

	It("FolderID handles multiple subdirs", func() {
		// IDs are persisted and hashed with the OS separator, so changing
		// this on Windows would need a migration.
		Expect(model.FolderID(lib, filepath.FromSlash("/music/rock/metal"))).To(Equal(id.NewHash("1:" + filepath.FromSlash("rock/metal"))))
	})

	Describe("NewFolder", func() {
		It("should create a new SubFolder with the correct attributes", func() {
			// The scanner passes fs.FS paths here, which use forward slashes on every OS.
			folderPath := "rock/metal"
			folder := model.NewFolder(lib, folderPath)

			Expect(folder.LibraryID).To(Equal(lib.ID))
			Expect(folder.ID).To(Equal(model.FolderID(lib, folderPath)))
			Expect(folder.Path).To(Equal("rock"))
			Expect(folder.Name).To(Equal("metal"))
			Expect(folder.ParentID).To(Equal(model.FolderID(lib, "rock")))
			Expect(folder.UpdateAt).To(BeTemporally("~", time.Now(), time.Second))
			Expect(folder.CreatedAt).To(BeTemporally("~", time.Now(), time.Second))
		})

		It("should create a new Folder with the correct attributes", func() {
			folder := model.NewFolder(lib, "rock")

			Expect(folder.Path).To(Equal("."))
			Expect(folder.Name).To(Equal("rock"))
			Expect(folder.ParentID).To(Equal(model.FolderID(lib, ".")))
		})

		It("should handle the root folder correctly", func() {
			folder := model.NewFolder(lib, ".")

			Expect(folder.ID).To(Equal(model.FolderID(lib, ".")))
			Expect(folder.Path).To(Equal(""))
			Expect(folder.Name).To(Equal("."))
			Expect(folder.ParentID).To(Equal(""))
		})
	})
})
