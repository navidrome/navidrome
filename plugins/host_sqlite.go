package plugins

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/plugins/host"
	"github.com/navidrome/navidrome/utils/number"
)

const defaultMaxSQLiteSize = 1 * 1024 * 1024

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
	manifestMigrations bool
	// migrating is set only while migrateDB runs, before the plugin can reach the database
	migrating bool
}

// canSet reports whether a read-only PRAGMA may be set: migrateDB sets the ones it manages, and a
// plugin without manifest migrations may keep its own schema version.
func (s *sqliteSandbox) canSet(pragma string) bool {
	switch pragma {
	case "user_version":
		return s.migrating || !s.manifestMigrations
	case "foreign_keys":
		return s.migrating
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
	c.SetLimit(sqlite3.SQLITE_LIMIT_ATTACHED, 0)
	c.RegisterAuthorizer(s.authorize)
	return nil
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
	sandbox := &sqliteSandbox{maxSize: maxSize, manifestMigrations: perm != nil && len(perm.Migrations) > 0}
	drv := &sqlite3.SQLiteDriver{ConnectHook: sandbox.connect}
	db := sql.OpenDB(sqliteConnector{driver: drv, dsn: dsn})
	db.SetMaxOpenConns(3)
	db.SetMaxIdleConns(1)
	// The first connection turns on WAL; concurrent first opens fail with "database is locked" instead of waiting
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("opening plugin database: %w", err)
	}
	if perm != nil {
		migrations := make([]sqlb.SQL, len(perm.Migrations))
		for i, m := range perm.Migrations {
			migrations[i] = sqlb.SQL(m)
		}
		sandbox.migrating = true
		err := migrateDB(ctx, db, migrations)
		sandbox.migrating = false
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("migrating plugin database: %w", err)
		}
	}

	log.Debug("Initialized plugin SQLite database", "plugin", pluginName, "path", dbPath, "maxSize", humanize.Bytes(uint64(maxSize)))
	return &sqliteServiceImpl{pluginName: pluginName, db: db}, nil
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

var errSQLiteOpenTx = errors.New("transaction left open at the end of the call was rolled back")

const (
	sqliteMaxResultRows  = 500
	sqliteMaxResultBytes = 2 * 1024 * 1024
)

var errSQLiteResultTooLarge = errors.New("query result is over 500 rows or 2MB: use QueryRows to read it row by row")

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

// withConn runs fn on one connection and rolls back a transaction it leaves open, as the next call may get another connection.
func (s *sqliteServiceImpl) withConn(ctx context.Context, fn func(*sql.Conn) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	err = fn(conn)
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
	log.Trace(ctx, "SQLite.Exec", "plugin", s.pluginName, "rowsAffected", affected)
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
		if columns, err = rows.Columns(); err != nil {
			return err
		}
		dest := make([]any, len(columns))
		size := 0
		for rows.Next() {
			if len(result) == sqliteMaxResultRows {
				return errSQLiteResultTooLarge
			}
			row := make([]any, len(columns))
			for i := range row {
				dest[i] = &row[i]
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			for _, v := range row {
				size += sqliteValueSize(v)
			}
			if size > sqliteMaxResultBytes {
				return errSQLiteResultTooLarge
			}
			result = append(result, row)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, nil, err
	}
	log.Trace(ctx, "SQLite.Query", "plugin", s.pluginName, "rows", len(result))
	return columns, result, nil
}

func (s *sqliteServiceImpl) Close() error {
	log.Debug("Closing plugin SQLite database", "plugin", s.pluginName)
	return s.db.Close()
}

var (
	_ host.SQLiteService = (*sqliteServiceImpl)(nil)
	_ io.Closer          = (*sqliteServiceImpl)(nil)
)
