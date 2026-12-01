package sqlrun

import (
	"database/sql"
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

func scanInto[T any](rows *sql.Rows, row *T, fields []*fieldInfo) error {
	elem := reflect.ValueOf(row).Elem()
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
	if ps, ok := any(row).(PostScanner); ok {
		return ps.PostScan()
	}
	return nil
}

var fieldWordRE = regexp.MustCompile(`([^A-Z_])([A-Z])`)

// columnName is the column for a field with no `db` tag: "MyID" maps to "my_id", but "RGAlbumGain"
// to "rgalbum_gain", as only a capital after a non-capital starts a word.
func columnName(field string) string {
	return strings.ToLower(fieldWordRE.ReplaceAllString(field, "${1}_$2"))
}

type fieldInfo struct {
	path      []int
	column    sqlb.SQL
	omitempty bool
	writeonly bool
	noupdate  bool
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

type structInfo struct {
	byColumn map[string]*fieldInfo // fields read from each column
	writes   map[string]*fieldInfo // fields written to each column
	noUpdate []sqlb.SQL            // written columns tagged noupdate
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

func structInfoFor(t reflect.Type) *structInfo {
	if si, ok := structInfos.Load(t); ok {
		return si.(*structInfo)
	}
	si := &structInfo{byColumn: map[string]*fieldInfo{}, writes: map[string]*fieldInfo{}}
	if t.Kind() == reflect.Struct {
		si.build(t, map[string]*fieldInfo{}, nil, false)
		for _, fi := range si.writes {
			if fi.noupdate {
				si.noUpdate = append(si.noUpdate, fi.column)
			}
		}
	} else {
		si.err = fmt.Errorf("sqlrun: %s is not a struct", t)
	}
	actual, _ := structInfos.LoadOrStore(t, si)
	return actual.(*structInfo)
}

// build walks t depth-first, flattening embedded structs. When an embedded struct's field shares its
// Go name with a shallower field, the shallower one wins, as with Go's own field promotion.
func (si *structInfo) build(t reflect.Type, byName map[string]*fieldInfo, path []int, readonly bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		col, opts, _ := strings.Cut(f.Tag.Get("db"), ",")
		if !f.Anonymous && !f.IsExported() || col == "-" {
			continue
		}
		options := strings.Split(opts, ",")
		fReadonly := readonly || slices.Contains(options, "readonly")
		fpath := append(slices.Clip(path), i)
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if f.Anonymous {
			if isNestedStruct(ft) {
				si.build(ft, byName, fpath, fReadonly)
			}
			continue
		}
		if col == "" {
			col = columnName(f.Name)
		}
		fi := &fieldInfo{
			path:      fpath,
			omitempty: slices.Contains(options, "omitempty"),
			writeonly: slices.Contains(options, "writeonly"),
			noupdate:  slices.Contains(options, "noupdate"),
		}
		if prev, ok := byName[f.Name]; ok && len(fpath) >= len(prev.path) {
			continue
		}
		byName[f.Name] = fi
		if !fi.writeonly {
			si.byColumn[col] = fi
		}
		if fReadonly {
			continue
		}
		column, err := sqlb.Ident(col)
		if err != nil {
			if si.err == nil {
				si.err = fmt.Errorf("sqlrun: field %s of %s: %w", f.Name, t, err)
			}
			continue
		}
		fi.column = column
		si.writes[col] = fi
	}
}

var (
	scannerType = reflect.TypeFor[sql.Scanner]()
	timeType    = reflect.TypeFor[time.Time]()
)

func isNestedStruct(t reflect.Type) bool {
	return t != timeType && t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(scannerType)
}
