package model_test

import (
	"path/filepath"
	"runtime"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("UploadedImagePath", func() {
	BeforeEach(func() {
		conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir("/data") })
	})

	It("joins a plain file name under the entity's artwork folder", func() {
		Expect(model.UploadedImagePath(consts.EntityArtist, "ar-1_name.png")).
			To(Equal(filepath.Join("/data", "artwork", "artist", "ar-1_name.png")))
	})

	DescribeTable("returns empty for names that are not a plain file name",
		func(name string) {
			Expect(model.UploadedImagePath(consts.EntityRadio, name)).To(BeEmpty())
		},
		Entry("empty", ""),
		Entry("current dir", "."),
		Entry("parent dir", ".."),
		Entry("parent traversal", "../../navidrome.db"),
		Entry("traversal that comes back", "../radio/x.png"),
		Entry("sub folder", "sub/x.png"),
		Entry("absolute path", "/etc/passwd.png"),
	)

	It("rejects backslash paths on Windows", func() {
		if runtime.GOOS != "windows" {
			Skip("backslash is a plain file name character outside Windows")
		}
		Expect(model.UploadedImagePath(consts.EntityRadio, `..\..\navidrome.db`)).To(BeEmpty())
		Expect(model.UploadedImagePath(consts.EntityRadio, `C:\x.png`)).To(BeEmpty())
	})
})
