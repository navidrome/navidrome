// Package sqlrun runs sqlb statements on database/sql and scans their rows into structs.
package sqlrun

import (
	"context"
	"database/sql"
	"errors"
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

// One scans the first row of q into dest, a pointer to a struct (see ScanStruct) or to a NullStringMap.
// It returns sql.ErrNoRows when q returns no rows.
func One(ctx context.Context, db Runner, q sqlb.Sqlizer, dest any) error {
	rows, err := Query(ctx, db, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if m, ok := dest.(*NullStringMap); ok {
		err = scanMap(rows, m)
	} else {
		err = ScanStruct(rows, dest)
	}
	if err != nil {
		return err
	}
	return rows.Close()
}

func scanMap(rows *sql.Rows, dest *NullStringMap) error {
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	values := make([]sql.NullString, len(cols))
	refs := make([]any, len(cols))
	for i := range values {
		refs[i] = &values[i]
	}
	if err := rows.Scan(refs...); err != nil {
		return err
	}
	*dest = make(NullStringMap, len(cols))
	for i, c := range cols {
		(*dest)[c] = values[i]
	}
	return nil
}

// All scans every row of q into dest, a pointer to a slice of structs or of struct pointers.
// With no rows, dest becomes an empty, non-nil slice.
func All(ctx context.Context, db Runner, q sqlb.Sqlizer, dest any) error {
	v := reflect.ValueOf(dest)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Slice {
		return errors.New("sqlrun.All: dest must be a pointer to a slice")
	}
	slice := v.Elem()
	et := slice.Type().Elem()
	ptrs := et.Kind() == reflect.Pointer
	if ptrs {
		et = et.Elem()
	}
	if et.Kind() != reflect.Struct {
		return errors.New("sqlrun.All: dest must be a slice of structs or struct pointers")
	}
	rows, err := Query(ctx, db, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	if slice.IsNil() {
		slice.Set(reflect.MakeSlice(slice.Type(), 0, 0))
	}
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	fields := structFields(et).byColumns(cols)
	for rows.Next() {
		ev := reflect.New(et)
		if err := scanInto(rows, ev, fields); err != nil {
			return err
		}
		if !ptrs {
			ev = ev.Elem()
		}
		slice.Set(reflect.Append(slice, ev))
	}
	return rows.Err()
}

// Column scans the first column of each row of q into dest, a pointer to a slice.
func Column(ctx context.Context, db Runner, q sqlb.Sqlizer, dest any) error {
	v := reflect.ValueOf(dest)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Slice {
		return errors.New("sqlrun.Column: dest must be a pointer to a slice")
	}
	slice := v.Elem()
	rows, err := Query(ctx, db, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	refs := make([]any, len(cols))
	for i := 1; i < len(refs); i++ {
		refs[i] = new(sql.NullString)
	}
	for rows.Next() {
		ev := reflect.New(slice.Type().Elem())
		refs[0] = ev.Interface()
		if err := rows.Scan(refs...); err != nil {
			return err
		}
		slice.Set(reflect.Append(slice, ev.Elem()))
	}
	return rows.Err()
}

// Iter yields each row as a T, a struct scanned as by ScanStruct, and closes rows when done.
func Iter[T any](rows *sql.Rows) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			var zero T
			yield(zero, err)
			return
		}
		fields := structFields(reflect.TypeFor[T]()).byColumns(cols)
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
