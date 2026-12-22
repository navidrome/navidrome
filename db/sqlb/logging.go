package sqlb

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/navidrome/navidrome/log"
)

type retryKey struct{}

// WithRetry marks ctx as running a statement its caller reruns on a transient error, so that error
// is logged as a warning instead of an error.
func WithRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, retryKey{}, true)
}

func willRetry(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	retry, _ := ctx.Value(retryKey{}).(bool)
	return retry
}

type errorClassifier func(err error) (fields []any, transient bool)

var classifier atomic.Pointer[errorClassifier]

// SetErrorClassifier sets how a failed statement's error is logged: c returns driver-specific log
// fields, and whether the error is transient. The driver's package calls it once; nil removes it.
func SetErrorClassifier(c func(err error) (fields []any, transient bool)) {
	ec := errorClassifier(c)
	classifier.Store(&ec)
}

func classify(err error) ([]any, bool) {
	if c := classifier.Load(); c != nil && *c != nil {
		return (*c)(err)
	}
	return nil, false
}

// logSQL logs a statement at trace level, or its failure at error level (warning if the caller will
// retry it). No rows and a canceled context are not failures.
func logSQL(ctx context.Context, query SQL, args []any, err error, rows int64, start time.Time) {
	if errors.Is(err, sql.ErrNoRows) {
		err, rows = nil, 0
	}
	quiet := err == nil || errors.Is(err, context.Canceled)
	if quiet && !slog.Default().Enabled(ctx, log.LevelTrace) {
		return
	}
	msg := "SQL: `" + string(query) + "`"
	fields := []any{"args", args, "rowsAffected", rows, "elapsedTime", time.Since(start), "error", err}
	if quiet {
		log.TraceContext(ctx, msg, fields...)
		return
	}
	extra, transient := classify(err)
	fields = append(fields, extra...)
	if transient && willRetry(ctx) {
		slog.WarnContext(ctx, msg, fields...)
		return
	}
	slog.ErrorContext(ctx, msg, fields...)
}
