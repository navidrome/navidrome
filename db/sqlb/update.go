package sqlb

import (
	"errors"
	"strings"
)

// UpdateBuilder builds an UPDATE statement. Like SelectBuilder, it is immutable.
type UpdateBuilder struct {
	table    SQL
	sets     []setClause
	where    []Sqlizer
	suffixes []Sqlizer
}

type setClause struct {
	column SQL
	value  any
}

// Update starts an UPDATE table statement.
func Update(table SQL) UpdateBuilder {
	return UpdateBuilder{table: table}
}

// Set assigns value to column. A Sqlizer value is rendered inline, and a SelectBuilder in parentheses.
func (b UpdateBuilder) Set(column SQL, value any) UpdateBuilder {
	b.sets = with(b.sets, setClause{column: column, value: value})
	return b
}

// SetMap adds one Set per entry of clauses, in column order.
func (b UpdateBuilder) SetMap(clauses map[SQL]any) UpdateBuilder {
	for _, c := range sortedKeys(clauses) {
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
	b.suffixes = with(b.suffixes, Expr(sql, args...))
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
	for i, s := range b.sets {
		if i > 0 {
			buf.WriteString(", ")
		}
		buf.WriteString(string(s.column) + " = ")
		v, ok := s.value.(Sqlizer)
		if !ok {
			buf.WriteString("?")
			args = append(args, s.value)
			continue
		}
		vsql, vargs, err := v.ToSQL()
		if err != nil {
			return "", nil, err
		}
		if _, isSelect := v.(SelectBuilder); isSelect {
			vsql = "(" + vsql + ")"
		}
		buf.WriteString(string(vsql))
		args = append(args, vargs...)
	}
	if args, err = appendClause(&buf, " WHERE ", b.where, " AND ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " ", b.suffixes, " ", args); err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}
