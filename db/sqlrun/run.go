// Package sqlrun runs sqlb statements on database/sql and scans their rows into structs.
package sqlrun

import (
	"context"
	"database/sql"
	"iter"
	"reflect"

	"github.com/navidrome/navidrome/db/sqlb"
)

// Runner runs SQL text. *sql.DB, *sql.Tx and *sql.Conn satisfy it.
type Runner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Exec renders q and runs it on db.
func Exec(ctx context.Context, db Runner, q sqlb.Sqlizer) (sql.Result, error) {
	query, args, err := q.ToSQL()
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, string(query), args...)
}

// Query renders q and runs it on db. The caller must close the rows.
func Query(ctx context.Context, db Runner, q sqlb.Sqlizer) (*sql.Rows, error) {
	query, args, err := q.ToSQL()
	if err != nil {
		return nil, err
	}
	return db.QueryContext(ctx, string(query), args...)
}

// NullStringMap holds a row's values by column name, for queries whose columns are only known at run time.
type NullStringMap map[string]sql.NullString

// One returns the first row of q as a T, a struct scanned as by Iter. It returns sql.ErrNoRows
// when q returns no rows.
func One[T any](ctx context.Context, db Runner, q sqlb.Sqlizer) (T, error) {
	var zero T
	rows, err := Query(ctx, db, q)
	if err != nil {
		return zero, err
	}
	for row, err := range Iter[T](rows) {
		return row, err
	}
	return zero, sql.ErrNoRows
}

// Map returns the first row of q by column name. It returns sql.ErrNoRows when q returns no rows.
func Map(ctx context.Context, db Runner, q sqlb.Sqlizer) (NullStringMap, error) {
	rows, err := Query(ctx, db, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, sql.ErrNoRows
	}
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]sql.NullString, len(cols))
	refs := make([]any, len(cols))
	for i := range values {
		refs[i] = &values[i]
	}
	if err := rows.Scan(refs...); err != nil {
		return nil, err
	}
	m := make(NullStringMap, len(cols))
	for i, c := range cols {
		m[c] = values[i]
	}
	return m, rows.Close()
}

// All returns every row of q, each scanned as by Iter. With no rows it returns an empty, non-nil slice.
func All[S ~[]E, E any](ctx context.Context, db Runner, q sqlb.Sqlizer) (S, error) {
	rows, err := Query(ctx, db, q)
	if err != nil {
		return nil, err
	}
	all := S{}
	for row, err := range Iter[E](rows) {
		if err != nil {
			return nil, err
		}
		all = append(all, row)
	}
	return all, nil
}

// Column returns the first column of each row of q. With no rows it returns an empty, non-nil slice.
func Column[S ~[]E, E any](ctx context.Context, db Runner, q sqlb.Sqlizer) (S, error) {
	rows, err := Query(ctx, db, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	refs := make([]any, len(cols))
	for i := 1; i < len(refs); i++ {
		refs[i] = new(sql.NullString)
	}
	all := S{}
	for rows.Next() {
		var v E
		refs[0] = &v
		if err := rows.Scan(refs...); err != nil {
			return nil, err
		}
		all = append(all, v)
	}
	return all, rows.Err()
}

// Iter yields each row as a T and closes rows when done. T is a struct whose fields match columns by
// `db` tag name or ColumnName, through embedded structs; columns with no field are dropped. After the
// scan, Iter calls the row's PostScan.
func Iter[T any](rows *sql.Rows) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			var zero T
			yield(zero, err)
			return
		}
		si := structFields(reflect.TypeFor[T]())
		if si.err != nil {
			var zero T
			yield(zero, si.err)
			return
		}
		fields := si.byColumns(cols)
		for rows.Next() {
			var row T
			err := scanInto(rows, reflect.ValueOf(&row), fields)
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
