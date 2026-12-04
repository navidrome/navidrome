package sqlb

import (
	"errors"
	"strings"
)

// DeleteBuilder builds a DELETE statement. Like SelectBuilder, it is immutable.
type DeleteBuilder struct {
	from  SQL
	where []Sqlizer
}

// Delete starts a DELETE FROM table statement.
func Delete(table SQL) DeleteBuilder {
	return DeleteBuilder{from: table}
}

// Where adds a condition, joined to earlier ones with AND. A nil condition is ignored.
func (b DeleteBuilder) Where(cond Sqlizer) DeleteBuilder {
	if cond == nil {
		return b
	}
	b.where = with(b.where, cond)
	return b
}

func (b DeleteBuilder) ToSQL() (SQL, []any, error) {
	if b.from == "" {
		return "", nil, errors.New("delete statements must specify a From table")
	}
	var buf strings.Builder
	buf.WriteString("DELETE FROM " + string(b.from))
	args, err := appendClause(&buf, " WHERE ", b.where, " AND ", nil)
	if err != nil {
		return "", nil, err
	}
	return SQL(buf.String()), args, nil
}
