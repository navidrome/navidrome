package shellquote_test

import (
	"testing"

	"github.com/navidrome/navidrome/utils/shellquote"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestShellquote(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Shellquote Suite")
}

var _ = Describe("Split", func() {
	DescribeTable("splits words",
		func(input string, expected []string) {
			words, err := shellquote.Split(input)
			Expect(err).ToNot(HaveOccurred())
			Expect(words).To(Equal(expected))
		},
		Entry("splits simple space-separated words", "a b c", []string{"a", "b", "c"}),
		Entry("handles multiple spaces between words", "a    b", []string{"a", "b"}),
		Entry("handles single-quoted strings", "'hello world'", []string{"hello world"}),
		Entry("handles double-quoted strings", `"hello world"`, []string{"hello world"}),
		Entry("handles backslash escapes in unquoted mode", `hello\ world`, []string{"hello world"}),
		Entry("handles escaped quotes inside double quotes", `"hello \" world"`, []string{`hello " world`}),
		Entry("handles mixed quoting in a single argument", "he'llo wo'rld", []string{"hello world"}),
		Entry("returns empty slice for empty input", "", nil),
		Entry("returns empty slice for whitespace-only input", "   ", nil),
		Entry("handles tabs and newlines as delimiters", "a\tb\nc", []string{"a", "b", "c"}),
		Entry("parses the default MPV command template", "mpv --audio-device=%d --no-audio-display --pause %f --input-ipc-server=%s", []string{"mpv", "--audio-device=%d", "--no-audio-display", "--pause", "%f", "--input-ipc-server=%s"}),
		Entry("preserves spaces in quoted paths", `--ao-pcm-file="/audio/my folder/file"`, []string{`--ao-pcm-file=/audio/my folder/file`}),
		Entry("handles backslash in double quotes for special chars", `"hello\\world"`, []string{`hello\world`}),
		Entry("preserves backslash in double quotes for non-special chars", `"hello\nworld"`, []string{`hello\nworld`}),
		Entry("handles escaped newline in double quotes", "\"hello\\\nworld\"", []string{"helloworld"}),
		Entry("handles backslash-escaped special characters", "don\\'t you know the dewey decimal system\\?", []string{"don't", "you", "know", "the", "dewey", "decimal", "system?"}),
		Entry("handles single-quote escape idiom", "'don'\\''t you know the dewey decimal system?'", []string{"don't you know the dewey decimal system?"}),
		Entry("handles empty string argument via quotes", "one '' two", []string{"one", "", "two"}),
		Entry("handles backslash-newline joining words in unquoted mode", "text with\\\na backslash-escaped newline", []string{"text", "witha", "backslash-escaped", "newline"}),
		Entry("handles quoted newline inside double quotes", "text \"with\na\" quoted newline", []string{"text", "with\na", "quoted", "newline"}),
		Entry("handles complex double-quoted escapes with backslash-newline", "\"quoted\\d\\\\\\\" text with\\\na backslash-escaped newline\"", []string{"quoted\\d\\\" text witha backslash-escaped newline"}),
		Entry("handles backslash-newline between words", "text with an escaped \\\n newline in the middle", []string{"text", "with", "an", "escaped", "newline", "in", "the", "middle"}),
		Entry("handles double-quoted substring concatenation", `foo"bar"baz`, []string{"foobarbaz"}),
	)

	DescribeTable("returns an error",
		func(input string, expected error) {
			_, err := shellquote.Split(input)
			Expect(err).To(MatchError(expected))
		},
		Entry("returns error for unterminated single quote", "'hello", shellquote.ErrUnterminatedSingleQuote),
		Entry("returns error for unterminated double quote", `"hello`, shellquote.ErrUnterminatedDoubleQuote),
		Entry("returns error for unterminated escape", `hello\`, shellquote.ErrUnterminatedEscape),
	)
})
