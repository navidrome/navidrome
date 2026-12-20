package local_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/storage"
	"github.com/navidrome/navidrome/core/storage/local"
	_ "github.com/navidrome/navidrome/core/storage/local"
	"github.com/navidrome/navidrome/model/metadata"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type noopExtractor struct{}

func (s noopExtractor) Parse(files ...string) (map[string]metadata.Info, error) { return nil, nil }
func (s noopExtractor) Version() string                                         { return "0" }

var _ = Describe("Watcher.Start", func() {
	It("returns an error instead of hanging when the path cannot be watched", func() {
		local.RegisterExtractor("noop", func(fs fs.FS, path string) local.Extractor { return noopExtractor{} })
		conf.Update(func(c *conf.Options) { c.Scanner.Extractor = "noop" })
		ls, err := storage.For(filepath.Join(GinkgoT().TempDir(), "does-not-exist"))
		Expect(err).ToNot(HaveOccurred())
		lsw := ls.(storage.Watcher)

		ctx, cancel := context.WithTimeout(GinkgoT().Context(), 3*time.Second)
		defer cancel()
		_, err = lsw.Start(ctx)
		Expect(err).To(HaveOccurred())
	})

	It("watches a symlinked library and reports changes under the library path", func() {
		local.RegisterExtractor("noop", func(fs fs.FS, path string) local.Extractor { return noopExtractor{} })
		conf.Update(func(c *conf.Options) { c.Scanner.Extractor = "noop" })
		tmp := GinkgoT().TempDir()
		target := filepath.Join(tmp, "music")
		Expect(os.Mkdir(target, 0755)).To(Succeed())
		link := filepath.Join(tmp, "link")
		Expect(os.Symlink(target, link)).To(Succeed())

		ls, err := storage.For(link)
		Expect(err).ToNot(HaveOccurred())
		changes, err := ls.(storage.Watcher).Start(GinkgoT().Context())
		Expect(err).ToNot(HaveOccurred())

		subfolder := filepath.Join(link, "album")
		Expect(os.Mkdir(subfolder, 0755)).To(Succeed())
		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(subfolder)))
	})
})
