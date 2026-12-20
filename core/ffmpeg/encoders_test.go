package ffmpeg

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Encoder", func() {
	DescribeTable("SampleRate",
		func(format string, in, expected int) {
			Expect(EncoderFor(format).SampleRate(in)).To(Equal(expected))
		},
		Entry("mp3 keeps a supported rate", "mp3", 44100, 44100),
		Entry("mp3 moves 32728 up to 44100", "mp3", 32728, 44100),
		Entry("mp3 moves 7000 up to 8000", "mp3", 7000, 8000),
		Entry("mp3 caps 96000 at 48000", "mp3", 96000, 48000),
		Entry("lookup is case-insensitive", "MP3", 32728, 44100),
		Entry("aac moves 32728 up to 44100", "aac", 32728, 44100),
		Entry("aac moves 50000 up to 64000", "aac", 50000, 64000),
		Entry("aac caps 352800 at 96000", "aac", 352800, 96000),
		Entry("opus resamples a lower rate to 48000", "opus", 16000, 48000),
		Entry("opus resamples an unknown rate to 48000", "opus", 0, 48000),
		Entry("unknown rate stays 0", "mp3", 0, 0),
		Entry("format with no fixed set keeps the rate", "flac", 32728, 32728),
		Entry("unknown format keeps the rate", "vorbis", 32728, 32728),
	)

	DescribeTable("SampleRateAtOrBelow",
		func(format string, in, expected int, expectedOK bool) {
			rate, ok := EncoderFor(format).SampleRateAtOrBelow(in)
			Expect(ok).To(Equal(expectedOK))
			Expect(rate).To(Equal(expected))
		},
		Entry("opus moves 44100 down to 24000", "opus", 44100, 24000, true),
		Entry("mp3 keeps a supported rate", "mp3", 32000, 32000, true),
		Entry("mp3 has no rate below 8000", "mp3", 7000, 0, false),
		Entry("format with no fixed set keeps the rate", "flac", 32728, 32728, true),
	)

	DescribeTable("Channels",
		func(format string, in, expected int) {
			Expect(EncoderFor(format).Channels(in)).To(Equal(expected))
		},
		Entry("mp3 caps at 2", "mp3", 6, 2),
		Entry("aac caps at 6", "aac", 8, 6),
		Entry("opus caps at 8", "opus", 12, 8),
		Entry("flac caps at 8", "flac", 12, 8),
		Entry("lookup is case-insensitive", "Opus", 12, 8),
		Entry("a count under the limit is kept", "mp3", 1, 1),
		Entry("format with no limit keeps the count", "vorbis", 12, 12),
		Entry("empty format keeps the count", "", 12, 12),
	)
})
