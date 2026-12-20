package mpv

import (
	"context"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/tests/fakeproc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("MPV", func() {
	var (
		ctx     context.Context
		mockMPV string
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()

		// Reset MPV cache
		mpvOnce = sync.Once{}
		mpvPath = ""
		mpvErr = nil

		mockMPV = fakeproc.Install(GinkgoT(), fakeproc.Behavior{EchoArgs: true})

		// Configure test MPV path
		conf.Update(func(c *conf.Options) { c.MPVPath = mockMPV })
	})

	Describe("createMPVCommand", func() {
		Context("with default template", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) {
					c.MPVCmdTemplate = "mpv --audio-device=%d --no-audio-display --pause %f --input-ipc-server=%s"
				})
			})

			It("creates correct command with simple paths", func() {
				args := createMPVCommand("auto", "/music/test.mp3", "/tmp/socket")
				Expect(args).To(Equal([]string{
					mockMPV,
					"--audio-device=auto",
					"--no-audio-display",
					"--pause",
					"/music/test.mp3",
					"--input-ipc-server=/tmp/socket",
				}))
			})

			It("handles paths with spaces", func() {
				args := createMPVCommand("auto", "/music/My Album/01 - Song.mp3", "/tmp/socket")
				Expect(args).To(Equal([]string{
					mockMPV,
					"--audio-device=auto",
					"--no-audio-display",
					"--pause",
					"/music/My Album/01 - Song.mp3",
					"--input-ipc-server=/tmp/socket",
				}))
			})
		})

		Context("with snapcast template (issue #3619)", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) {
					c.MPVCmdTemplate = "mpv --no-audio-display --pause %f --input-ipc-server=%s --audio-channels=stereo --audio-samplerate=48000 --audio-format=s16 --ao=pcm --ao-pcm-file=/audio/snapcast_fifo"
				})
			})

			It("creates correct command for snapcast integration", func() {
				args := createMPVCommand("auto", "/music/test.mp3", "/tmp/socket")
				Expect(args).To(Equal([]string{
					mockMPV,
					"--no-audio-display",
					"--pause",
					"/music/test.mp3",
					"--input-ipc-server=/tmp/socket",
					"--audio-channels=stereo",
					"--audio-samplerate=48000",
					"--audio-format=s16",
					"--ao=pcm",
					"--ao-pcm-file=/audio/snapcast_fifo",
				}))
			})
		})

		Context("with wrapper script template", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) {
					c.MPVCmdTemplate = `/tmp/mpv.sh --no-audio-display --pause %f --input-ipc-server=%s --audio-channels=stereo`
				})
			})

			It("handles wrapper script paths", func() {
				args := createMPVCommand("auto", "/music/test.mp3", "/tmp/socket")
				Expect(args).To(Equal([]string{
					"/tmp/mpv.sh",
					"--no-audio-display",
					"--pause",
					"/music/test.mp3",
					"--input-ipc-server=/tmp/socket",
					"--audio-channels=stereo",
				}))
			})
		})

		Context("with paths containing spaces in template arguments", func() {
			BeforeEach(func() {
				// Template with spaces in the path arguments themselves
				conf.Update(func(c *conf.Options) {
					c.MPVCmdTemplate = `mpv --no-audio-display --pause %f --ao-pcm-file="/audio/my folder/snapcast_fifo" --input-ipc-server=%s`
				})
			})

			It("handles spaces in quoted template argument paths", func() {
				args := createMPVCommand("auto", "/music/test.mp3", "/tmp/socket")
				Expect(args).To(Equal([]string{
					mockMPV,
					"--no-audio-display",
					"--pause",
					"/music/test.mp3",
					"--ao-pcm-file=/audio/my folder/snapcast_fifo", // This should be one argument
					"--input-ipc-server=/tmp/socket",
				}))
			})
		})

		Context("with malformed template", func() {
			BeforeEach(func() {
				// Template with unmatched quotes that will cause shell parsing to fail
				conf.Update(func(c *conf.Options) {
					c.MPVCmdTemplate = `mpv --no-audio-display --pause %f --input-ipc-server=%s --ao-pcm-file="/unclosed/quote`
				})
			})

			It("returns nil when shell parsing fails", func() {
				args := createMPVCommand("auto", "/music/test.mp3", "/tmp/socket")
				Expect(args).To(BeNil())
			})
		})

		Context("with empty template", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.MPVCmdTemplate = "" })
			})

			It("returns empty slice for empty template", func() {
				args := createMPVCommand("auto", "/music/test.mp3", "/tmp/socket")
				Expect(args).To(BeEmpty())
			})
		})
	})

	Describe("start", func() {
		BeforeEach(func() {
			conf.Update(func(c *conf.Options) {
				c.MPVCmdTemplate = "mpv --audio-device=%d --no-audio-display --pause %f --input-ipc-server=%s"
			})
		})

		It("executes MPV command and captures arguments correctly", func() {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()

			deviceName := "auto"
			filename := "/music/test.mp3"
			socketName := "/tmp/test_socket"

			args := createMPVCommand(deviceName, filename, socketName)
			executor, err := start(ctx, args)
			Expect(err).ToNot(HaveOccurred())

			// Read all the output from stdout (this will block until the process finishes or is canceled)
			output, err := io.ReadAll(executor)
			Expect(err).ToNot(HaveOccurred())

			lines := strings.Split(strings.TrimSpace(string(output)), "\n")
			Expect(lines).To(Equal(args))
		})

		It("returns error when args is empty", func() {
			_, err := start(ctx, nil)
			Expect(err).To(MatchError("no command arguments provided"))
		})
	})

	Describe("Version", func() {
		BeforeEach(func() {
			mpvOnce = sync.Once{}
			mpvPath = ""
			mpvErr = nil
		})

		It("returns the version token from mpv --version", func() {
			fake := fakeproc.Install(GinkgoT(), fakeproc.Behavior{
				Stdout: "mpv v0.38.0-525-g1a2b3c Copyright © 2000-2024 mpv/MPlayer/mplayer2 projects\n built on Jan  1 2024\n",
			})
			conf.Update(func(c *conf.Options) { c.MPVPath = fake })

			Expect(IsAvailable()).To(BeTrue())
			Expect(Version(ctx)).To(Equal("v0.38.0-525-g1a2b3c"))
		})

		It("returns empty when mpv fails", func() {
			fake := fakeproc.Install(GinkgoT(), fakeproc.Behavior{Stdout: "mpv 0.38.0\n", ExitCode: 1})
			conf.Update(func(c *conf.Options) { c.MPVPath = fake })

			Expect(Version(ctx)).To(BeEmpty())
		})

		It("is not available when the binary does not exist", func() {
			conf.Update(func(c *conf.Options) { c.MPVPath = "/nonexistent/mpv" })

			Expect(IsAvailable()).To(BeFalse())
			Expect(Version(ctx)).To(BeEmpty())
		})
	})

	Describe("NewTrack integration", func() {
		var testMediaFile model.MediaFile

		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.MPVPath = mockMPV })

			// Create a test media file
			testMediaFile = model.MediaFile{
				ID:   "test-id",
				Path: "/music/test.mp3",
			}
		})

		Context("with malformed template", func() {
			BeforeEach(func() {
				// Template with unmatched quotes that will cause shell parsing to fail
				conf.Update(func(c *conf.Options) {
					c.MPVCmdTemplate = `mpv --no-audio-display --pause %f --input-ipc-server=%s --ao-pcm-file="/unclosed/quote`
				})
			})

			It("returns error when createMPVCommand fails", func() {
				ctx, cancel := context.WithTimeout(ctx, 1*time.Second)
				defer cancel()

				playbackDone := make(chan bool, 1)
				_, err := NewTrack(ctx, playbackDone, "auto", testMediaFile)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(Equal("no mpv command arguments provided"))
			})
		})
	})
})
