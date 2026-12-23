// Package log installs Navidrome's handler as the log/slog default. Code logs with log/slog, and uses
// this package only for the levels slog lacks and to configure the output.
package log

import (
	"cmp"
	"context"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Levels that log/slog does not define.
const (
	LevelTrace = slog.LevelDebug - 4
	LevelFatal = slog.LevelError + 4
)

type levelPath struct {
	path  string
	level slog.Level
}

var (
	currentLevel  slog.LevelVar
	levelPaths    atomic.Pointer[[]levelPath]
	redacting     atomic.Bool
	logSourceLine atomic.Bool
)

func init() {
	slog.SetDefault(slog.New(NewHandler(newOutputHandler(os.Stderr))))
	// Lines from the standard log package, such as net/http server errors, are rarely informational.
	slog.SetLogLoggerLevel(slog.LevelWarn)
}

// SetLevel sets the global log level.
func SetLevel(l slog.Level) {
	currentLevel.Set(l)
}

// CurrentLevel returns the global log level, ignoring the levels set for specific paths.
func CurrentLevel() slog.Level {
	return currentLevel.Level()
}

// ParseLogLevel converts a level name to a level. Unknown names mean info.
func ParseLogLevel(l string) slog.Level {
	switch strings.ToLower(l) {
	case "fatal":
		return LevelFatal
	case "error":
		return slog.LevelError
	case "warn":
		return slog.LevelWarn
	case "debug":
		return slog.LevelDebug
	case "trace":
		return LevelTrace
	default:
		return slog.LevelInfo
	}
}

// SetLogLevels sets the log levels for specific paths in the codebase.
func SetLogLevels(levels map[string]string) {
	if len(levels) == 0 {
		levelPaths.Store(nil)
		return
	}
	paths := make([]levelPath, 0, len(levels))
	for k, v := range levels {
		paths = append(paths, levelPath{path: k, level: ParseLogLevel(v)})
	}
	slices.SortFunc(paths, func(a, b levelPath) int { return cmp.Compare(b.path, a.path) })
	levelPaths.Store(&paths)
}

// SetLogSourceLine makes each entry include the file and line that logged it.
func SetLogSourceLine(enabled bool) {
	logSourceLine.Store(enabled)
}

// SetRedacting hides credentials in the log entries.
func SetRedacting(enabled bool) {
	redacting.Store(enabled)
}

// SetOutput sends the log to w, in color if w is a terminal.
func SetOutput(w io.Writer) {
	if runtime.GOOS == "windows" {
		w = CRLFWriter(w)
	}
	slog.SetDefault(slog.New(NewHandler(newOutputHandler(w))))
}

// EnableJournalFormat sends the log to stderr with syslog priority prefixes for systemd-journald.
// Only call this when JOURNAL_STREAM is set.
func EnableJournalFormat() {
	slog.SetDefault(slog.New(NewHandler(newJournalHandler(os.Stderr))))
}

// Trace logs at LevelTrace.
func Trace(msg string, args ...any) {
	logAt(context.Background(), LevelTrace, msg, args)
}

// TraceContext logs at LevelTrace with the given context.
func TraceContext(ctx context.Context, msg string, args ...any) {
	logAt(ctx, LevelTrace, msg, args)
}

// Fatal logs at LevelFatal, then exits the process.
func Fatal(msg string, args ...any) {
	logAt(context.Background(), LevelFatal, msg, args)
	os.Exit(1)
}

// FatalContext logs at LevelFatal with the given context, then exits the process.
func FatalContext(ctx context.Context, msg string, args ...any) {
	logAt(ctx, LevelFatal, msg, args)
	os.Exit(1)
}

// logAt builds the record itself because slog.Log would report this package as the source.
func logAt(ctx context.Context, level slog.Level, msg string, args []any) {
	h := slog.Default().Handler()
	if !h.Enabled(ctx, level) {
		return
	}
	var pcs [1]uintptr
	runtime.Callers(3, pcs[:]) // skip Callers, logAt and its exported caller
	r := slog.NewRecord(time.Now(), level, msg, pcs[0])
	r.Add(args...)
	_ = h.Handle(ctx, r)
}
