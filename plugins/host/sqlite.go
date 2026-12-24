package host

import (
	"context"
	"io"
)

// SQLiteService gives each plugin its own private SQLite database.
//
// The database lives in the plugin's data folder and survives restarts. Its size
// is capped by the manifest's maxSize, which an admin can change per plugin. A write
// past the cap fails with "database or disk is full"; reads and deletes still work.
// The manifest's migrations create and update the schema when the plugin loads.
//
// The database is sandboxed: ATTACH, VACUUM, temporary tables, load_extension and
// most PRAGMAs are refused. A plugin may read foreign_keys, page_count, page_size,
// freelist_count and max_page_count, and run optimize, quick_check, integrity_check,
// foreign_key_check and wal_checkpoint. It may also set user_version when the manifest
// has no migrations. A value or stored row holds at most 256KB, and a result at most 64 columns.
//
// Arguments cross the host boundary as JSON. An argument that is a whole number in the
// int64 range binds as an integer, any other number as a real; strings, booleans and null
// bind as they are, and arrays or objects are an error. In Query results, INTEGER and REAL
// are numbers, TEXT is a string, NULL is null and BLOB is a base64 string. JSON numbers are
// exact only up to 2^53, so store larger integers as TEXT, or read them with QueryRows.
//
//nd:hostservice name=SQLite permission=sqlite
type SQLiteService interface {
	// Exec runs one or more statements that return no rows.
	//
	// Parameters:
	//   - query: The SQL to run. It may hold several statements separated by ';'
	//   - args: Values for the '?' placeholders
	//
	// Returns the rows changed by the last statement and the last inserted row ID.
	// A transaction must end in the same call: one left open is rolled back, and the call fails.
	//nd:hostfunc
	Exec(ctx context.Context, query string, args []any) (rowsAffected int64, lastInsertID int64, err error)

	// Query runs one statement and returns all its rows.
	//
	// Parameters:
	//   - query: A single SQL statement
	//   - args: Values for the '?' placeholders
	//
	// Returns the column names and the rows, each row holding one value per column in the same order.
	// A result over 500 rows or 2MB of data fails: read a larger one with QueryRows.
	//nd:hostfunc
	Query(ctx context.Context, query string, args []any) (columns []string, rows [][]any, err error)

	// QueryRows runs one statement and reads a result of any size, row by row.
	//
	// Parameters:
	//   - query: A single SQL statement
	//   - args: Values for the '?' placeholders
	//
	// Returns the column names and the rows as a binary stream, which the PDK Rows helpers
	// decode. At most 2 cursors may be open per plugin, and each holds a database connection:
	// close it when done. Any cursor still open is closed when the plugin call ends.
	//nd:hostfunc
	QueryRows(ctx context.Context, query string, args []any) (columns []string, rows io.ReadCloser, err error)
}
