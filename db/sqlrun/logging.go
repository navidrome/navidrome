package sqlrun

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
)

type busyRetryKey struct{}

// WithBusyRetry marks ctx as running a statement its caller reruns when SQLite is busy, so a busy
// error is logged as a warning instead of an error.
func WithBusyRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, busyRetryKey{}, true)
}

// BusyRetry reports whether ctx was marked by WithBusyRetry.
func BusyRetry(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	retry, _ := ctx.Value(busyRetryKey{}).(bool)
	return retry
}

// ErrorCodes reports the SQLite result code and extended result code carried by err.
func ErrorCodes(err error) (code, extended int, ok bool) {
	var se sqlite3.Error
	if !errors.As(err, &se) {
		return 0, 0, false
	}
	return int(se.Code), int(se.ExtendedCode), true
}

// IsBusy reports whether err is SQLITE_BUSY, including BUSY_SNAPSHOT, which only a new transaction clears.
func IsBusy(err error) bool {
	code, _, ok := ErrorCodes(err)
	return ok && code == int(sqlite3.ErrBusy)
}

// logSQL logs a statement at trace level, or its failure at error level. A query that matched no
// rows is not a failure.
func logSQL(ctx context.Context, query sqlb.SQL, args []any, err error, rows int64, start time.Time) {
	if errors.Is(err, sql.ErrNoRows) {
		err, rows = nil, 0
	}
	quiet := err == nil || errors.Is(err, context.Canceled)
	if quiet && !log.IsGreaterOrEqualTo(log.LevelTrace) {
		return
	}
	fields := []any{ctx, "SQL: `" + string(query) + "`", "args", args, "rowsAffected", rows, "elapsedTime", time.Since(start)}
	if quiet {
		log.Trace(append(fields, err)...)
		return
	}
	// The result codes separate errors that share a message, notably SQLITE_BUSY from
	// SQLITE_BUSY_SNAPSHOT, which no busy_timeout can retry.
	if code, extended, ok := ErrorCodes(err); ok {
		fields = append(fields, "sqliteCode", code, "sqliteExtended", extended)
	}
	if IsBusy(err) && BusyRetry(ctx) {
		log.Warn(append(fields, err)...)
		return
	}
	log.Error(append(fields, err)...)
}
