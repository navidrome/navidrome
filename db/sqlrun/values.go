package sqlrun

import (
	"database/sql/driver"
	"errors"
	"reflect"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
)

// PostValuer is implemented by row structs that add or replace columns after Values maps their fields.
type PostValuer interface {
	PostValues(values map[sqlb.SQL]any) error
}

// Values maps rec, a struct or a pointer to one, to the column values to write, then calls its
// PostValues. Fields tagged readonly are left out, and so are omitempty fields holding a zero value.
func Values(rec any) (map[sqlb.SQL]any, error) {
	v := reflect.Indirect(reflect.ValueOf(rec))
	if v.Kind() != reflect.Struct {
		return nil, errors.New("sqlrun.Values: rec must be a struct or a pointer to one")
	}
	si := structFields(v.Type())
	if si.err != nil {
		return nil, si.err
	}
	values := make(map[sqlb.SQL]any, len(si.writes))
	for _, fi := range si.writes {
		f, err := v.FieldByIndexErr(fi.path)
		if err != nil || fi.omitempty && f.IsZero() {
			continue
		}
		val := f.Interface()
		switch t := val.(type) {
		case *time.Time:
			if t != nil {
				val = *t
			}
		case driver.Valuer:
			var err error
			if val, err = t.Value(); err != nil {
				return nil, err
			}
		}
		values[fi.column] = val
	}
	if pv, ok := rec.(PostValuer); ok {
		if err := pv.PostValues(values); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// Columns returns the columns of rec's type, a struct or a pointer to one, that are both read and written.
func Columns(rec any) []sqlb.SQL {
	si := structFields(reflect.Indirect(reflect.ValueOf(rec)).Type())
	cols := make([]sqlb.SQL, 0, len(si.writes))
	for _, fi := range si.writes {
		if !fi.writeonly {
			cols = append(cols, fi.column)
		}
	}
	return cols
}
