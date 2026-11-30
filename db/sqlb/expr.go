package sqlb

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"slices"
	"strings"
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

func (eq Eq) ToSQL() (SQL, []any, error)     { return equality(eq, false) }
func (neq NotEq) ToSQL() (SQL, []any, error) { return equality(neq, true) }
func (lk Like) ToSQL() (SQL, []any, error)   { return comparison(lk, "LIKE", "like") }
func (nl NotLike) ToSQL() (SQL, []any, error) {
	return comparison(nl, "NOT LIKE", "like")
}
func (lt Lt) ToSQL() (SQL, []any, error) { return comparison(lt, "<", "less than or greater than") }
func (le LtOrEq) ToSQL() (SQL, []any, error) {
	return comparison(le, "<=", "less than or greater than")
}
func (gt Gt) ToSQL() (SQL, []any, error) { return comparison(gt, ">", "less than or greater than") }
func (ge GtOrEq) ToSQL() (SQL, []any, error) {
	return comparison(ge, ">=", "less than or greater than")
}
func (a And) ToSQL() (SQL, []any, error) { return conjunction(a, " AND ", sqlTrue) }
func (o Or) ToSQL() (SQL, []any, error)  { return conjunction(o, " OR ", sqlFalse) }

func equality(m map[SQL]any, negate bool) (SQL, []any, error) {
	if len(m) == 0 {
		return sqlTrue, nil, nil
	}
	eqOp, inOp, nullOp, emptyIn := "=", "IN", "IS", sqlFalse
	if negate {
		eqOp, inOp, nullOp, emptyIn = "<>", "NOT IN", "IS NOT", sqlTrue
	}
	var parts []string
	var args []any
	for _, key := range sortedKeys(m) {
		val, err := resolveValue(m[key])
		if err != nil {
			return "", nil, err
		}
		switch {
		case val == nil:
			parts = append(parts, fmt.Sprintf("%s %s NULL", key, nullOp))
		case isList(val):
			list := reflect.ValueOf(val)
			if list.Len() == 0 {
				parts = append(parts, string(emptyIn))
				if args == nil {
					args = []any{}
				}
				continue
			}
			for i := range list.Len() {
				args = append(args, list.Index(i).Interface())
			}
			parts = append(parts, fmt.Sprintf("%s %s (%s)", key, inOp, Placeholders(list.Len())))
		default:
			parts = append(parts, fmt.Sprintf("%s %s ?", key, eqOp))
			args = append(args, val)
		}
	}
	return SQL(strings.Join(parts, " AND ")), args, nil
}

func comparison(m map[SQL]any, op, kind string) (SQL, []any, error) {
	var parts []string
	var args []any
	for _, key := range sortedKeys(m) {
		val := m[key]
		if v, ok := val.(driver.Valuer); ok {
			var err error
			if val, err = v.Value(); err != nil {
				return "", nil, err
			}
		}
		if val == nil {
			return "", nil, fmt.Errorf("cannot use null with %s operators", kind)
		}
		if isList(val) {
			return "", nil, fmt.Errorf("cannot use array or slice with %s operators", kind)
		}
		parts = append(parts, fmt.Sprintf("%s %s ?", key, op))
		args = append(args, val)
	}
	return SQL(strings.Join(parts, " AND ")), args, nil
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

// resolveValue unwraps driver.Valuer values and pointers, so a nil pointer matches NULL.
func resolveValue(val any) (any, error) {
	if v, ok := val.(driver.Valuer); ok {
		var err error
		if val, err = v.Value(); err != nil {
			return nil, err
		}
	}
	if r := reflect.ValueOf(val); r.Kind() == reflect.Pointer {
		if r.IsNil() {
			return nil, nil
		}
		return r.Elem().Interface(), nil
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

func sortedKeys(m map[SQL]any) []SQL {
	keys := make([]SQL, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
