// Package sqlb builds SQLite statements whose SQL text can only come from the program itself.
//
// SQL text has its own type, SQL. A string constant converts to it implicitly, but a string
// variable does not, so runtime values reach a statement only as bound arguments. Runtime names
// become SQL only through Ident and JSONPath, which reject anything that could end the literal.
package sqlb

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SQL is SQL text written in the program. Outside tests, never convert a runtime string to it:
// the sqltext linter rejects SQL(x) unless x is a constant.
type SQL string

func (s SQL) String() string { return string(s) }

// Sqlizer is anything that renders to SQL text plus its bound arguments.
type Sqlizer interface {
	ToSQL() (SQL, []any, error)
}

// Join concatenates parts with sep between them.
func Join(parts []SQL, sep SQL) SQL {
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteString(string(sep))
		}
		b.WriteString(string(p))
	}
	return SQL(b.String())
}

// Placeholders returns n comma-separated "?" placeholders.
func Placeholders(n int) SQL {
	if n <= 0 {
		return ""
	}
	return SQL(strings.Repeat(",?", n)[1:])
}

// Split cuts s at each sep that is not inside parentheses, trims the pieces and drops empty ones.
func Split(s SQL, sep rune) []SQL {
	var parts []SQL
	depth, start := 0, 0
	flush := func(end int) {
		if p := strings.TrimSpace(string(s[start:end])); p != "" {
			parts = append(parts, SQL(p))
		}
	}
	for i, c := range string(s) {
		switch {
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case c == sep && depth == 0:
			flush(i)
			start = i + utf8.RuneLen(c)
		}
	}
	flush(len(s))
	return parts
}

// NumberPlaceholders replaces each "?" in s with format, whose one %d is the placeholder's index.
func NumberPlaceholders(s SQL, format SQL) SQL {
	var b strings.Builder
	n := 0
	for _, c := range string(s) {
		if c != '?' {
			b.WriteRune(c)
			continue
		}
		fmt.Fprintf(&b, string(format), n)
		n++
	}
	return SQL(b.String())
}

// List renders vals as bound "?,?,?" arguments, to go inside "IN (?)".
func List[T any](vals []T) Sqlizer {
	args := make([]any, len(vals))
	for i, v := range vals {
		args[i] = v
	}
	return expr{sql: Placeholders(len(vals)), args: args}
}

// ReplaceAll is strings.ReplaceAll for SQL: the result holds only text from s and repl.
func ReplaceAll(s, old, repl SQL) SQL {
	return SQL(strings.ReplaceAll(string(s), string(old), string(repl)))
}

// ToLower returns s with all letters in lower case.
func ToLower(s SQL) SQL {
	return SQL(strings.ToLower(string(s)))
}

// ReplaceAllRegexp is regexp.ReplaceAllString for SQL: the result holds only text from s and repl.
func ReplaceAllRegexp(re *regexp.Regexp, s SQL, repl SQL) SQL {
	return SQL(re.ReplaceAllString(string(s), string(repl)))
}

// Int renders n as a number literal, for statements such as PRAGMA that cannot bind arguments.
func Int(n int) SQL {
	return SQL(strconv.Itoa(n))
}

// Float renders f as a number literal with prec decimals.
func Float(f float64, prec int) SQL {
	return SQL(strconv.FormatFloat(f, 'f', prec, 64))
}

var (
	jsonKeyRE   = regexp.MustCompile(`^[^'"\\.\[\]\x00-\x1f]+$`)
	jsonIndexRE = regexp.MustCompile(`^\[[0-9]+\]$`)
)

// JSONPath renders the SQLite JSON path literal for keys, such as '$.genre' or '$.artist[0].m'.
// A key is an array index like "[0]", or else a name from config, such as "custom-tag", without
// quotes, backslashes, path syntax (".", "[", "]") or control characters.
func JSONPath(keys ...string) (SQL, error) {
	var path strings.Builder
	path.WriteString("'$")
	for _, k := range keys {
		switch {
		case jsonIndexRE.MatchString(k):
			path.WriteString(k)
		case jsonKeyRE.MatchString(k):
			path.WriteString("." + k)
		default:
			return "", fmt.Errorf("sqlb: %q is not a valid JSON path key", k)
		}
	}
	path.WriteString("'")
	return SQL(path.String()), nil
}

// Ident accepts a name known only at runtime, such as a struct tag, as an optionally qualified
// identifier ("id", "album.id", "album.*"). Anything else is an error.
func Ident(name string) (SQL, error) {
	table, column, qualified := strings.Cut(name, ".")
	if !isIdent(table) || qualified && column != "*" && !isIdent(column) {
		return "", fmt.Errorf("sqlb: %q is not a valid SQL identifier", name)
	}
	return SQL(name), nil
}

func isIdent(s string) bool {
	for i := range len(s) {
		switch c := s[i]; {
		case c == '_', 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case '0' <= c && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return s != ""
}

type expr struct {
	sql  SQL
	args []any
}

// Expr is a SQL fragment with its arguments. A Sqlizer argument is rendered in place of its "?".
func Expr(sql SQL, args ...any) Sqlizer {
	return expr{sql: sql, args: args}
}

func (e expr) ToSQL() (SQL, []any, error) {
	if !hasSqlizer(e.args) {
		return e.sql, e.args, nil
	}
	var buf strings.Builder
	var args []any
	sp, ap := string(e.sql), e.args
	for len(ap) > 0 && len(sp) > 0 {
		i := strings.IndexByte(sp, '?')
		if i < 0 {
			break
		}
		if len(sp) > i+1 && sp[i+1] == '?' {
			buf.WriteString(sp[:i+2])
			sp = sp[i+2:]
			continue
		}
		if s, ok := ap[0].(Sqlizer); ok {
			isql, iargs, err := s.ToSQL()
			if err != nil {
				return "", nil, err
			}
			buf.WriteString(sp[:i])
			buf.WriteString(string(isql))
			args = append(args, iargs...)
		} else {
			buf.WriteString(sp[:i+1])
			args = append(args, ap[0])
		}
		ap, sp = ap[1:], sp[i+1:]
	}
	buf.WriteString(sp)
	return SQL(buf.String()), append(args, ap...), nil
}

func hasSqlizer(args []any) bool {
	for _, a := range args {
		if _, ok := a.(Sqlizer); ok {
			return true
		}
	}
	return false
}

// appendParts writes the non-empty parts to buf, separated by sep, and collects their arguments.
func appendParts(buf *strings.Builder, parts []Sqlizer, sep string, args []any) ([]any, error) {
	wrote := false
	for _, p := range parts {
		psql, pargs, err := p.ToSQL()
		if err != nil {
			return nil, err
		}
		if psql == "" {
			continue
		}
		if wrote {
			buf.WriteString(sep)
		}
		buf.WriteString(string(psql))
		args = append(args, pargs...)
		wrote = true
	}
	return args, nil
}

func appendClause(buf *strings.Builder, keyword string, parts []Sqlizer, sep string, args []any) ([]any, error) {
	if len(parts) == 0 {
		return args, nil
	}
	buf.WriteString(keyword)
	return appendParts(buf, parts, sep, args)
}

func writeLimitOffset(buf *strings.Builder, limit, offset *uint64) {
	if limit != nil {
		buf.WriteString(" LIMIT " + strconv.FormatUint(*limit, 10))
	}
	if offset != nil {
		buf.WriteString(" OFFSET " + strconv.FormatUint(*offset, 10))
	}
}

// with returns s plus v in a fresh backing array, so builders that share a prefix never
// overwrite each other's elements.
func with[T any](s []T, v ...T) []T {
	out := make([]T, 0, len(s)+len(v))
	return append(append(out, s...), v...)
}

func exprs(sqls []SQL) []Sqlizer {
	out := make([]Sqlizer, len(sqls))
	for i, s := range sqls {
		out[i] = Expr(s)
	}
	return out
}
