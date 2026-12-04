package sqlb

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"
)

// UpdateBuilder builds an UPDATE statement. Like SelectBuilder, it is immutable.
type UpdateBuilder struct {
	table    SQL
	sets     []setClause
	where    []Sqlizer
	suffixes []Sqlizer
	err      error
}

type setClause struct {
	column SQL
	value  any
}

// Update starts an UPDATE table statement.
func Update(table SQL) UpdateBuilder {
	return UpdateBuilder{table: table}
}

// Set assigns value to column, replacing an earlier Set of the same column. A Sqlizer value is rendered inline.
func (b UpdateBuilder) Set(column SQL, value any) UpdateBuilder {
	b.sets = setColumn(with(b.sets), column, value)
	return b
}

// SetMap adds one Set per entry of clauses, in column order.
func (b UpdateBuilder) SetMap(clauses map[SQL]any) UpdateBuilder {
	sets := append(make([]setClause, 0, len(b.sets)+len(clauses)), b.sets...)
	for _, c := range slices.Sorted(maps.Keys(clauses)) {
		sets = setColumn(sets, c, clauses[c])
	}
	b.sets = sets
	return b
}

// setColumn sets column in sets, which the caller owns.
func setColumn(sets []setClause, column SQL, value any) []setClause {
	if i := slices.IndexFunc(sets, func(s setClause) bool { return s.column == column }); i >= 0 {
		sets[i].value = value
		return sets
	}
	return append(sets, setClause{column, value})
}

// Model sets the columns of rec, as Insert's Model maps them, except those tagged noupdate. When cols
// is not empty, only the columns it names are set, each given as an exact column or a Go field name in any case.
func (b UpdateBuilder) Model[T any](rec *T, cols ...string) UpdateBuilder {
	values, si, err := columnValues(rec)
	if err != nil {
		b.err = cmp.Or(b.err, err)
		return b
	}
	return b.SetMap(si.updateValues(values, cols))
}

// Remove drops the Sets of columns.
func (b UpdateBuilder) Remove(columns ...SQL) UpdateBuilder {
	b.sets = slices.DeleteFunc(slices.Clone(b.sets), func(s setClause) bool { return slices.Contains(columns, s.column) })
	return b
}

// Where adds a condition, joined to earlier ones with AND. A nil condition is ignored.
func (b UpdateBuilder) Where(cond Sqlizer) UpdateBuilder {
	if cond == nil {
		return b
	}
	b.where = with(b.where, cond)
	return b
}

func (b UpdateBuilder) Suffix(sql SQL, args ...any) UpdateBuilder {
	b.suffixes = with[Sqlizer](b.suffixes, Expr(sql, args...))
	return b
}

func (b UpdateBuilder) ToSQL() (SQL, []any, error) {
	if b.err != nil {
		return "", nil, b.err
	}
	if b.table == "" {
		return "", nil, errors.New("update statements must specify a table")
	}
	if len(b.sets) == 0 {
		return "", nil, errors.New("update statements must have at least one Set clause")
	}
	var buf strings.Builder
	var args []any
	var err error
	buf.WriteString("UPDATE " + string(b.table) + " SET ")
	for i, s := range b.sets {
		if i > 0 {
			buf.WriteString(", ")
		}
		buf.WriteString(string(s.column) + " = ")
		if args, err = appendValue(&buf, s.value, args); err != nil {
			return "", nil, err
		}
	}
	if args, err = appendClause(&buf, " WHERE ", b.where, " AND ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " ", b.suffixes, " ", args); err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}

// appendValue writes a "?" for value, or renders it inline when it is a Sqlizer.
func appendValue(buf *strings.Builder, value any, args []any) ([]any, error) {
	s, ok := value.(Sqlizer)
	if !ok {
		buf.WriteString("?")
		return append(args, value), nil
	}
	ssql, sargs, err := s.ToSQL()
	if err != nil {
		return nil, err
	}
	buf.WriteString(string(ssql))
	return append(args, sargs...), nil
}
