package e2e

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/server/subsonic/responses"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("stream.view (legacy streaming)", Ordered, func() {
	var (
		flacTrackID        string // TC FLAC Standard (flac, 900kbps)
		flacMultichTrackID string // TC FLAC Multichannel (flac, 6ch)
	)

	BeforeAll(func() {
		setupTestDB()

		songs, err := ds.MediaFile().GetAll(ctx)
		Expect(err).ToNot(HaveOccurred())
		byTitle := map[string]string{}
		for _, s := range songs {
			byTitle[s.Title] = s.ID
		}
		flacTrackID = byTitle["TC FLAC Standard"]
		Expect(flacTrackID).ToNot(BeEmpty())
		flacMultichTrackID = byTitle["TC FLAC Multichannel"]
		Expect(flacMultichTrackID).ToNot(BeEmpty())
	})

	Describe("raw / direct play", func() {
		It("streams raw when format=raw is explicitly requested", func() {
			w := doRawReq("stream", "id", flacTrackID, "format", "raw")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(streamerSpy.LastRequest.Format).To(BeElementOf("raw", ""))
		})
	})

	Describe("transcoding with explicit format", func() {
		It("transcodes to mp3 when format=mp3 is requested", func() {
			w := doRawReq("stream", "id", flacTrackID, "format", "mp3")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(streamerSpy.LastRequest.Format).To(Equal("mp3"))
			// Should use the mp3 default bitrate (192kbps)
			Expect(streamerSpy.LastRequest.BitRate).To(Equal(192))
		})

		It("transcodes to opus when format=opus is requested (no maxBitRate)", func() {
			w := doRawReq("stream", "id", flacTrackID, "format", "opus")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(streamerSpy.LastRequest.Format).To(Equal("opus"))
			// Should use the opus default bitrate (128kbps)
			Expect(streamerSpy.LastRequest.BitRate).To(Equal(128))
		})

		It("clamps multichannel FLAC to 2 channels when transcoding to mp3 (#5336)", func() {
			w := doRawReq("stream", "id", flacMultichTrackID, "format", "mp3", "maxBitRate", "256")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(streamerSpy.LastRequest.Format).To(Equal("mp3"))
			Expect(streamerSpy.LastRequest.Channels).To(Equal(2))
		})
	})

	Describe("stream creation failure", func() {
		BeforeEach(func() {
			streamerSpy.SimulateError = errors.New("ffmpeg exited with non-zero status code: 1: Unknown encoder 'libopus'")
		})
		AfterEach(func() {
			streamerSpy.SimulateError = nil
		})

		It("returns a Subsonic error for stream endpoint", func() {
			w := doRawReq("stream", "id", flacTrackID, "format", "opus")
			Expect(w.Code).To(Equal(http.StatusOK)) // Subsonic errors are returned as 200

			var wrapper responses.JsonWrapper
			Expect(json.Unmarshal(w.Body.Bytes(), &wrapper)).To(Succeed())
			Expect(wrapper.Subsonic.Status).To(Equal(responses.StatusFailed))
			Expect(wrapper.Subsonic.Error).ToNot(BeNil())
		})

		It("returns a Subsonic error for download endpoint", func() {
			conf.Update(func(c *conf.Options) { c.EnableDownloads = true })
			w := doRawReq("download", "id", flacTrackID, "format", "opus")
			Expect(w.Code).To(Equal(http.StatusOK))

			var wrapper responses.JsonWrapper
			Expect(json.Unmarshal(w.Body.Bytes(), &wrapper)).To(Succeed())
			Expect(wrapper.Subsonic.Status).To(Equal(responses.StatusFailed))
			Expect(wrapper.Subsonic.Error).ToNot(BeNil())
		})
	})

	Describe("empty transcoded output", func() {
		BeforeEach(func() {
			streamerSpy.SimulateEmptyStream = true
		})
		AfterEach(func() {
			streamerSpy.SimulateEmptyStream = false
		})

		It("returns 200 with empty body for stream endpoint", func() {
			w := doRawReq("stream", "id", flacTrackID, "format", "opus")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(w.Body.Len()).To(Equal(0))
		})

		It("returns 200 with empty body for download endpoint", func() {
			conf.Update(func(c *conf.Options) { c.EnableDownloads = true })
			w := doRawReq("download", "id", flacTrackID, "format", "opus")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(w.Body.Len()).To(Equal(0))
		})
	})
})
