package utils_test

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/navidrome/navidrome/utils"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("TempFileName", func() {
	It("creates a temporary file name with prefix and suffix", func() {
		prefix := "test-"
		suffix := ".tmp"
		result := utils.TempFileName(prefix, suffix)

		Expect(result).To(ContainSubstring(prefix))
		Expect(result).To(HaveSuffix(suffix))
		Expect(result).To(ContainSubstring(os.TempDir()))
	})

	It("creates unique file names on multiple calls", func() {
		prefix := "unique-"
		suffix := ".test"

		result1 := utils.TempFileName(prefix, suffix)
		result2 := utils.TempFileName(prefix, suffix)

		Expect(result1).NotTo(Equal(result2))
	})
})

var _ = DescribeTable("BaseName",
	func(input, expected string) {
		Expect(utils.BaseName(input)).To(Equal(expected))
	},
	Entry("extracts basename from a file path", "/path/to/file.txt", "file"),
	Entry("handles files without extension", "/path/to/filename", "filename"),
	Entry("handles files with multiple dots", "archive.tar.gz", "archive.tar"),
	Entry("handles hidden files", ".hidden", ""),
	Entry("handles hidden files with extension", ".config.json", ".config"),
	Entry("handles path ending with separator", "/path/to/dir/", "dir"),
)

var _ = Describe("CleanFileName", func() {
	It("lowercases and replaces spaces with underscores", func() {
		Expect(utils.CleanFileName("My Cool Playlist")).To(Equal("my_cool_playlist"))
	})

	It("strips special characters", func() {
		Expect(utils.CleanFileName("Rock & Roll! (2024)")).To(Equal("rock__roll_2024"))
	})

	It("handles unicode characters", func() {
		Expect(utils.CleanFileName("Música Favorita")).To(Equal("msica_favorita"))
	})

	It("preserves hyphens", func() {
		Expect(utils.CleanFileName("lo-fi beats")).To(Equal("lo-fi_beats"))
	})

	It("returns empty string for whitespace-only input", func() {
		Expect(utils.CleanFileName("   ")).To(BeEmpty())
	})

	It("returns empty string when all characters are stripped", func() {
		Expect(utils.CleanFileName("!!!@@@###")).To(BeEmpty())
	})

	It("truncates to 50 characters", func() {
		long := strings.Repeat("abcdefghij", 10) // 100 chars
		result := utils.CleanFileName(long)
		Expect(result).To(HaveLen(50))
	})

	It("trims trailing underscores and hyphens after truncation", func() {
		// 49 a's + space + "b" = after clean: 49 a's + "_b" = 51 chars, truncated to 50 = 49 a's + "_"
		name := strings.Repeat("a", 49) + " b"
		result := utils.CleanFileName(name)
		Expect(result).To(Equal(strings.Repeat("a", 49)))
	})
})

var _ = Describe("FileExists", func() {
	var tempFile *os.File
	var tempDir string

	BeforeEach(func() {
		var err error
		tempFile, err = os.CreateTemp("", "fileexists-test-*.txt")
		Expect(err).NotTo(HaveOccurred())

		tempDir, err = os.MkdirTemp("", "fileexists-test-dir-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		if tempFile != nil {
			os.Remove(tempFile.Name())
			tempFile.Close()
		}
		if tempDir != "" {
			os.RemoveAll(tempDir)
		}
	})

	It("returns true for existing file", func() {
		Expect(utils.FileExists(tempFile.Name())).To(BeTrue())
	})

	It("returns true for existing directory", func() {
		Expect(utils.FileExists(tempDir)).To(BeTrue())
	})

	It("returns false for non-existing file", func() {
		nonExistentPath := filepath.Join(tempDir, "does-not-exist.txt")
		Expect(utils.FileExists(nonExistentPath)).To(BeFalse())
	})
})
