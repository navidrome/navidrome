package sqlb

import (
	"errors"
	"strings"
)

// InsertBuilder builds an INSERT statement. Like SelectBuilder, it is immutable.
type InsertBuilder struct {
	into     SQL
	columns  []SQL
	values   [][]any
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
	b.values = with(b.values, values)
	return b
}

// SetMap replaces the columns and values with one row from clauses, in column order.
func (b InsertBuilder) SetMap(clauses map[SQL]any) InsertBuilder {
	cols := sortedKeys(clauses)
	vals := make([]any, len(cols))
	for i, c := range cols {
		vals[i] = clauses[c]
	}
	b.columns = cols
	b.values = [][]any{vals}
	return b
}

// Select inserts the rows of sel. It takes precedence over Values.
func (b InsertBuilder) Select(sel SelectBuilder) InsertBuilder {
	b.sel = &sel
	return b
}

func (b InsertBuilder) Suffix(sql SQL, args ...any) InsertBuilder {
	b.suffixes = with(b.suffixes, Expr(sql, args...))
	return b
}

func (b InsertBuilder) ToSQL() (SQL, []any, error) {
	if b.into == "" {
		return "", nil, errors.New("insert statements must specify a table")
	}
	if len(b.values) == 0 && b.sel == nil {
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
		args, err = appendParts(&buf, []Sqlizer{*b.sel}, "", args)
	} else {
		args, err = b.appendValues(&buf, args)
	}
	if err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " ", b.suffixes, " ", args); err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}

func (b InsertBuilder) appendValues(buf *strings.Builder, args []any) ([]any, error) {
	buf.WriteString("VALUES ")
	for r, row := range b.values {
		if r > 0 {
			buf.WriteString(",")
		}
		buf.WriteString("(")
		for i, val := range row {
			if i > 0 {
				buf.WriteString(",")
			}
			s, ok := val.(Sqlizer)
			if !ok {
				buf.WriteString("?")
				args = append(args, val)
				continue
			}
			vsql, vargs, err := s.ToSQL()
			if err != nil {
				return nil, err
			}
			buf.WriteString(string(vsql))
			args = append(args, vargs...)
		}
		buf.WriteString(")")
	}
	return args, nil
}
