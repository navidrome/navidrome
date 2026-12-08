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

var _ = XDescribe("Watcher", func() {
	var ctx context.Context
	var lsw storage.Watcher
	var tmpFolder string

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		tmpFolder = GinkgoT().TempDir()

		local.RegisterExtractor("noop", func(fs fs.FS, path string) local.Extractor { return noopExtractor{} })
		conf.Update(func(c *conf.Options) { c.Scanner.Extractor = "noop" })

		ls, err := storage.For(tmpFolder)
		Expect(err).ToNot(HaveOccurred())

		// It should implement Watcher
		var ok bool
		lsw, ok = ls.(storage.Watcher)
		Expect(ok).To(BeTrue())

		// Make sure temp folder is created
		Eventually(func() error {
			_, err := os.Stat(tmpFolder)
			return err
		}).Should(Succeed())
	})

	It("should start and stop watcher", func() {
		watchCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		w, err := lsw.Start(watchCtx)
		Expect(err).ToNot(HaveOccurred())
		cancel()
		Eventually(w).Should(BeClosed())
	})

	It("should return error if watcher is already started", func() {
		_, err := lsw.Start(ctx)
		Expect(err).ToNot(HaveOccurred())
		_, err = lsw.Start(ctx)
		Expect(err).To(HaveOccurred())
	})

	It("should detect new files", func() {
		changes, err := lsw.Start(ctx)
		Expect(err).ToNot(HaveOccurred())

		_, err = os.Create(filepath.Join(tmpFolder, "test.txt"))
		Expect(err).ToNot(HaveOccurred())

		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(tmpFolder)))
	})

	It("should detect new subfolders", func() {
		changes, err := lsw.Start(ctx)
		Expect(err).ToNot(HaveOccurred())

		Expect(os.Mkdir(filepath.Join(tmpFolder, "subfolder"), 0755)).To(Succeed())

		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(filepath.Join(tmpFolder, "subfolder"))))
	})

	It("should detect changes in subfolders recursively", func() {
		subfolder := filepath.Join(tmpFolder, "subfolder1/subfolder2")
		Expect(os.MkdirAll(subfolder, 0755)).To(Succeed())

		changes, err := lsw.Start(ctx)
		Expect(err).ToNot(HaveOccurred())

		filePath := filepath.Join(subfolder, "test.txt")
		Expect(os.WriteFile(filePath, []byte("test"), 0600)).To(Succeed())

		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(filePath)))
	})

	It("should detect removed in files", func() {
		changes, err := lsw.Start(ctx)
		Expect(err).ToNot(HaveOccurred())

		filePath := filepath.Join(tmpFolder, "test.txt")
		Expect(os.WriteFile(filePath, []byte("test"), 0600)).To(Succeed())

		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(filePath)))

		Expect(os.Remove(filePath)).To(Succeed())
		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(filePath)))
	})

	It("should detect file moves", func() {
		filePath := filepath.Join(tmpFolder, "test.txt")
		Expect(os.WriteFile(filePath, []byte("test"), 0600)).To(Succeed())

		changes, err := lsw.Start(ctx)
		Expect(err).ToNot(HaveOccurred())

		newPath := filepath.Join(tmpFolder, "test2.txt")
		Expect(os.Rename(filePath, newPath)).To(Succeed())
		Eventually(changes).WithTimeout(2 * time.Second).Should(Receive(Equal(newPath)))
	})
})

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
