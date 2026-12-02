package sqlb

// ColumnName exposes columnName to the external test package.
var ColumnName = columnName

// LogSQL exposes logSQL to the external test package.
var LogSQL = logSQL

// ColumnValues exposes columnValues to the external test package.
func ColumnValues[T any](rec *T) (map[SQL]any, error) {
	values, _, err := columnValues(rec)
	return values, err
}
