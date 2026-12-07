package ffmpeg

import (
	"slices"
	"strings"
)

// Encoder describes what ffmpeg can produce for one target format. The zero
// value is a format with no known limits.
type Encoder struct {
	codec       string // -c:a value; empty keeps ffmpeg's default for the muxer
	muxer       string // -f value
	lossless    bool
	maxChannels int   // 0 means no limit
	sampleRates []int // ascending; nil means any rate
	outputRate  int   // rate every input is resampled to; 0 keeps the input rate
}

// encoders lists the facts the decider and the argument builder need per target
// format. Rates and channel counts outside these limits make ffmpeg exit with an error.
var encoders = map[string]Encoder{
	"mp3": {
		codec: "libmp3lame", muxer: "mp3", maxChannels: 2,
		sampleRates: []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000},
	},
	"aac": {
		// ffmpeg cannot write 7.1 AAC as ADTS, and 7 channels has no standard AAC layout
		codec: "aac", muxer: "adts", maxChannels: 6,
		sampleRates: []int{7350, 8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 64000, 88200, 96000},
	},
	"opus": {
		codec: "libopus", muxer: "opus", maxChannels: 8, outputRate: 48000,
		sampleRates: []int{8000, 12000, 16000, 24000, 48000},
	},
	"flac": {codec: "flac", muxer: "flac", lossless: true, maxChannels: 8},
	"alac": {lossless: true},
	"wav":  {lossless: true},
	"aiff": {lossless: true},
}

// EncoderFor returns the encoder for a target format or codec name, ignoring case.
func EncoderFor(format string) Encoder {
	return encoders[strings.ToLower(format)]
}

// Channels caps channels at the most the encoder can write.
func (e Encoder) Channels(channels int) int {
	if e.maxChannels > 0 {
		return min(channels, e.maxChannels)
	}
	return channels
}

// SampleRate returns the rate the encoder will write for an input at sampleRate:
// its fixed output rate, else the lowest accepted rate at or above sampleRate,
// else its highest rate. A zero (unknown) rate stays zero unless the output rate is fixed.
func (e Encoder) SampleRate(sampleRate int) int {
	if e.outputRate > 0 {
		sampleRate = e.outputRate
	}
	if len(e.sampleRates) == 0 || sampleRate <= 0 {
		return sampleRate
	}
	for _, r := range e.sampleRates {
		if r >= sampleRate {
			return r
		}
	}
	return e.sampleRates[len(e.sampleRates)-1]
}

// AcceptsSampleRate reports whether the encoder can write sampleRate.
func (e Encoder) AcceptsSampleRate(sampleRate int) bool {
	return len(e.sampleRates) == 0 || slices.Contains(e.sampleRates, sampleRate)
}

// SampleRateAtOrBelow returns the highest accepted rate not above sampleRate,
// and false if there is none.
func (e Encoder) SampleRateAtOrBelow(sampleRate int) (int, bool) {
	if len(e.sampleRates) == 0 {
		return sampleRate, true
	}
	for _, r := range slices.Backward(e.sampleRates) {
		if r <= sampleRate {
			return r, true
		}
	}
	return 0, false
}
