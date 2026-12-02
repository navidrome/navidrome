package sqlb

import (
	"reflect"
	"strings"
	"time"
)

// postValuer is implemented by row structs that add or replace columns after their fields are mapped for a write.
type postValuer interface {
	PostValues(values map[SQL]any) error
}

// columnValues maps rec to the column values to write, then calls its PostValues. Fields tagged readonly
// are left out, and so are omitempty fields holding a zero value.
func columnValues[T any](rec *T) (map[SQL]any, *structInfo, error) {
	v := reflect.ValueOf(rec).Elem()
	si := structInfoFor(v.Type())
	if si.err != nil {
		return nil, si, si.err
	}
	values := make(map[SQL]any, len(si.writes))
	for _, fi := range si.writes {
		f, err := v.FieldByIndexErr(fi.path)
		if err != nil || fi.omitempty && f.IsZero() {
			continue
		}
		val := f.Interface()
		if t, ok := val.(*time.Time); ok && t != nil {
			val = *t
		}
		if val, err = valuerValue(val); err != nil {
			return nil, si, err
		}
		values[fi.column] = val
	}
	if pv, ok := any(rec).(postValuer); ok {
		if err := pv.PostValues(values); err != nil {
			return nil, si, err
		}
	}
	return values, si, nil
}

// updateValues keeps the values an UPDATE may write: all but the noupdate columns, and only those named
// in cols when it is not empty. Names it cannot resolve are skipped, as REST updates pass client keys.
func (si *structInfo) updateValues(values map[SQL]any, cols []string) map[SQL]any {
	if len(cols) == 0 {
		for col := range si.noUpdate {
			delete(values, col)
		}
		return values
	}
	out := make(map[SQL]any, len(cols))
	for _, name := range cols {
		col := si.resolve(name, values)
		if v, written := values[col]; written && !si.noUpdate[col] {
			out[col] = v
		}
	}
	return out
}

// resolve finds the written column for name, a column or a Go field name in any case, or "" if none.
func (si *structInfo) resolve(name string, values map[SQL]any) SQL {
	if fi, ok := si.writes[name]; ok {
		return fi.column
	}
	if col, err := Ident(name); err == nil {
		if _, ok := values[col]; ok {
			return col
		}
	}
	if fi, ok := si.byName[strings.ToLower(name)]; ok {
		return fi.column
	}
	return ""
}

// ColumnsOf returns the columns of T that are both read and written.
func ColumnsOf[T any]() []SQL {
	si := structInfoFor(reflect.TypeFor[T]())
	cols := make([]SQL, 0, len(si.writes))
	for _, fi := range si.writes {
		if !fi.writeonly {
			cols = append(cols, fi.column)
		}
	}
	return cols
}
