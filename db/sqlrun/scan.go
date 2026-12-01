package sqlrun

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
)

// PostScanner is implemented by row structs that finish decoding after their columns are scanned.
type PostScanner interface {
	PostScan() error
}

// ScanStruct scans the current row into dest, a pointer to a struct, then calls its PostScan. Columns
// match fields by `db` tag name or ColumnName, through embedded and nested structs; others are dropped.
func ScanStruct(rows *sql.Rows, dest any) error {
	v := reflect.ValueOf(dest)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return errors.New("sqlrun.ScanStruct: dest must be a pointer to a struct")
	}
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	return scanInto(rows, v, structFields(v.Elem().Type()).byColumns(cols))
}

func scanInto(rows *sql.Rows, ptr reflect.Value, fields []*fieldInfo) error {
	elem := ptr.Elem()
	refs := make([]any, len(fields))
	for i, fi := range fields {
		if fi == nil {
			refs[i] = new(sql.NullString)
		} else {
			refs[i] = fi.field(elem).Addr().Interface()
		}
	}
	if err := rows.Scan(refs...); err != nil {
		return err
	}
	if ps, ok := reflect.TypeAssert[PostScanner](ptr); ok {
		return ps.PostScan()
	}
	return nil
}

var fieldWordRE = regexp.MustCompile(`([^A-Z_])([A-Z])`)

// ColumnName is the column for a field with no `db` tag: "MyID" maps to "my_id", but "RGAlbumGain"
// to "rgalbum_gain", as only a capital after a non-capital starts a word.
func ColumnName(field string) string {
	return strings.ToLower(fieldWordRE.ReplaceAllString(field, "${1}_$2"))
}

type fieldInfo struct {
	path      []int
	column    sqlb.SQL
	omitempty bool
}

// field returns the field in v, allocating nil pointers to the structs that lead to it.
func (fi *fieldInfo) field(v reflect.Value) reflect.Value {
	last := len(fi.path) - 1
	for _, i := range fi.path[:last] {
		v = v.Field(i)
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
	}
	return v.Field(fi.path[last])
}

// value returns the field in v, or false when a nil pointer leads to it.
func (fi *fieldInfo) value(v reflect.Value) (reflect.Value, bool) {
	last := len(fi.path) - 1
	for _, i := range fi.path[:last] {
		v = v.Field(i)
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
	}
	return v.Field(fi.path[last]), true
}

type structInfo struct {
	byColumn map[string]*fieldInfo // fields read from each column
	writes   map[string]*fieldInfo // fields written to each column
	err      error
}

func (si *structInfo) byColumns(cols []string) []*fieldInfo {
	fields := make([]*fieldInfo, len(cols))
	for i, c := range cols {
		fields[i] = si.byColumn[c]
	}
	return fields
}

var structInfos sync.Map // reflect.Type -> *structInfo

func structFields(t reflect.Type) *structInfo {
	if si, ok := structInfos.Load(t); ok {
		return si.(*structInfo)
	}
	si := &structInfo{byColumn: map[string]*fieldInfo{}, writes: map[string]*fieldInfo{}}
	si.build(t, map[string]*fieldInfo{}, nil, "", "", false)
	actual, _ := structInfos.LoadOrStore(t, si)
	return actual.(*structInfo)
}

// build walks t depth-first. When an embedded struct's field shares its Go name with a shallower
// field, the shallower one wins, as with Go's own field promotion.
func (si *structInfo) build(t reflect.Type, byName map[string]*fieldInfo, path []int, namePrefix, colPrefix string, readonly bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		col, opts, _ := strings.Cut(f.Tag.Get("db"), ",")
		if !f.Anonymous && !f.IsExported() || col == "-" {
			continue
		}
		fReadonly := readonly || hasOption(opts, "readonly")
		fpath := append(slices.Clip(path), i)
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		name := f.Name
		if col == "" && !f.Anonymous {
			col = ColumnName(f.Name)
		}
		if f.Anonymous {
			name = ""
		}
		if f.Anonymous && isNestedStruct(ft) {
			si.build(ft, byName, fpath, dotted(namePrefix, name), dotted(colPrefix, col), fReadonly)
			continue
		}
		if col == "" {
			continue
		}
		column, err := sqlb.Ident(dotted(colPrefix, col))
		if err != nil {
			if !fReadonly && si.err == nil {
				si.err = fmt.Errorf("sqlrun: field %s of %s: %w", f.Name, t, err)
			}
			fReadonly = true
		}
		fi := &fieldInfo{path: fpath, column: column, omitempty: hasOption(opts, "omitempty")}
		name = dotted(namePrefix, name)
		if prev, ok := byName[name]; !ok || len(fpath) < len(prev.path) {
			byName[name] = fi
			if !hasOption(opts, "writeonly") {
				si.byColumn[dotted(colPrefix, col)] = fi
			}
			if !fReadonly {
				si.writes[dotted(colPrefix, col)] = fi
			}
		}
	}
}

func hasOption(opts, opt string) bool {
	for o := range strings.SplitSeq(opts, ",") {
		if o == opt {
			return true
		}
	}
	return false
}

var (
	scannerType = reflect.TypeFor[sql.Scanner]()
	timeType    = reflect.TypeFor[time.Time]()
)

func isNestedStruct(t reflect.Type) bool {
	return t != timeType && t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(scannerType)
}

func dotted(prefix, s string) string {
	switch {
	case prefix == "":
		return s
	case s == "":
		return prefix
	default:
		return prefix + "." + s
	}
}
