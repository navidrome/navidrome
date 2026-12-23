package log

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"

	"github.com/navidrome/navidrome/utils/slice"
)

const (
	errorKey      = "error"
	sourceLineKey = "sourceLine"
	pkgPath       = "github.com/navidrome/navidrome/log"
)

// rootPath is the prefix that the build puts before this module's files.
var rootPath = func() string {
	_, file, _, _ := runtime.Caller(0)
	return strings.TrimSuffix(file, "log/handler.go")
}()

// handler filters by level, adds the context's attributes, then formats and redacts the values.
type handler struct {
	next slog.Handler
}

// NewHandler returns a handler that applies this package's settings before passing entries to next.
func NewHandler(next slog.Handler) slog.Handler {
	return handler{next: next}
}

func (h handler) Enabled(_ context.Context, level slog.Level) bool {
	if level >= currentLevel.Level() {
		return true
	}
	paths := levelPaths.Load()
	return paths != nil && level >= callerLevel(*paths)
}

// callerLevel returns the level set for the file that is logging.
func callerLevel(paths []levelPath) slog.Level {
	file := strings.TrimPrefix(callerFile(), rootPath)
	for _, p := range paths {
		if strings.HasPrefix(file, p.path) {
			return p.level
		}
	}
	return currentLevel.Level()
}

// callerFile returns the file of the first caller outside this package and log/slog.
func callerFile() string {
	var pcs [16]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs[:])])
	for {
		f, more := frames.Next()
		if !strings.HasPrefix(f.Function, "log/slog.") && !strings.HasPrefix(f.Function, pkgPath+".") {
			return f.File
		}
		if !more {
			return ""
		}
	}
}

func (h handler) Handle(ctx context.Context, r slog.Record) error {
	c := cleaner{redact: redacting.Load(), secrets: secretsFrom(ctx)}
	attrs := make([]slog.Attr, 0, 16) // a constant size keeps it on the stack
	if logSourceLine.Load() {
		// Lines from the standard log package have no source.
		if src := r.Source(); src != nil {
			attrs = append(attrs, slog.String(sourceLineKey, fmt.Sprintf("file://%s:%d", src.File, src.Line)))
		}
	}
	for _, a := range attrsFrom(ctx) {
		if !hasAttr(r, a.Key) {
			attrs = append(attrs, c.attr(a))
		}
	}
	r.Attrs(func(a slog.Attr) bool {
		// Callers can pass the result of an operation without checking whether it failed.
		if a.Key != errorKey || a.Value.Kind() != slog.KindAny || a.Value.Any() != nil {
			attrs = append(attrs, c.attr(a))
		}
		return true
	})

	clean := slog.NewRecord(r.Time, r.Level, c.text(strings.TrimSuffix(r.Message, "\n")), r.PC)
	clean.AddAttrs(attrs...)
	return h.next.Handle(ctx, clean)
}

func hasAttr(r slog.Record, key string) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = a.Key == key
		return !found
	})
	return found
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := cleaner{redact: redacting.Load()}
	return handler{next: h.next.WithAttrs(slice.Map(attrs, c.attr))}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{next: h.next.WithGroup(name)}
}
