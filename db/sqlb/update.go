package sqlb

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

// UpdateBuilder builds an UPDATE statement. Like SelectBuilder, it is immutable.
type UpdateBuilder struct {
	table    SQL
	sets     []Sqlizer
	where    []Sqlizer
	suffixes []Sqlizer
}

// Update starts an UPDATE table statement.
func Update(table SQL) UpdateBuilder {
	return UpdateBuilder{table: table}
}

// Set assigns value to column. A Sqlizer value is rendered inline.
func (b UpdateBuilder) Set(column SQL, value any) UpdateBuilder {
	b.sets = with[Sqlizer](b.sets, Expr(column+" = ?", value))
	return b
}

// SetMap adds one Set per entry of clauses, in column order.
func (b UpdateBuilder) SetMap(clauses map[SQL]any) UpdateBuilder {
	for _, c := range slices.Sorted(maps.Keys(clauses)) {
		b = b.Set(c, clauses[c])
	}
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
	if args, err = appendParts(&buf, b.sets, ", ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " WHERE ", b.where, " AND ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " ", b.suffixes, " ", args); err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}
