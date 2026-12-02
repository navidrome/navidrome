package sqlb

import (
	"database/sql"
	"iter"
)

// ColumnName exposes columnName to the external test package.
var ColumnName = columnName

// LogSQL exposes logSQL to the external test package.
var LogSQL = logSQL

// IterRows exposes iterRows to the external test package.
func IterRows[T any](rows *sql.Rows) iter.Seq2[T, error] { return iterRows[T](rows) }

// QueryWith exposes queryWith to the external test package.
var QueryWith = queryWith
