package a

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Masterminds/squirrel"
)

const kind = "media_file"

type existsCond struct{ sub string }

func (e existsCond) ToSql() (string, []any, error) { return e.sub, nil, nil }

func exists(sub string) existsCond { return existsCond{sub: sub} }

type tagCond struct{ tag string }

func (c tagCond) ToSql() (string, []any, error) {
	return fmt.Sprintf("json_tree(t, '$.%s')", c.tag), nil, nil // want `c.tag is spliced`
}

func reported(db *sql.DB, id, id2, role, key string, n int) {
	_ = squirrel.Expr("user_id = '" + id + "'")                     // want `id is spliced inside a quoted SQL literal`
	_ = squirrel.Select("a").LeftJoin("t on (t.u = '" + id + "')")  // want `id is spliced`
	_ = squirrel.Expr("a = '" + id + "' AND b = '" + id2 + "'")     // want `id is spliced` `id2 is spliced`
	_ = squirrel.Expr("JSON_EXTRACT(s, '$." + role + ".m')")        // want `role is spliced`
	_ = squirrel.Expr(("a = '" + id) + "'")                         // want `id is spliced`
	_ = squirrel.Expr("f(" + strings.ToUpper("a = '"+id+"'") + ")") // want `id is spliced`
	_ = squirrel.Expr("x = '" + fmt.Sprint(n) + "'")                // want `fmt.Sprint\(n\) is spliced`
	_ = squirrel.Expr(fmt.Sprintf("x = '%d' AND y = %d", n, n))     // want `n is spliced`
	_ = squirrel.Expr(fmt.Sprintf("%*s = '%s'", n, role, key))      // want `key is spliced`
	_ = exists(fmt.Sprintf(`json_tree(tags, "$.%s")`, key))         // want `key is spliced`
	_ = exists(`json_tree(tags, "$.` + role + `")`)                 // want `role is spliced`
	_, _ = db.Exec("DELETE FROM t WHERE id = '" + id + "'")         // want `id is spliced`
	_, _ = db.Exec(fmt.Sprintf("DELETE FROM main.\"%s\"", role))    // want `role is spliced`

	q := "x = '" + id + "'" // want `id is spliced`
	_ = squirrel.Expr(q)

	cond := fmt.Sprintf("x = '%s'", key) // want `key is spliced`
	cond = "not " + cond
	_ = squirrel.Expr(cond)
}

func notReported(db *sql.DB, id, role, col, table string, paths []string) error {
	_ = fmt.Sprintf("'%s'", strings.Join(paths, "|"))
	fmt.Println("user '" + id + "'")
	m := map[string]string{}
	m["size"] = "sum(stats->>'" + role + "')"
	local := "x = '" + id + "'"
	fmt.Println(local)

	_ = squirrel.Expr("t." + col + " = 'x'")
	_ = squirrel.Expr("x = 'it''s' AND " + col)
	_ = squirrel.Expr("x = '" + kind + "'")
	_ = squirrel.Expr("x = 'say \"hi\"' AND " + col)
	_ = squirrel.Expr(fmt.Sprintf("%s LIKE '%%'", col))
	_ = squirrel.Expr(fmt.Sprintf("x = '%s'", kind))
	_ = squirrel.Expr("a = ?", id)
	_, _ = db.Exec(`ANALYZE "` + strings.ReplaceAll(table, `"`, `""`) + `"`)
	return errors.New("schema '" + id + "' not registered")
}
