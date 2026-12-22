package plugins

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/plugins/host"
	"github.com/navidrome/navidrome/utils/number"
)

const defaultMaxSQLiteSize = 1 * 1024 * 1024

// sqliteMigrationTimeout bounds the manifest migrations, which run outside any plugin call and its time limit.
var sqliteMigrationTimeout = time.Minute

const (
	sqliteMaxValueSize = 256 * 1024 // also caps a stored row
	sqliteMaxColumns   = 64
)

// sqlitePragmas lists the PRAGMAs a plugin may run, mapped to whether they may take an argument.
var sqlitePragmas = map[string]bool{
	"user_version":      false,
	"foreign_keys":      false,
	"page_count":        false,
	"page_size":         false,
	"freelist_count":    false,
	"max_page_count":    false,
	"optimize":          true,
	"quick_check":       true,
	"integrity_check":   true,
	"foreign_key_check": true,
	"wal_checkpoint":    true,
}

var sqliteDeniedActions = map[int]bool{
	sqlite3.SQLITE_ATTACH:              true,
	sqlite3.SQLITE_DETACH:              true,
	sqlite3.SQLITE_CREATE_TEMP_TABLE:   true,
	sqlite3.SQLITE_CREATE_TEMP_INDEX:   true,
	sqlite3.SQLITE_CREATE_TEMP_TRIGGER: true,
	sqlite3.SQLITE_CREATE_TEMP_VIEW:    true,
}

// authorize is the SQLite authorizer of a plugin database: it denies by default every PRAGMA not in sqlitePragmas.
func (s *sqliteSandbox) authorize(action int, arg1, arg2, database string) int {
	var allowed bool
	switch action {
	case sqlite3.SQLITE_PRAGMA:
		name := strings.ToLower(arg1)
		takesArg, ok := sqlitePragmas[name]
		allowed = ok && (takesArg || arg2 == "" || s.canSet(name))
	case sqlite3.SQLITE_FUNCTION:
		allowed = !strings.EqualFold(arg2, "load_extension")
	case sqlite3.SQLITE_TRANSACTION:
		// A migration that commits would leave its changes when a later one fails
		allowed = !s.runningMigrations.Load()
	default:
		allowed = !sqliteDeniedActions[action]
	}
	// Temp objects named with a schema prefix (temp.x) are authorized as main ones, so deny their database
	if allowed && !strings.EqualFold(database, "temp") {
		return sqlite3.SQLITE_OK
	}
	return sqlite3.SQLITE_DENY
}

// sqliteMaxSize returns the size cap of a plugin database: the admin size when set, else the manifest size.
func sqliteMaxSize(manifest, admin int64) int64 {
	if admin > 0 {
		return admin
	}
	return manifest
}

func manifestSQLiteSize(perm *SQLitePermission) (int64, error) {
	if perm == nil || perm.MaxSize == nil || *perm.MaxSize == "" {
		return defaultMaxSQLiteSize, nil
	}
	size, err := number.ParseSize(*perm.MaxSize)
	if err != nil {
		return 0, fmt.Errorf("invalid maxSize: %w", err)
	}
	return size, nil
}

// sqliteSandbox caps the connections of a plugin database at maxSize bytes and keeps them to its own file.
type sqliteSandbox struct {
	maxSize            int64
	walPath            string
	manifestMigrations bool
	// migrating and runningMigrations are set only while migrateDB runs, before the plugin can reach the database.
	// They are atomic because database/sql rolls back a timed-out migration on another goroutine.
	migrating         atomic.Bool
	runningMigrations atomic.Bool
}

// canSet reports whether a read-only PRAGMA may be set: migrateDB sets the ones it manages, and a
// plugin without manifest migrations may keep its own schema version.
func (s *sqliteSandbox) canSet(pragma string) bool {
	switch pragma {
	case "user_version":
		return s.migrating.Load() || !s.manifestMigrations
	case "foreign_keys":
		return s.migrating.Load()
	}
	return false
}

func (s *sqliteSandbox) connect(c *sqlite3.SQLiteConn) error {
	rows, err := c.Query("PRAGMA page_size", nil)
	if err != nil {
		return err
	}
	pageSize := []driver.Value{nil}
	err = rows.Next(pageSize)
	_ = rows.Close()
	if err != nil {
		return err
	}
	maxPages := min(max(s.maxSize/pageSize[0].(int64), 1), math.MaxInt32)
	if _, err := c.Exec(string("PRAGMA max_page_count = "+sqlb.Int(int(maxPages))), nil); err != nil {
		return err
	}
	if _, err := c.Exec("PRAGMA journal_size_limit = 0", nil); err != nil {
		return err
	}
	if _, err := c.Exec(string("PRAGMA wal_autocheckpoint = "+sqlb.Int(int(min(max(maxPages/4, 1), 1000)))), nil); err != nil {
		return err
	}
	c.SetLimit(sqlite3.SQLITE_LIMIT_ATTACHED, 0)
	// SQLite builds each value and row in memory before the result limits can see it
	c.SetLimit(sqlite3.SQLITE_LIMIT_LENGTH, sqliteMaxValueSize)
	c.SetLimit(sqlite3.SQLITE_LIMIT_COLUMN, sqliteMaxColumns)
	c.RegisterCommitHook(s.refuseOverWAL)
	c.RegisterAuthorizer(s.authorize)
	return nil
}

// refuseOverWAL rolls back a commit while the WAL is over the cap: a reader on an old snapshot stops it from being reset.
func (s *sqliteSandbox) refuseOverWAL() int {
	if fi, err := os.Stat(s.walPath); err == nil && fi.Size() > s.maxSize {
		return 1
	}
	return 0
}

type sqliteConnector struct {
	driver *sqlite3.SQLiteDriver
	dsn    string
}

func (c sqliteConnector) Connect(context.Context) (driver.Conn, error) { return c.driver.Open(c.dsn) }
func (c sqliteConnector) Driver() driver.Driver                        { return c.driver }

// sqliteServiceImpl implements host.SQLiteService on one database per plugin, shared by its instances.
type sqliteServiceImpl struct {
	pluginName string
	db         *sql.DB
	walPath    string
	maxSize    int64
	cursors    chan struct{} // a slot per open QueryRows cursor
}

func newSQLiteService(ctx context.Context, pluginName string, perm *SQLitePermission, adminMaxSize int64) (*sqliteServiceImpl, error) {
	manifestSize, err := manifestSQLiteSize(perm)
	if err != nil {
		return nil, err
	}
	maxSize := sqliteMaxSize(manifestSize, adminMaxSize)

	dataDir := filepath.Join(conf.Server().DataFolder.String(), "plugins", pluginName)
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, fmt.Errorf("creating plugin data directory: %w", err)
	}
	dbPath := filepath.Join(dataDir, "sqlite.db")
	var opts SQLiteOptions
	if perm != nil && perm.Options != nil {
		opts = *perm.Options
	}
	dsn := dbPath + "?_busy_timeout=5000&_journal_mode=WAL" +
		"&_foreign_keys=" + strconv.FormatBool(opts.ForeignKeys == nil || *opts.ForeignKeys) +
		"&_recursive_triggers=" + strconv.FormatBool(opts.RecursiveTriggers != nil && *opts.RecursiveTriggers)
	sandbox := &sqliteSandbox{maxSize: maxSize, walPath: dbPath + "-wal", manifestMigrations: perm != nil && len(perm.Migrations) > 0}
	drv := &sqlite3.SQLiteDriver{ConnectHook: sandbox.connect}
	db := sql.OpenDB(sqliteConnector{driver: drv, dsn: dsn})
	db.SetMaxOpenConns(sqliteMaxCursors + 1)
	db.SetMaxIdleConns(1)
	// The first connection turns on WAL; concurrent first opens fail with "database is locked" instead of waiting
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("opening plugin database: %w", err)
	}
	if sandbox.manifestMigrations {
		migrations := make([]sqlb.SQL, len(perm.Migrations))
		for i, m := range perm.Migrations {
			migrations[i] = sqlb.SQL(m)
		}
		migrateCtx, cancel := context.WithTimeout(ctx, sqliteMigrationTimeout)
		sandbox.migrating.Store(true)
		err := migrateDB(migrateCtx, db, migrations, sandbox.runningMigrations.Store)
		sandbox.migrating.Store(false)
		cancel()
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("migrating plugin database: %w", err)
		}
	}

	slog.Debug("Initialized plugin SQLite database", "plugin", pluginName, "path", dbPath, "maxSize", humanize.Bytes(uint64(maxSize)))
	return &sqliteServiceImpl{pluginName: pluginName, db: db, walPath: sandbox.walPath, maxSize: maxSize,
		cursors: make(chan struct{}, sqliteMaxCursors)}, nil
}

// bindSQLiteArgs turns JSON-decoded arguments into driver values, binding whole numbers as integers.
func bindSQLiteArgs(args []any) ([]any, error) {
	bound := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case float64:
			if v == math.Trunc(v) && v >= math.MinInt64 && v < math.MaxInt64 {
				bound[i] = int64(v)
			} else {
				bound[i] = v
			}
		case string, bool, nil:
			bound[i] = v
		default:
			return nil, fmt.Errorf("argument %d: arrays and objects cannot be bound", i+1)
		}
	}
	return bound, nil
}

var errSQLiteWALFull = errors.New("database or disk is full: too many writes while a QueryRows cursor or a long query was open")

var errSQLiteOpenTx = errors.New("transaction left open at the end of the call was rolled back")

const (
	sqliteMaxResultRows  = 500
	sqliteMaxResultBytes = 2 * 1024 * 1024
)

var errSQLiteResultTooLarge = errors.New("query result is over 500 rows or 2MB: use QueryRows to read it row by row")

// sqliteMaxCursors is below the pool size, so one connection always stays free for Exec and Query.
const sqliteMaxCursors = 2

var errSQLiteTooManyCursors = errors.New("too many open QueryRows cursors: a plugin may keep at most 2 open, close one first")

// sqliteValueSize is the size a value adds to a query result: the length of a text or blob, 8 bytes for the rest.
func sqliteValueSize(v any) int {
	switch v := v.(type) {
	case string:
		return len(v)
	case []byte:
		return len(v)
	}
	return 8
}

// withConn runs fn on one connection, and ends it with releaseSQLiteConn as the next call may get another connection.
func (s *sqliteServiceImpl) withConn(ctx context.Context, fn func(*sql.Conn) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	s.trimWAL(ctx, conn, 0)
	return sqliteWALError(releaseSQLiteConn(conn, fn(conn)))
}

// trimWAL resets a WAL over the cap once no reader needs its frames, since refuseOverWAL blocks the commit that would.
// ownCursors is the number of cursor slots the caller holds, which are not readers yet.
func (s *sqliteServiceImpl) trimWAL(ctx context.Context, conn *sql.Conn, ownCursors int) {
	if fi, err := os.Stat(s.walPath); err != nil || fi.Size() <= s.maxSize || len(s.cursors) > ownCursors {
		return
	}
	var busy, frames, done int
	// PASSIVE does not wait for a long reader, as TRUNCATE would
	if conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &done) != nil || frames != done {
		return
	}
	_, _ = conn.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
}

// sqliteWALError turns the error of a commit refused by refuseOverWAL, which plugins cannot get any other way, into errSQLiteWALFull.
func sqliteWALError(err error) error {
	var se sqlite3.Error
	if errors.As(err, &se) && se.ExtendedCode == sqlite3.ErrConstraintCommitHook {
		return errSQLiteWALFull
	}
	return err
}

// releaseSQLiteConn rolls back a transaction left open on conn, returns conn to the pool and passes err on.
func releaseSQLiteConn(conn *sql.Conn, err error) error {
	defer conn.Close()
	return conn.Raw(func(dc any) error {
		c := dc.(*sqlite3.SQLiteConn)
		if c.AutoCommit() {
			return err
		}
		if _, rbErr := c.Exec("ROLLBACK", nil); rbErr != nil {
			return driver.ErrBadConn
		}
		if err == nil {
			err = errSQLiteOpenTx
		}
		return err
	})
}

func (s *sqliteServiceImpl) Exec(ctx context.Context, query string, args []any) (int64, int64, error) {
	bound, err := bindSQLiteArgs(args)
	if err != nil {
		return 0, 0, err
	}
	var affected, lastID int64
	err = s.withConn(ctx, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, query, bound...)
		if err != nil {
			return err
		}
		if affected, err = res.RowsAffected(); err != nil {
			return err
		}
		lastID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	log.TraceContext(ctx, "SQLite.Exec", "plugin", s.pluginName, "rowsAffected", affected)
	return affected, lastID, nil
}

func (s *sqliteServiceImpl) Query(ctx context.Context, query string, args []any) ([]string, [][]any, error) {
	bound, err := bindSQLiteArgs(args)
	if err != nil {
		return nil, nil, err
	}
	var columns []string
	var result [][]any
	err = s.withConn(ctx, func(conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, query, bound...)
		if err != nil {
			return err
		}
		defer rows.Close()
		columns, result, err = readSQLiteResult(rows)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	log.TraceContext(ctx, "SQLite.Query", "plugin", s.pluginName, "rows", len(result))
	return columns, result, nil
}

// readSQLiteResult reads a whole Query result, refusing one over the Query limits.
func readSQLiteResult(rows *sql.Rows) ([]string, [][]any, error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	var result [][]any
	size := 0
	for rows.Next() {
		if len(result) == sqliteMaxResultRows {
			return nil, nil, errSQLiteResultTooLarge
		}
		row, err := scanSQLiteRow(rows, len(columns))
		if err != nil {
			return nil, nil, err
		}
		for _, v := range row {
			size += sqliteValueSize(v)
		}
		if size > sqliteMaxResultBytes {
			return nil, nil, errSQLiteResultTooLarge
		}
		result = append(result, row)
	}
	return columns, result, rows.Err()
}

func scanSQLiteRow(rows *sql.Rows, columns int) ([]any, error) {
	row := make([]any, columns)
	dest := make([]any, columns)
	for i := range row {
		dest[i] = &row[i]
	}
	return row, rows.Scan(dest...)
}

func (s *sqliteServiceImpl) QueryRows(ctx context.Context, query string, args []any) ([]string, io.ReadCloser, error) {
	bound, err := bindSQLiteArgs(args)
	if err != nil {
		return nil, nil, err
	}
	select {
	case s.cursors <- struct{}{}:
	default:
		return nil, nil, errSQLiteTooManyCursors
	}
	// ctx is the plugin call's: it lives until the call ends, past this host function
	c, err := s.openCursor(ctx, query, bound)
	if err != nil {
		<-s.cursors
		return nil, nil, err
	}
	c.release = func() { <-s.cursors }
	log.TraceContext(ctx, "SQLite.QueryRows", "plugin", s.pluginName, "columns", len(c.columns))
	return c.columns, c, nil
}

func (s *sqliteServiceImpl) openCursor(ctx context.Context, query string, args []any) (*sqliteCursor, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	s.trimWAL(ctx, conn, 1)
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, releaseSQLiteConn(conn, err)
	}
	return newSQLiteCursor(conn, rows)
}

func newSQLiteCursor(conn *sql.Conn, rows *sql.Rows) (*sqliteCursor, error) {
	columns, err := rows.Columns()
	if err != nil {
		_ = rows.Close()
		return nil, releaseSQLiteConn(conn, err)
	}
	return &sqliteCursor{conn: conn, rows: rows, columns: columns}, nil
}

const sqliteCursorBatchRows = 100

// Type bytes of the QueryRows wire format; see the SQLite section of plugins/README.md.
const (
	sqliteWireNull byte = iota
	sqliteWireInteger
	sqliteWireReal
	sqliteWireText
	sqliteWireBlob
	sqliteWireBool
)

var errSQLiteCursorClosed = errors.New("cursor is closed")

// sqliteCursor streams the rows of a QueryRows result in batches, on a connection it holds until closed.
type sqliteCursor struct {
	conn    *sql.Conn
	rows    *sql.Rows
	columns []string
	release func()

	mu     sync.Mutex // the call's timeout may close the cursor while the plugin reads it
	buf    bytes.Buffer
	err    error // io.EOF, a query error, or errSQLiteCursorClosed
	closed bool
}

func (c *sqliteCursor) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.buf.Len() == 0 && c.err == nil {
		c.err = c.fetch()
	}
	if c.buf.Len() > 0 {
		return c.buf.Read(p)
	}
	return 0, c.err
}

// fetch encodes the next batch of rows into buf, and returns io.EOF after the last row.
func (c *sqliteCursor) fetch() error {
	for range sqliteCursorBatchRows {
		if c.buf.Len() > sqliteMaxResultBytes {
			return nil
		}
		if !c.rows.Next() {
			return cmp.Or(sqliteWALError(c.rows.Err()), io.EOF)
		}
		row, err := scanSQLiteRow(c.rows, len(c.columns))
		if err != nil {
			return err
		}
		for _, v := range row {
			if err := appendSQLiteValue(&c.buf, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// appendSQLiteValue encodes v as its type byte and little-endian payload. Times are TEXT in the
// RFC 3339 form that Query returns them in.
func appendSQLiteValue(buf *bytes.Buffer, v any) error {
	switch v := v.(type) {
	case nil:
		buf.WriteByte(sqliteWireNull)
	case int64:
		buf.WriteByte(sqliteWireInteger)
		buf.Write(binary.LittleEndian.AppendUint64(buf.AvailableBuffer(), uint64(v)))
	case float64:
		buf.WriteByte(sqliteWireReal)
		buf.Write(binary.LittleEndian.AppendUint64(buf.AvailableBuffer(), math.Float64bits(v)))
	case string:
		writeSQLiteLength(buf, sqliteWireText, len(v))
		buf.WriteString(v)
	case []byte:
		writeSQLiteLength(buf, sqliteWireBlob, len(v))
		buf.Write(v)
	case bool:
		var b byte
		if v {
			b = 1
		}
		buf.Write([]byte{sqliteWireBool, b})
	case time.Time:
		return appendSQLiteValue(buf, v.Format(time.RFC3339Nano))
	default:
		return fmt.Errorf("unsupported SQLite value type %T", v)
	}
	return nil
}

func writeSQLiteLength(buf *bytes.Buffer, typ byte, n int) {
	buf.WriteByte(typ)
	buf.Write(binary.LittleEndian.AppendUint32(buf.AvailableBuffer(), uint32(n)))
}

// Close returns the connection, rolling back a transaction the query left open, and frees the cursor's slot.
func (c *sqliteCursor) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	c.err = errSQLiteCursorClosed
	c.buf = bytes.Buffer{}
	err := releaseSQLiteConn(c.conn, c.rows.Close())
	c.release()
	return err
}

func (s *sqliteServiceImpl) Close() error {
	slog.Debug("Closing plugin SQLite database", "plugin", s.pluginName)
	return s.db.Close()
}

var (
	_ host.SQLiteService = (*sqliteServiceImpl)(nil)
	_ io.Closer          = (*sqliteServiceImpl)(nil)
)
