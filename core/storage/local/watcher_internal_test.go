package local

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/storage"
	"github.com/navidrome/navidrome/model/metadata"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("localStorage watch path", func() {
	It("uses the resolved root of a symlinked library", func() {
		RegisterExtractor("noop-watch-path", func(fs.FS, string) Extractor { return watchPathExtractor{} })
		conf.Update(func(c *conf.Options) { c.Scanner.Extractor = "noop-watch-path" })

		tmp := GinkgoT().TempDir()
		realDir := filepath.Join(tmp, "real")
		linkDir := filepath.Join(tmp, "link")
		Expect(os.Mkdir(realDir, 0755)).To(Succeed())
		Expect(os.Symlink(realDir, linkDir)).To(Succeed())

		u, err := storage.LocalPathToURL(linkDir)
		Expect(err).ToNot(HaveOccurred())
		ls := newLocalStorage(u).(*localStorage)

		watchRoot := filepath.Dir(ls.watchPath())

		Expect(filepath.IsAbs(watchRoot)).To(BeTrue())
		Expect(watchRoot).To(Equal(filepath.Clean(watchRoot)))
		resolved, err := filepath.EvalSymlinks(watchRoot)
		Expect(err).ToNot(HaveOccurred())
		Expect(resolved).To(Equal(watchRoot))

		info, err := os.Stat(watchRoot)
		Expect(err).ToNot(HaveOccurred())
		Expect(info.IsDir()).To(BeTrue())

		ctx, cancel := context.WithCancel(GinkgoT().Context())
		defer cancel()
		events, err := ls.Start(ctx)
		Expect(err).ToNot(HaveOccurred())
		cancel()
		Eventually(events).Should(BeClosed())
	})
})

type watchPathExtractor struct{}

func (watchPathExtractor) Parse(...string) (map[string]metadata.Info, error) { return nil, nil }
func (watchPathExtractor) Version() string                                   { return "0" }
