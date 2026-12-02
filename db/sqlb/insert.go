package sqlb

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// InsertBuilder builds an INSERT statement. Like SelectBuilder, it is immutable.
type InsertBuilder struct {
	into     SQL
	columns  []SQL
	rows     []Sqlizer
	sel      *SelectBuilder
	suffixes []Sqlizer
}

// Insert starts an INSERT INTO table statement.
func Insert(table SQL) InsertBuilder {
	return InsertBuilder{into: table}
}

func (b InsertBuilder) Columns(columns ...SQL) InsertBuilder {
	b.columns = with(b.columns, columns...)
	return b
}

// Values adds one row. A Sqlizer value is rendered inline instead of as a "?".
func (b InsertBuilder) Values(values ...any) InsertBuilder {
	b.rows = with(b.rows, row(values))
	return b
}

// SetMap replaces the columns and values with one row from clauses, in column order.
func (b InsertBuilder) SetMap(clauses map[SQL]any) InsertBuilder {
	cols := slices.Sorted(maps.Keys(clauses))
	vals := make([]any, len(cols))
	for i, c := range cols {
		vals[i] = clauses[c]
	}
	b.columns = cols
	b.rows = []Sqlizer{row(vals)}
	return b
}

func row(values []any) Sqlizer {
	return Expr("("+Placeholders(len(values))+")", values...)
}

// Select inserts the rows of sel. It takes precedence over Values.
func (b InsertBuilder) Select(sel SelectBuilder) InsertBuilder {
	b.sel = &sel
	return b
}

func (b InsertBuilder) Suffix(sql SQL, args ...any) InsertBuilder {
	b.suffixes = with[Sqlizer](b.suffixes, Expr(sql, args...))
	return b
}

func (b InsertBuilder) ToSQL() (SQL, []any, error) {
	if b.into == "" {
		return "", nil, errors.New("insert statements must specify a table")
	}
	if len(b.rows) == 0 && b.sel == nil {
		return "", nil, errors.New("insert statements must have at least one set of values or select clause")
	}
	var buf strings.Builder
	var args []any
	var err error
	buf.WriteString("INSERT INTO " + string(b.into) + " ")
	if len(b.columns) > 0 {
		buf.WriteString("(" + string(Join(b.columns, ",")) + ") ")
	}
	if b.sel != nil {
		var ssql SQL
		ssql, args, err = b.sel.ToSQL()
		buf.WriteString(string(ssql))
	} else {
		buf.WriteString("VALUES ")
		args, err = appendParts(&buf, b.rows, ",", args)
	}
	if err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " ", b.suffixes, " ", args); err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}
