package log_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"

	"github.com/navidrome/navidrome/log"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("log output", func() {
	var ctx context.Context
	var output *bytes.Buffer

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		output = &bytes.Buffer{}
	})

	DescribeTable("SetOutput writes plain text when the output is not a terminal",
		func(level slog.Level, expected string) {
			log.SetOutput(output)
			DeferCleanup(log.SetOutput, os.Stderr)
			prevLevel := log.CurrentLevel()
			log.SetLevel(log.LevelTrace)
			DeferCleanup(log.SetLevel, prevLevel)

			slog.Log(ctx, level, "some message", "id", 1, "error", "it failed")
			Expect(output.String()).To(MatchRegexp(
				`^time=\S+ level=` + expected + ` msg="some message" id=1 error="it failed"\r?\n$`))
		},
		Entry("trace", log.LevelTrace, "TRACE"),
		Entry("debug", slog.LevelDebug, "DEBUG"),
		Entry("info", slog.LevelInfo, "INFO"),
		Entry("warn", slog.LevelWarn, "WARN"),
		Entry("error", slog.LevelError, "ERROR"),
		Entry("fatal", log.LevelFatal, "FATAL"),
	)

	DescribeTable("shows the level in color on a terminal",
		func(level slog.Level, expected string) {
			slog.New(log.NewColorHandler(output)).Log(ctx, level, "message")
			Expect(output.String()).To(HaveSuffix(expected + "\x1b[0m message\n"))
		},
		Entry("trace", log.LevelTrace, "\x1b[90mTRC"),
		Entry("debug", slog.LevelDebug, "\x1b[37mDBG"),
		Entry("info", slog.LevelInfo, "\x1b[36mINF"),
		Entry("warn", slog.LevelWarn, "\x1b[93mWRN"),
		Entry("error", slog.LevelError, "\x1b[91mERR"),
		Entry("fatal", log.LevelFatal, "\x1b[91mFTL"),
	)

	DescribeTable("prefixes the lines for journald with their syslog priority",
		func(level slog.Level, expected string) {
			logger := slog.New(log.NewJournalHandler(output))
			logger.Log(ctx, slog.LevelInfo, "first")
			output.Reset()
			logger.Log(ctx, level, "second")
			Expect(output.String()).To(MatchRegexp(`^` + expected + `time=\S+ level=\w+ msg=second\n$`))
		},
		Entry("trace", log.LevelTrace, "<7>"),
		Entry("debug", slog.LevelDebug, "<7>"),
		Entry("info", slog.LevelInfo, "<6>"),
		Entry("warn", slog.LevelWarn, "<4>"),
		Entry("error", slog.LevelError, "<3>"),
		Entry("fatal", log.LevelFatal, "<2>"),
	)
})
