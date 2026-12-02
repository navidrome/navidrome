package sqlb

import (
	"cmp"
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
	values   map[SQL]any // the one row set by SetMap, Model and Set
	noUpdate map[SQL]bool
	target   []SQL
	sel      *SelectBuilder
	suffixes []Sqlizer
	err      error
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

// SetMap inserts one row from clauses, in column order. It replaces the columns and rows given before.
func (b InsertBuilder) SetMap(clauses map[SQL]any) InsertBuilder {
	return b.setValues(maps.Clone(clauses))
}

func (b InsertBuilder) setValues(values map[SQL]any) InsertBuilder {
	b.columns, b.rows = nil, nil
	b.values = values
	return b
}

// Model inserts one row from the fields of rec, tagged as for reads plus omitempty, writeonly and noupdate.
// Like SetMap, it replaces the columns and rows given before. A mapping error is returned by ToSQL.
func (b InsertBuilder) Model[T any](rec *T) InsertBuilder {
	values, si, err := columnValues(rec)
	if err != nil {
		b.err = cmp.Or(b.err, err)
		return b
	}
	b.noUpdate = si.noUpdate
	return b.setValues(values)
}

// Set adds column to the row of SetMap or Model, replacing its value if it is already there.
func (b InsertBuilder) Set(column SQL, value any) InsertBuilder {
	values := make(map[SQL]any, len(b.values)+1)
	maps.Copy(values, b.values)
	values[column] = value
	b.values = values
	return b
}

// Remove drops columns from the row of SetMap or Model.
func (b InsertBuilder) Remove(columns ...SQL) InsertBuilder {
	b.values = maps.Clone(b.values)
	for _, c := range columns {
		delete(b.values, c)
	}
	return b
}

// OnConflictUpdate makes a row that conflicts on target update the existing one instead, setting
// every inserted column but the target and the noupdate ones of the Model.
func (b InsertBuilder) OnConflictUpdate(target ...SQL) InsertBuilder {
	if len(target) == 0 {
		b.err = cmp.Or(b.err, errors.New("insert statements need a conflict target to update on conflict"))
	}
	b.target = slices.Clone(target)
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
	if b.err != nil {
		return "", nil, b.err
	}
	if b.into == "" {
		return "", nil, errors.New("insert statements must specify a table")
	}
	if b.values != nil {
		if len(b.rows) > 0 || len(b.columns) > 0 {
			return "", nil, errors.New("insert statements cannot mix Columns or Values with SetMap, Model or Set")
		}
		b.columns = slices.Sorted(maps.Keys(b.values))
		vals := make([]any, len(b.columns))
		for i, c := range b.columns {
			vals[i] = b.values[c]
		}
		if len(vals) > 0 {
			b.rows = []Sqlizer{row(vals)}
		}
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
	if len(b.target) > 0 {
		if err = b.writeUpsert(&buf); err != nil {
			return "", nil, err
		}
	}
	if args, err = appendClause(&buf, " ", b.suffixes, " ", args); err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}

func (b InsertBuilder) writeUpsert(buf *strings.Builder) error {
	var sets []SQL
	for _, c := range b.columns {
		if !b.noUpdate[c] && !slices.Contains(b.target, c) {
			sets = append(sets, c+" = excluded."+c)
		}
	}
	if len(sets) == 0 {
		return errors.New("insert statements need a column to update on conflict")
	}
	buf.WriteString(" ON CONFLICT(" + string(Join(b.target, ",")) + ") DO UPDATE SET " + string(Join(sets, ", ")))
	return nil
}
