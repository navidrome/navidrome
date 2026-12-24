package cmd

import (
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/scanner"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("trackScanInteractively", func() {
	It("reports changes and scan errors", func() {
		progress := make(chan *scanner.ProgressInfo, 2)
		progress <- &scanner.ProgressInfo{ChangesDetected: true}
		progress <- &scanner.ProgressInfo{Error: "scan failed"}
		close(progress)

		changesDetected, err := trackScanInteractively(GinkgoT().Context(), progress)
		Expect(changesDetected).To(BeTrue())
		Expect(err).To(MatchError("scan failed"))
	})
})

var _ = Describe("readTargetsFromFile", func() {
	writeTargets := func(content string) string {
		filePath := filepath.Join(GinkgoT().TempDir(), "targets.txt")
		Expect(os.WriteFile(filePath, []byte(content), 0600)).To(Succeed())
		return filePath
	}

	It("reads valid targets from file", func() {
		targets, err := readTargetsFromFile(writeTargets("1:Music/Rock\n2:Music/Jazz\n3:Classical\n"))
		Expect(err).ToNot(HaveOccurred())
		Expect(targets).To(Equal([]model.ScanTarget{
			{LibraryID: 1, FolderPath: "Music/Rock"},
			{LibraryID: 2, FolderPath: "Music/Jazz"},
			{LibraryID: 3, FolderPath: "Classical"},
		}))
	})

	It("skips empty lines and trims whitespace", func() {
		targets, err := readTargetsFromFile(writeTargets("\n  1:Music/Rock  \n\n\t2:Music/Jazz\t\n\n"))
		Expect(err).ToNot(HaveOccurred())
		Expect(targets).To(Equal([]model.ScanTarget{
			{LibraryID: 1, FolderPath: "Music/Rock"},
			{LibraryID: 2, FolderPath: "Music/Jazz"},
		}))
	})

	It("returns error for non-existent file", func() {
		_, err := readTargetsFromFile("/nonexistent/file.txt")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("failed to open target file"))
	})

	It("returns error for invalid target format", func() {
		_, err := readTargetsFromFile(writeTargets("invalid-format\n"))
		Expect(err).To(HaveOccurred())
	})
})
