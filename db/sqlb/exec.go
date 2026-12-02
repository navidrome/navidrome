package sqlb

import (
	"cmp"
	"context"
	"database/sql"
	"iter"
	"reflect"
	"time"
)

// Runner runs SQL text. *sql.DB, *sql.Tx and *sql.Conn satisfy it.
type Runner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// ExecWith renders q, runs it on db and logs it.
func ExecWith(ctx context.Context, db Runner, q Sqlizer) (sql.Result, error) {
	start := time.Now()
	text, args, err := q.ToSQL()
	var res sql.Result
	var n int64
	if err == nil {
		if res, err = db.ExecContext(ctx, string(text), args...); err == nil {
			n, _ = res.RowsAffected()
		}
	}
	logSQL(ctx, text, args, err, n, start)
	return res, err
}

// queryWith renders q, runs it on db and logs it. The caller must close the rows.
func queryWith(ctx context.Context, db Runner, q Sqlizer) (*sql.Rows, error) {
	return query(ctx, db, q, func(rows *sql.Rows) (*sql.Rows, int64, error) { return rows, -1, nil })
}

// query renders q, runs it on db, hands the rows to read and logs the statement with the row count
// read reports. read closes the rows unless it returns them.
func query[T any](ctx context.Context, db Runner, q Sqlizer, read func(*sql.Rows) (T, int64, error)) (T, error) {
	start := time.Now()
	text, args, err := q.ToSQL()
	if err != nil {
		logSQL(ctx, text, args, err, 0, start)
		var zero T
		return zero, err
	}
	res, n, err := readQuery(ctx, db, text, args, read)
	logSQL(ctx, text, args, err, n, start)
	return res, err
}

func readQuery[T any](ctx context.Context, db Runner, text SQL, args []any, read func(*sql.Rows) (T, int64, error)) (T, int64, error) {
	rows, err := db.QueryContext(ctx, string(text), args...)
	if err != nil {
		var zero T
		return zero, 0, err
	}
	res, n, err := read(rows)
	if err == nil {
		// A reader that stops after the first row can miss an error, like a canceled context.
		err = rows.Err()
	}
	return res, n, err
}

// NullStringMap holds a row's values by column name, for queries whose columns are only known at run time.
type NullStringMap map[string]sql.NullString

// OneWith returns the first row of q as a T, a struct scanned as by iterRows. It returns sql.ErrNoRows
// when q returns no rows.
func OneWith[T any](ctx context.Context, db Runner, q Sqlizer) (T, error) {
	return query(ctx, db, q, func(rows *sql.Rows) (T, int64, error) {
		for row, err := range iterRows[T](rows) {
			return row, 1, err
		}
		var zero T
		return zero, 0, sql.ErrNoRows
	})
}

// OneMapWith returns the first row of q by column name. It returns sql.ErrNoRows when q returns no rows.
func OneMapWith(ctx context.Context, db Runner, q Sqlizer) (NullStringMap, error) {
	return query(ctx, db, q, func(rows *sql.Rows) (NullStringMap, int64, error) {
		defer rows.Close()
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return nil, 0, err
			}
			return nil, 0, sql.ErrNoRows
		}
		cols, err := rows.Columns()
		if err != nil {
			return nil, 0, err
		}
		values := make([]sql.NullString, len(cols))
		refs := make([]any, len(cols))
		for i := range values {
			refs[i] = &values[i]
		}
		if err := rows.Scan(refs...); err != nil {
			return nil, 0, err
		}
		m := make(NullStringMap, len(cols))
		for i, c := range cols {
			m[c] = values[i]
		}
		return m, 1, rows.Close()
	})
}

// ValueWith returns the first column of the first row of q. It returns sql.ErrNoRows when q returns no rows.
func ValueWith[T any](ctx context.Context, db Runner, q Sqlizer) (T, error) {
	return query(ctx, db, q, func(rows *sql.Rows) (T, int64, error) {
		vals, err := scanColumn[T](rows, 1)
		if err != nil || len(vals) == 0 {
			var zero T
			return zero, 0, cmp.Or(err, sql.ErrNoRows)
		}
		return vals[0], 1, nil
	})
}

// allWith returns every row of q, each scanned as by iterRows. With no rows it returns an empty, non-nil slice.
func allWith[S ~[]E, E any](ctx context.Context, db Runner, q Sqlizer) (S, error) {
	return query(ctx, db, q, func(rows *sql.Rows) (S, int64, error) {
		all := S{}
		for row, err := range iterRows[E](rows) {
			if err != nil {
				return nil, int64(len(all)), err
			}
			all = append(all, row)
		}
		return all, int64(len(all)), nil
	})
}

// columnWith returns the first column of each row of q. With no rows it returns an empty, non-nil slice.
func columnWith[E any](ctx context.Context, db Runner, q Sqlizer) ([]E, error) {
	return query(ctx, db, q, func(rows *sql.Rows) ([]E, int64, error) {
		all, err := scanColumn[E](rows, -1)
		return all, int64(len(all)), err
	})
}

// scanColumn reads the first column of up to limit rows (all of them when limit < 0), then closes rows.
func scanColumn[E any](rows *sql.Rows, limit int) ([]E, error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	refs := make([]any, len(cols))
	for i := 1; i < len(refs); i++ {
		refs[i] = new(sql.NullString)
	}
	all := []E{}
	for len(all) != limit && rows.Next() {
		var v E
		refs[0] = &v
		if err := rows.Scan(refs...); err != nil {
			return nil, err
		}
		all = append(all, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return all, rows.Close()
}

// iterRows yields each row as a T, calling its PostScan, and closes rows when done. T's fields match
// columns by `db` tag or columnName, through embedded structs; unmatched columns are dropped.
func iterRows[T any](rows *sql.Rows) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			var zero T
			yield(zero, err)
			return
		}
		si := structInfoFor(reflect.TypeFor[T]())
		if si.err != nil {
			var zero T
			yield(zero, si.err)
			return
		}
		fields := si.byColumns(cols)
		for rows.Next() {
			var row T
			err := scanInto(rows, &row, fields)
			if !yield(row, err) || err != nil {
				return
			}
		}
		if err := rows.Err(); err != nil {
			var zero T
			yield(zero, err)
		}
	}
}

// One runs b with OneWith.
func (b SelectBuilder) One[T any](ctx context.Context, db Runner) (T, error) {
	return OneWith[T](ctx, db, b)
}

// Value runs b with ValueWith.
func (b SelectBuilder) Value[T any](ctx context.Context, db Runner) (T, error) {
	return ValueWith[T](ctx, db, b)
}

// All returns every row of b, each scanned as by OneWith. With no rows it returns an empty, non-nil slice.
func (b SelectBuilder) All[S ~[]E, E any](ctx context.Context, db Runner) (S, error) {
	return allWith[S](ctx, db, b)
}

// Column returns the first column of each row of b. With no rows it returns an empty, non-nil slice.
func (b SelectBuilder) Column[E any](ctx context.Context, db Runner) ([]E, error) {
	return columnWith[E](ctx, db, b)
}

// Iter runs b and yields each row as a T, scanned as by OneWith. Ranging over the result is what closes
// the rows, so the caller must do it.
func (b SelectBuilder) Iter[T any](ctx context.Context, db Runner) (iter.Seq2[T, error], error) {
	rows, err := queryWith(ctx, db, b)
	if err != nil {
		return nil, err
	}
	return iterRows[T](rows), nil
}

// Exec runs b with ExecWith.
func (b InsertBuilder) Exec(ctx context.Context, db Runner) (sql.Result, error) {
	return ExecWith(ctx, db, b)
}

// Exec runs b with ExecWith.
func (b UpdateBuilder) Exec(ctx context.Context, db Runner) (sql.Result, error) {
	return ExecWith(ctx, db, b)
}

// Exec runs b with ExecWith.
func (b DeleteBuilder) Exec(ctx context.Context, db Runner) (sql.Result, error) {
	return ExecWith(ctx, db, b)
}

// Exec runs e with ExecWith.
func (e ExprBuilder) Exec(ctx context.Context, db Runner) (sql.Result, error) {
	return ExecWith(ctx, db, e)
}

// One runs e with OneWith.
func (e ExprBuilder) One[T any](ctx context.Context, db Runner) (T, error) {
	return OneWith[T](ctx, db, e)
}

// Value runs e with ValueWith.
func (e ExprBuilder) Value[T any](ctx context.Context, db Runner) (T, error) {
	return ValueWith[T](ctx, db, e)
}

// All returns every row of e, as SelectBuilder.All does.
func (e ExprBuilder) All[S ~[]E, E any](ctx context.Context, db Runner) (S, error) {
	return allWith[S](ctx, db, e)
}

// Column returns the first column of each row of e, as SelectBuilder.Column does.
func (e ExprBuilder) Column[E any](ctx context.Context, db Runner) ([]E, error) {
	return columnWith[E](ctx, db, e)
}
