package str_test

import (
	"github.com/navidrome/navidrome/utils/str"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("String Utils", func() {
	DescribeTable("ContainsCJK",
		func(input string, expected bool) {
			Expect(str.ContainsCJK(input)).To(Equal(expected))
		},
		Entry("returns false for empty string", "", false),
		Entry("returns false for ASCII text", "hello world", false),
		Entry("returns false for Latin with diacritics", "Björk début", false),
		Entry("detects Chinese characters (Han)", "周杰伦", true),
		Entry("detects Japanese Hiragana", "こんにちは", true),
		Entry("detects Japanese Katakana", "カタカナ", true),
		Entry("detects Korean Hangul", "한국어", true),
		Entry("detects CJK mixed with Latin", "best of 周杰伦", true),
	)

	Describe("Clear", func() {
		DescribeTable("replaces some Unicode chars with their equivalent ASCII",
			func(input, expected string) {
				Expect(str.Clear(input)).To(Equal(expected))
			},
			Entry("k-os", "k–os", "k-os"),
			Entry("k‐os", "k‐os", "k-os"),
			Entry(`"Weird" Al Yankovic`, "“Weird” Al Yankovic", `"Weird" Al Yankovic`),
			Entry("Single quotes", "‘Single’ quotes", "'Single' quotes"),
		)
	})

	Describe("LongestCommonPrefix", func() {
		It("finds the longest common prefix", func() {
			paths := []string{
				"/Music/iTunes 1/iTunes Media/Music/ABBA/Gold_ Greatest Hits/Dancing Queen.m4a",
				"/Music/iTunes 1/iTunes Media/Music/Art Blakey/A Night At Birdland, Vol. 1/02 Split Kick.m4a",
				"/Music/iTunes 1/iTunes Media/Music/Yes/Fragile/01 Roundabout.m4a",
			}
			Expect(str.LongestCommonPrefix(paths)).To(Equal("/Music/iTunes 1/iTunes Media/Music/"))
		})
		It("does NOT handle partial prefixes", func() {
			albums := []string{
				"/artist/albumOne",
				"/artist/albumTwo",
			}
			Expect(str.LongestCommonPrefix(albums)).To(Equal("/artist/album"))
		})
	})

	DescribeTable("TruncateRunes",
		func(input string, maxRunes int, suffix string, expected string) {
			Expect(str.TruncateRunes(input, maxRunes, suffix)).To(Equal(expected))
		},
		Entry("returns string unchanged if under max runes", "hello", 10, "...", "hello"),
		Entry("returns string unchanged if exactly at max runes", "hello", 5, "...", "hello"),
		Entry("truncates and adds suffix when over max runes", "hello world", 8, "...", "hello..."),
		Entry("handles unicode characters correctly", "😀😁😂😃😄😅", 5, "...", "😀😁..."),
		Entry("works with empty suffix", "hello world", 5, "", "hello"),
		Entry("still adds a suffix longer than maxRunes", "hello world", 5, "... (truncated)", "... (truncated)"),
		Entry("handles empty string", "", 10, "...", ""),
		Entry("mixed ASCII and Unicode", "ab😀cd", 4, ".", "ab😀."),
		Entry("Japanese", "こんにちは世界", 3, "…", "こん…"),
	)
})
