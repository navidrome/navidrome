package log_test

import (
	"context"
	stdlog "log"
	"log/slog"
	"testing"

	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/log/logtest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestLog(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Log Suite")
}

var _ = Describe("Trace", func() {
	It("logs at the trace level, which slog does not have", func() {
		entries := logtest.Capture(log.LevelTrace)
		log.Trace("message", "key", "value")
		Expect(entries.All()).To(ConsistOf(logtest.Entry{
			Level: log.LevelTrace, Message: "message", Attrs: map[string]any{"key": "value"},
		}))
	})

	It("is silent at the debug level", func() {
		entries := logtest.Capture(slog.LevelDebug)
		log.Trace("message")
		Expect(entries.All()).To(BeEmpty())
	})
})

var _ = Describe("standard log package", func() {
	It("logs its lines as warnings", func() {
		entries := logtest.Capture(slog.LevelInfo)
		stdlog.Print("http: superfluous response.WriteHeader call")
		Expect(entries.Last().Level).To(Equal(slog.LevelWarn))
		Expect(entries.Last().Message).To(Equal("http: superfluous response.WriteHeader call"))
	})
})

var _ = Describe("SetLevel", func() {
	It("drops the entries below the level", func() {
		entries := logtest.Capture(slog.LevelWarn)
		slog.Info("dropped")
		slog.Warn("kept")
		Expect(entries.All()).To(HaveLen(1))
		Expect(entries.Last().Message).To(Equal("kept"))
	})
})

var _ = Describe("SetLogLevels", func() {
	var ctx context.Context
	var entries *logtest.Entries

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		entries = logtest.Capture(log.LevelFatal)
		DeferCleanup(log.SetLogLevels, map[string]string(nil))
	})

	DescribeTable("raises the level of the code in a path",
		func(logIt func(string, ...any), level slog.Level) {
			logIt("before")
			Expect(slog.Default().Enabled(ctx, level)).To(BeFalse())

			log.SetLogLevels(map[string]string{"log/log_test": "trace"})
			logIt("after")
			Expect(slog.Default().Enabled(ctx, level)).To(BeTrue())

			Expect(entries.All()).To(HaveLen(1))
			Expect(entries.Last().Message).To(Equal("after"))
		},
		Entry("Error", func(msg string, args ...any) { slog.Error(msg, args...) }, slog.LevelError),
		Entry("Debug", func(msg string, args ...any) { slog.Debug(msg, args...) }, slog.LevelDebug),
		Entry("Trace", func(msg string, args ...any) { log.Trace(msg, args...) }, log.LevelTrace),
	)

	It("does not change the level of other paths", func() {
		log.SetLogLevels(map[string]string{"server/": "trace"})
		slog.Error("message")
		Expect(entries.All()).To(BeEmpty())
	})

	It("drops the entries below the level of the path", func() {
		log.SetLogLevels(map[string]string{"log/log_test": "warn"})
		slog.Info("dropped")
		slog.Warn("kept")
		Expect(entries.All()).To(HaveLen(1))
		Expect(entries.Last().Message).To(Equal("kept"))
	})

	It("uses the most specific path", func() {
		log.SetLogLevels(map[string]string{"log/": "error", "log/log_test": "debug"})
		slog.Debug("message")
		Expect(entries.All()).To(HaveLen(1))
	})
})

var _ = DescribeTable("ParseLogLevel",
	func(input string, expected slog.Level) {
		Expect(log.ParseLogLevel(input)).To(Equal(expected))
	},
	Entry("Fatal", "Fatal", log.LevelFatal),
	Entry("ERROR", "ERROR", slog.LevelError),
	Entry("warn", "warn", slog.LevelWarn),
	Entry("info", "info", slog.LevelInfo),
	Entry("debug", "debug", slog.LevelDebug),
	Entry("trace", "trace", log.LevelTrace),
	Entry("unknown", "loud", slog.LevelInfo),
)
