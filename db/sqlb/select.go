package sqlb

import (
	"errors"
	"strings"
)

// SelectBuilder builds a SELECT statement. Every method returns a new builder and leaves the
// receiver unchanged, so a partial query can be shared and extended.
type SelectBuilder struct {
	columns  []Sqlizer
	from     SQL
	joins    []Sqlizer
	where    []Sqlizer
	groupBys []Sqlizer
	orderBys []Sqlizer
	limit    *uint64
	offset   *uint64
}

// Select starts a SELECT statement with the given result columns.
func Select(columns ...SQL) SelectBuilder {
	return SelectBuilder{}.Columns(columns...)
}

func (b SelectBuilder) Columns(columns ...SQL) SelectBuilder {
	b.columns = with(b.columns, exprs(columns)...)
	return b
}

// ColumnExpr adds one result column that carries its own arguments.
func (b SelectBuilder) ColumnExpr(sql SQL, args ...any) SelectBuilder {
	b.columns = with[Sqlizer](b.columns, Expr(sql, args...))
	return b
}

func (b SelectBuilder) RemoveColumns() SelectBuilder {
	b.columns = nil
	return b
}

func (b SelectBuilder) From(from SQL) SelectBuilder {
	b.from = from
	return b
}

func (b SelectBuilder) Join(join SQL, args ...any) SelectBuilder {
	return b.joinClause("JOIN "+join, args)
}

func (b SelectBuilder) LeftJoin(join SQL, args ...any) SelectBuilder {
	return b.joinClause("LEFT JOIN "+join, args)
}

func (b SelectBuilder) joinClause(join SQL, args []any) SelectBuilder {
	b.joins = with[Sqlizer](b.joins, Expr(join, args...))
	return b
}

// Where adds a condition, joined to earlier ones with AND. A nil condition is ignored.
func (b SelectBuilder) Where(cond Sqlizer) SelectBuilder {
	if cond == nil {
		return b
	}
	b.where = with(b.where, cond)
	return b
}

func (b SelectBuilder) GroupBy(groupBys ...SQL) SelectBuilder {
	b.groupBys = with(b.groupBys, exprs(groupBys)...)
	return b
}

func (b SelectBuilder) OrderBy(orderBys ...SQL) SelectBuilder {
	b.orderBys = with(b.orderBys, exprs(orderBys)...)
	return b
}

// OrderByClause adds an ORDER BY term that carries its own arguments.
func (b SelectBuilder) OrderByClause(orderBy SQL, args ...any) SelectBuilder {
	b.orderBys = with[Sqlizer](b.orderBys, Expr(orderBy, args...))
	return b
}

func (b SelectBuilder) Limit(limit uint64) SelectBuilder {
	b.limit = &limit
	return b
}

func (b SelectBuilder) RemoveLimit() SelectBuilder {
	b.limit = nil
	return b
}

func (b SelectBuilder) Offset(offset uint64) SelectBuilder {
	b.offset = &offset
	return b
}

// CurrentOffset returns the offset set with Offset, or 0.
func (b SelectBuilder) CurrentOffset() uint64 {
	if b.offset == nil {
		return 0
	}
	return *b.offset
}

func (b SelectBuilder) RemoveOffset() SelectBuilder {
	b.offset = nil
	return b
}

func (b SelectBuilder) ToSQL() (SQL, []any, error) {
	if len(b.columns) == 0 {
		return "", nil, errors.New("select statements must have at least one result column")
	}
	var buf strings.Builder
	var args []any
	var err error
	buf.WriteString("SELECT ")
	if args, err = appendParts(&buf, b.columns, ", ", args); err != nil {
		return "", nil, err
	}
	if b.from != "" {
		buf.WriteString(" FROM " + string(b.from))
	}
	if args, err = appendClause(&buf, " ", b.joins, " ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " WHERE ", b.where, " AND ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " GROUP BY ", b.groupBys, ", ", args); err != nil {
		return "", nil, err
	}
	if args, err = appendClause(&buf, " ORDER BY ", b.orderBys, ", ", args); err != nil {
		return "", nil, err
	}
	writeLimitOffset(&buf, b.limit, b.offset)
	return SQL(buf.String()), args, nil
}
