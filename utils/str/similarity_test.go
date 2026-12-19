package str_test

import (
	"github.com/navidrome/navidrome/utils/str"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Similarity", func() {
	DescribeTable("scores string similarity",
		func(a, b string, matcher OmegaMatcher) {
			Expect(str.Similarity(a, b)).To(matcher)
		},
		Entry("identical strings", "hello", "hello", BeNumerically("==", 1.0)),
		Entry("empty first string", "", "test", BeNumerically("==", 0.0)),
		Entry("empty second string", "test", "", BeNumerically("==", 0.0)),
		Entry("remastered suffix", "paranoid android", "paranoid android remastered", BeNumerically(">=", 0.85)),
		Entry("(Live) suffix", "bohemian rhapsody", "bohemian rhapsody live", BeNumerically(">=", 0.90)),
		Entry("common prefix", "yesterday", "yesterday once more", BeNumerically(">=", 0.85)),
		Entry("same suffix, different title", "postman (live)", "taxman (live)", BeNumerically("<", 0.85)),
		Entry("punctuation differences", "dont stop believin", "don't stop believin'", BeNumerically(">=", 0.85)),
		Entry("completely different strings", "abc", "xyz", BeNumerically("<", 0.5)),
		Entry("transposed letters", "martha", "marhta", BeNumerically("~", 0.961, 0.001)),
		Entry("extra letters", "dixon", "dicksonx", BeNumerically("~", 0.813, 0.001)),
		Entry("dropped letters", "dwayne", "duane", BeNumerically("~", 0.840, 0.001)),
		Entry("(Live) suffix on a short multi-byte title", "夜曲", "夜曲 (live)", BeNumerically(">=", 0.85)),
		Entry("remastered suffix on a short multi-byte title", "さくら", "さくら (remastered)", BeNumerically(">=", 0.85)),
		Entry("different hiragana titles", "ひかり", "ひまわり", BeNumerically("<", 0.85)),
		Entry("different Cyrillic titles", "мама", "зима", BeNumerically("<", 0.85)),
		Entry("multi-byte titles with no letter in common", "さくら", "ひかり", BeNumerically("==", 0.0)),
	)

	It("is symmetric", func() {
		Expect(str.Similarity("hello world", "hello")).To(Equal(str.Similarity("hello", "hello world")))
	})
})
