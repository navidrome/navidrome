package sqlb

import (
	"database/sql/driver"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	sqlTrue  SQL = "(1=1)"
	sqlFalse SQL = "(1=0)"
)

// Eq matches each column to its value: "col = ?", "col IS NULL" for nil, "col IN (?,?)" for a
// slice. An empty Eq renders true, and an empty slice renders false.
type Eq map[SQL]any

// NotEq is the negation of Eq: "<>", "IS NOT NULL" and "NOT IN".
type NotEq map[SQL]any

// Like matches each column with LIKE.
type Like map[SQL]any

// NotLike matches each column with NOT LIKE.
type NotLike map[SQL]any

// Lt matches each column with "<".
type Lt map[SQL]any

// LtOrEq matches each column with "<=".
type LtOrEq map[SQL]any

// Gt matches each column with ">".
type Gt map[SQL]any

// GtOrEq matches each column with ">=".
type GtOrEq map[SQL]any

// And joins its conditions with AND. An empty And is true.
type And []Sqlizer

// Or joins its conditions with OR. An empty Or is false.
type Or []Sqlizer

func (eq Eq) ToSQL() (SQL, []any, error)      { return equality(eq, false) }
func (neq NotEq) ToSQL() (SQL, []any, error)  { return equality(neq, true) }
func (lk Like) ToSQL() (SQL, []any, error)    { return comparison(lk, "LIKE") }
func (nl NotLike) ToSQL() (SQL, []any, error) { return comparison(nl, "NOT LIKE") }
func (lt Lt) ToSQL() (SQL, []any, error)      { return comparison(lt, "<") }
func (le LtOrEq) ToSQL() (SQL, []any, error)  { return comparison(le, "<=") }
func (gt Gt) ToSQL() (SQL, []any, error)      { return comparison(gt, ">") }
func (ge GtOrEq) ToSQL() (SQL, []any, error)  { return comparison(ge, ">=") }
func (a And) ToSQL() (SQL, []any, error)      { return conjunction(a, " AND ", sqlTrue) }
func (o Or) ToSQL() (SQL, []any, error)       { return conjunction(o, " OR ", sqlFalse) }

func equality(m map[SQL]any, negate bool) (SQL, []any, error) {
	if len(m) == 0 {
		return sqlTrue, nil, nil
	}
	var eqOp, inOp, nullOp, emptyIn SQL = "=", "IN", "IS", sqlFalse
	if negate {
		eqOp, inOp, nullOp, emptyIn = "<>", "NOT IN", "IS NOT", sqlTrue
	}
	var parts []SQL
	var args []any
	for _, key := range slices.Sorted(maps.Keys(m)) {
		val, err := resolveValue(m[key])
		if err != nil {
			return "", nil, err
		}
		switch {
		case val == nil:
			parts = append(parts, key+" "+nullOp+" NULL")
		case isList(val):
			list := reflect.ValueOf(val)
			if list.Len() == 0 {
				parts = append(parts, emptyIn)
				if args == nil {
					args = []any{}
				}
				continue
			}
			for i := range list.Len() {
				args = append(args, list.Index(i).Interface())
			}
			parts = append(parts, key+" "+inOp+" ("+Placeholders(list.Len())+")")
		default:
			parts = append(parts, key+" "+eqOp+" ?")
			args = append(args, val)
		}
	}
	return Join(parts, " AND "), args, nil
}

func comparison(m map[SQL]any, op SQL) (SQL, []any, error) {
	var parts []SQL
	var args []any
	for _, key := range slices.Sorted(maps.Keys(m)) {
		val, err := valuerValue(m[key])
		if err != nil {
			return "", nil, err
		}
		if val == nil {
			return "", nil, fmt.Errorf("cannot use null with %s", op)
		}
		if isList(val) {
			return "", nil, fmt.Errorf("cannot use array or slice with %s", op)
		}
		if cond, ok := zeroTimeComparison(key, op, val); ok {
			parts = append(parts, cond)
			continue
		}
		parts = append(parts, key+" "+op+" ?")
		args = append(args, val)
	}
	return Join(parts, " AND "), args, nil
}

// zeroTimeConditions answer a comparison with the zero time, stored as NULL, as if empty values held it.
var zeroTimeConditions = map[SQL]func(key SQL) SQL{
	"<=": func(key SQL) SQL { return key + " IS NULL" },
	">":  func(key SQL) SQL { return key + " IS NOT NULL" },
	">=": func(SQL) SQL { return sqlTrue },
}

func zeroTimeComparison(key, op SQL, val any) (SQL, bool) {
	if t, ok := val.(*time.Time); ok && t != nil {
		val = *t
	}
	cond, ok := zeroTimeConditions[op]
	if t, isTime := val.(time.Time); !ok || !isTime || !t.IsZero() {
		return "", false
	}
	return cond(key), true
}

func conjunction(conds []Sqlizer, sep string, empty SQL) (SQL, []any, error) {
	if len(conds) == 0 {
		return empty, []any{}, nil
	}
	var parts []string
	var args []any
	for _, c := range conds {
		csql, cargs, err := c.ToSQL()
		if err != nil {
			return "", nil, err
		}
		if csql != "" {
			parts = append(parts, string(csql))
			args = append(args, cargs...)
		}
	}
	if len(parts) == 0 {
		return "", args, nil
	}
	return SQL("(" + strings.Join(parts, sep) + ")"), args, nil
}

// resolveValue unwraps driver.Valuer values and pointers, so a nil pointer matches NULL, as does the zero
// time, which is stored as NULL.
func resolveValue(val any) (any, error) {
	val, err := valuerValue(val)
	if err != nil {
		return nil, err
	}
	if r := reflect.ValueOf(val); r.Kind() == reflect.Pointer {
		if r.IsNil() {
			return nil, nil
		}
		val = r.Elem().Interface()
	}
	if t, ok := val.(time.Time); ok && t.IsZero() {
		return nil, nil
	}
	return val, nil
}

func valuerValue(val any) (any, error) {
	if v, ok := val.(driver.Valuer); ok {
		return v.Value()
	}
	return val, nil
}

func isList(val any) bool {
	if driver.IsValue(val) {
		return false
	}
	k := reflect.ValueOf(val).Kind()
	return k == reflect.Array || k == reflect.Slice
}
