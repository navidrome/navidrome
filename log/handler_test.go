package log_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/log/logtest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("NewHandler", func() {
	var ctx context.Context
	var entries *logtest.Entries

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		entries = logtest.Capture(log.LevelTrace)
	})

	Describe("context attributes", func() {
		BeforeEach(func() {
			ctx = log.NewContext(ctx, "requestId", "abc", "file", "from-ctx")
		})

		It("adds them to the entry", func() {
			slog.InfoContext(ctx, "message", "key", "value")
			log.TraceContext(ctx, "message", "key", "value")
			for _, e := range entries.All() {
				Expect(e.Attrs).To(Equal(map[string]any{"requestId": "abc", "file": "from-ctx", "key": "value"}))
			}
			Expect(entries.All()).To(HaveLen(2))
		})

		It("logs a key only once, with the value set last", func() {
			var output keyRecorder
			slog.SetDefault(slog.New(log.NewHandler(&output)))

			slog.InfoContext(ctx, "message", "file", "from-call")
			Expect(output.attrs).To(Equal([]string{"requestId=abc", "file=from-call"}))

			slog.InfoContext(log.NewContext(ctx, "file", "from-inner-ctx"), "message")
			Expect(output.attrs).To(Equal([]string{"requestId=abc", "file=from-inner-ctx"}))
		})

		It("does not change the parent context", func() {
			_ = log.NewContext(ctx, "child", "one")
			slog.InfoContext(ctx, "message")
			Expect(entries.Last().Attrs).ToNot(HaveKey("child"))
		})
	})

	It("accepts a nil context", func() {
		var noCtx context.Context
		log.TraceContext(noCtx, "message")
		Expect(entries.Last().Message).To(Equal("message"))
	})

	It("omits the error when there is none", func() {
		var err error
		slog.Info("message", "error", err, "other", nil)
		Expect(entries.Last().Attrs).To(Equal(map[string]any{"other": "<nil>"}))
	})

	It("removes the line break at the end of the message", func() {
		slog.Info("message\n")
		Expect(entries.Last().Message).To(Equal("message"))
	})

	DescribeTable("formats values",
		func(value, expected any) {
			slog.Info("message", "key", value)
			Expect(entries.Last().Attrs).To(HaveKeyWithValue("key", expected))
		},
		Entry("duration", 5*time.Millisecond+240*time.Microsecond, "5.2ms"),
		Entry("fmt.Stringer", time.March, "March"),
		Entry("nil fmt.Stringer", (*time.Time)(nil), "nil"),
		Entry("error", errors.New("some issue"), "some issue"),
		Entry("list of strings", []string{"a", "b c"}, "[`a`,`b c`]"),
		Entry("sequence of strings", slices.Values([]string{"a", "b c"}), "[`a`,`b c`]"),
		Entry("bytes", []byte("abc"), "abc"),
		Entry("number", 1, int64(1)),
	)

	It("adds the source line, if requested", func() {
		log.SetLogSourceLine(true)
		DeferCleanup(log.SetLogSourceLine, false)

		_, _, line, _ := runtime.Caller(0)
		slog.Error("message")
		Expect(entries.Last().Attrs["sourceLine"]).To(HaveSuffix(fmt.Sprintf("/log/handler_test.go:%d", line+1)))
		log.Trace("message")
		Expect(entries.Last().Attrs["sourceLine"]).To(HaveSuffix(fmt.Sprintf("/log/handler_test.go:%d", line+3)))
	})
})

// keyRecorder keeps the attributes of the last entry, including repeated keys.
type keyRecorder struct {
	slog.Handler
	attrs []string
}

func (h *keyRecorder) Handle(_ context.Context, r slog.Record) error {
	h.attrs = nil
	r.Attrs(func(a slog.Attr) bool {
		h.attrs = append(h.attrs, a.String())
		return true
	})
	return nil
}

func BenchmarkHandler(b *testing.B) {
	b.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetRedacting(false)
	})
	log.SetOutput(io.Discard)
	log.SetRedacting(true)
	benchmarks := []struct {
		name    string
		secrets []string
		message string
		args    []any
	}{
		{
			name:    "invalid login",
			message: "API: Invalid login",
			args:    []any{"auth", "subsonic", "username", "johndoe", "remoteAddr", "192.168.1.50:51234", "error", "data not found"},
		},
		{
			name:    "request with credentials",
			message: "HTTP: GET http://music.example.com/rest/ping.view?u=johndoe&t=26719a1196d2a940705a59634eb18eab&s=c19b2d&v=1.16.1&c=app&f=json",
			args: []any{"remoteAddr", "192.168.1.50:51234", "elapsedTime", 1200 * time.Microsecond, "httpStatus", 200, "responseSize", 173,
				"userAgent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36"},
		},
		{
			name:    "SQL with context secrets",
			secrets: []string{"s3cr3t-value"},
			message: "SQL: `SELECT * FROM user WHERE user_name = {:p0} LIMIT 1`",
			args:    []any{"args", []any{"johndoe", 1}, "rowsAffected", int64(1), "elapsedTime", 120 * time.Microsecond},
		},
	}
	for _, bm := range benchmarks {
		b.Run(bm.name, func(b *testing.B) {
			ctx := log.WithSecrets(log.NewContext(b.Context(), "requestId", "host/x7Kp2mQ9aB-000042"), bm.secrets...)
			b.ReportAllocs()
			for b.Loop() {
				slog.InfoContext(ctx, bm.message, bm.args...)
			}
		})
	}
}
