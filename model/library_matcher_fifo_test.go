//go:build !windows

package model_test

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("OpenInLibrary", func() {
	It("rejects a named pipe without waiting for a writer", func() {
		fifo := filepath.Join(GinkgoT().TempDir(), "cover.jpg")
		Expect(syscall.Mkfifo(fifo, 0600)).To(Succeed())
		// Opening the pipe for read and write never blocks, and frees a reader that did.
		DeferCleanup(func() {
			if w, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
				w.Close()
			}
		})

		done := make(chan error, 1)
		go func() {
			_, _, err := model.OpenInLibrary(filepath.Dir(fifo), fifo)
			done <- err
		}()
		Eventually(done).Should(Receive(MatchError(model.ErrOutsideLibrary)))
	})
})
