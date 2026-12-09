package stream

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ClientInfo", func() {
	DescribeTable("CapBitrate",
		func(maxAudio, maxTranscoding, maxKbps int, changed bool, expectedAudio, expectedTranscoding int) {
			ci := &ClientInfo{MaxAudioBitrate: maxAudio, MaxTranscodingAudioBitrate: maxTranscoding}
			Expect(ci.CapBitrate(maxKbps)).To(Equal(changed))
			Expect(ci.MaxAudioBitrate).To(Equal(expectedAudio))
			Expect(ci.MaxTranscodingAudioBitrate).To(Equal(expectedTranscoding))
		},
		Entry("is a no-op when maxKbps is zero", 320, 320, 0, false, 320, 320),
		Entry("is a no-op when maxKbps is negative", 320, 320, -1, false, 320, 320),
		Entry("sets both limits when both are zero (unlimited)", 0, 0, 256, true, 256, 256),
		Entry("lowers limits higher than maxKbps", 320, 500, 192, true, 192, 192),
		Entry("does not raise limits lower than maxKbps", 128, 96, 320, false, 128, 96),
		Entry("reports changed when only one limit is lowered", 320, 128, 192, true, 192, 128),
		Entry("caps only the zero (unlimited) limit", 128, 0, 192, true, 128, 192),
	)

	Describe("ForceFormat", func() {
		It("restricts direct play to the forced format when supported", func() {
			ci := &ClientInfo{
				DirectPlayProfiles: []DirectPlayProfile{{Containers: []string{"flac"}, AudioCodecs: []string{"flac"}}},
				TranscodingProfiles: []Profile{
					{Container: "flac", AudioCodec: "flac", Protocol: ProtocolHTTP},
					{Container: "ogg", AudioCodec: "opus", Protocol: ProtocolHTTP},
					{Container: "mp3", AudioCodec: "mp3", Protocol: ProtocolHTTP},
				},
			}
			ok := ci.ForceFormat("opus")
			Expect(ok).To(BeTrue())
			Expect(ci.TranscodingProfiles).To(HaveLen(1))
			Expect(ci.TranscodingProfiles[0].AudioCodec).To(Equal("opus"))
			Expect(ci.DirectPlayProfiles).To(ConsistOf(DirectPlayProfile{
				Containers: []string{"ogg"}, AudioCodecs: []string{"opus"}, Protocols: []string{ProtocolHTTP},
			}))
		})

		It("carries the channel limit of the forced profile into direct play", func() {
			ci := &ClientInfo{
				TranscodingProfiles: []Profile{
					{Container: "flac", AudioCodec: "flac", Protocol: ProtocolHTTP, MaxAudioChannels: 2},
				},
			}
			Expect(ci.ForceFormat("flac")).To(BeTrue())
			Expect(ci.DirectPlayProfiles).To(HaveLen(1))
			Expect(ci.DirectPlayProfiles[0].MaxAudioChannels).To(Equal(2))
		})

		It("matches the forced format against codec aliases (oga/opus)", func() {
			ci := &ClientInfo{
				TranscodingProfiles: []Profile{
					{Container: "ogg", AudioCodec: "opus", Protocol: ProtocolHTTP},
					{Container: "mp3", AudioCodec: "mp3", Protocol: ProtocolHTTP},
				},
			}
			// Legacy DBs may store the Opus transcoding as target_format "oga".
			ok := ci.ForceFormat("oga")
			Expect(ok).To(BeTrue())
			Expect(ci.TranscodingProfiles).To(HaveLen(1))
			Expect(ci.TranscodingProfiles[0].AudioCodec).To(Equal("opus"))
		})

		It("is a no-op when the forced format is not supported by the client", func() {
			original := []Profile{{Container: "mp3", AudioCodec: "mp3", Protocol: ProtocolHTTP}}
			ci := &ClientInfo{
				DirectPlayProfiles:  []DirectPlayProfile{{Containers: []string{"flac"}}},
				TranscodingProfiles: original,
			}
			ok := ci.ForceFormat("opus")
			Expect(ok).To(BeFalse())
			Expect(ci.TranscodingProfiles).To(Equal(original))
			Expect(ci.DirectPlayProfiles).To(HaveLen(1))
		})

		It("is a no-op for an empty target format", func() {
			ci := &ClientInfo{TranscodingProfiles: []Profile{{Container: "mp3", AudioCodec: "mp3"}}}
			Expect(ci.ForceFormat("")).To(BeFalse())
		})

		It("keeps all matching profiles when multiple resolve to the forced format", func() {
			first := Profile{Container: "ogg", AudioCodec: "opus", Protocol: ProtocolHTTP}
			second := Profile{Container: "ogg", AudioCodec: "opus", Protocol: ProtocolHTTP, MaxAudioChannels: 2}
			other := Profile{Container: "mp3", AudioCodec: "mp3", Protocol: ProtocolHTTP}
			ci := &ClientInfo{TranscodingProfiles: []Profile{first, other, second}}

			ok := ci.ForceFormat("opus")

			Expect(ok).To(BeTrue())
			Expect(ci.TranscodingProfiles).To(ConsistOf(first, second))
		})
	})
})
