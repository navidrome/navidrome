package sqlb

import (
	"fmt"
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

// ColumnValues maps rec to the column values to write, like Insert's Model.
func ColumnValues[T any](rec *T) (map[SQL]any, error) {
	values, _, err := columnValues(rec)
	return values, err
}

// updateValues keeps the values an UPDATE may write: all but the noupdate columns, and only those named
// in cols when it is not empty.
func (si *structInfo) updateValues(values map[SQL]any, cols []string) (map[SQL]any, error) {
	if len(cols) == 0 {
		for col := range si.noUpdate {
			delete(values, col)
		}
		return values, nil
	}
	out := make(map[SQL]any, len(cols))
	for _, name := range cols {
		col, ok := si.resolve(name, values)
		if !ok {
			return nil, fmt.Errorf("sqlb: %q is not a column or field of %s", name, si.typ)
		}
		if v, written := values[col]; written && !si.noUpdate[col] {
			out[col] = v
		}
	}
	return out, nil
}

// resolve finds the column for name, a column or a Go field name in any case. A readonly field resolves
// to "", as it is a known name with nothing to write.
func (si *structInfo) resolve(name string, values map[SQL]any) (SQL, bool) {
	if fi, ok := si.writes[name]; ok {
		return fi.column, true
	}
	if col, err := Ident(name); err == nil {
		if _, ok := values[col]; ok {
			return col, true
		}
	}
	if fi, ok := si.byName[strings.ToLower(name)]; ok {
		return fi.column, true
	}
	_, ok := si.byColumn[name]
	return "", ok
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
