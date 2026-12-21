package host

import "context"

// SQLiteService gives each plugin its own private SQLite database.
//
// The database lives in the plugin's data folder and survives restarts. Its size
// is capped by the manifest's maxSize, which an admin can change per plugin. A write
// past the cap fails with "database or disk is full"; reads and deletes still work.
//
// The database is sandboxed: ATTACH, VACUUM, temporary tables, load_extension and
// most PRAGMAs are refused. The allowed PRAGMAs are user_version, foreign_keys and
// the read-only table_info, table_xinfo, index_list, index_info, foreign_key_list,
// page_count, page_size and freelist_count.
//
// Arguments and results cross the host boundary as JSON. An argument that is a whole
// number in the int64 range binds as an integer, any other number as a real; strings,
// booleans and null bind as they are, and arrays or objects are an error. In results,
// INTEGER and REAL are numbers, TEXT is a string, NULL is null and BLOB is a base64
// string. JSON numbers are exact only up to 2^53, so store larger integers as TEXT.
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
	//nd:hostfunc
	Query(ctx context.Context, query string, args []any) (columns []string, rows [][]any, err error)

	// Migrate brings the database schema up to date.
	//
	// Entry i is the script for schema version i+1, and may hold several statements.
	// The version is kept in PRAGMA user_version. Only the entries after the current
	// version run, all in one transaction: if one fails, none of them is applied.
	// Always pass the full list, appending new entries at the end.
	//nd:hostfunc
	Migrate(ctx context.Context, migrations []string) error
}
