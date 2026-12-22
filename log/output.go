package log

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/lmittmann/tint"
)

// lowestLevel lets the output handlers accept every entry, as handler already filters them.
const lowestLevel = LevelTrace

func newOutputHandler(w io.Writer) slog.Handler {
	if f, ok := w.(*os.File); ok && isTerminal(f) {
		return newColorHandler(w)
	}
	return newTextHandler(w)
}

func newTextHandler(w io.Writer) slog.Handler {
	return slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: lowestLevel,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if level, ok := levelOf(a); ok {
				switch level {
				case LevelTrace:
					a.Value = slog.StringValue("TRACE")
				case LevelFatal:
					a.Value = slog.StringValue("FATAL")
				}
			}
			return a
		},
	})
}

// ANSI color codes
const (
	colorCyan      = 6
	colorWhite     = 7
	colorGray      = 8
	colorBrightRed = 9
)

func newColorHandler(w io.Writer) slog.Handler {
	return tint.NewTextHandler(w, &tint.Options{
		Level:      lowestLevel,
		TimeFormat: time.DateTime,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == errorKey {
				return tint.Attr(colorBrightRed, a)
			}
			if level, ok := levelOf(a); ok {
				switch level {
				case LevelTrace:
					return tint.Attr(colorGray, slog.String(a.Key, "TRC"))
				case slog.LevelDebug:
					return tint.Attr(colorWhite, a)
				case slog.LevelInfo:
					return tint.Attr(colorCyan, a)
				case LevelFatal:
					return tint.Attr(colorBrightRed, slog.String(a.Key, "FTL"))
				}
			}
			return a
		},
	})
}

func levelOf(a slog.Attr) (slog.Level, bool) {
	if a.Key != slog.LevelKey {
		return 0, false
	}
	level, ok := a.Value.Any().(slog.Level)
	return level, ok
}

// journalHandler prepends a syslog priority prefix (<N>) to each line, which tells
// systemd-journald the severity of the entry.
//
// See https://www.freedesktop.org/software/systemd/man/sd-daemon.html
type journalHandler struct {
	next slog.Handler // writes to line
	mu   *sync.Mutex
	line *bytes.Buffer
	w    io.Writer
}

func newJournalHandler(w io.Writer) slog.Handler {
	line := &bytes.Buffer{}
	return journalHandler{next: newTextHandler(line), mu: &sync.Mutex{}, line: line, w: w}
}

func (h journalHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h journalHandler) Handle(ctx context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.line.Reset()
	fmt.Fprintf(h.line, "<%d>", syslogPriority(r.Level))
	if err := h.next.Handle(ctx, r); err != nil {
		return err
	}
	_, err := h.w.Write(h.line.Bytes())
	return err
}

func (h journalHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.next = h.next.WithAttrs(attrs)
	return h
}

func (h journalHandler) WithGroup(name string) slog.Handler {
	h.next = h.next.WithGroup(name)
	return h
}

// syslogPriority follows the RFC 5424 severity levels.
func syslogPriority(level slog.Level) int {
	switch {
	case level >= LevelFatal:
		return 2 // crit
	case level >= slog.LevelError:
		return 3 // err
	case level >= slog.LevelWarn:
		return 4 // warning
	case level >= slog.LevelInfo:
		return 6 // info
	default:
		return 7 // debug
	}
}
