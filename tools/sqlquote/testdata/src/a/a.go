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

type userCond struct{ id string }

func (c userCond) ToSql() (string, []any, error) {
	return fmt.Sprintf("user_id = '%s'", c.id), nil, nil // want `c.id is spliced`
}

func reported(db *sql.DB, id, id2, key string, n int) {
	_ = squirrel.Expr("user_id = '" + id + "'")                     // want `id is spliced inside a quoted SQL literal`
	_ = squirrel.Select("a").LeftJoin("t on (t.u = '" + id + "')")  // want `id is spliced`
	_ = squirrel.Select("'" + id + "' as playlist_id")              // want `id is spliced`
	_ = squirrel.Expr("a = '" + id + "' AND b = '" + id2 + "'")     // want `id is spliced` `id2 is spliced`
	_ = squirrel.Expr(("a = '" + id) + "'")                         // want `id is spliced`
	_ = squirrel.Expr("f(" + strings.ToUpper("a = '"+id+"'") + ")") // want `id is spliced`
	_ = squirrel.Expr("x = '" + fmt.Sprint(n) + "'")                // want `fmt.Sprint\(n\) is spliced`
	_ = squirrel.Expr(fmt.Sprintf("x = '%d' AND y = %d", n, n))     // want `n is spliced`
	_ = squirrel.Expr(fmt.Sprintf("%*s = '%s'", n, id, key))        // want `key is spliced`
	_ = exists(fmt.Sprintf("x = '%s'", key))                        // want `key is spliced`
	_, _ = db.Exec("DELETE FROM t WHERE id = '" + id + "'")         // want `id is spliced`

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

	_ = squirrel.Expr("JSON_EXTRACT(s, '$." + role + ".m')")
	_ = squirrel.Expr(fmt.Sprintf("json_tree(t, '$.%s')", role))
	_ = exists(`json_tree(tags, "$.` + role + `")`)
	_, _ = db.Exec(`ANALYZE "` + table + `"`)
	_ = squirrel.Expr("t." + col + " = 'x'")
	_ = squirrel.Expr("x = 'it''s' AND " + col)
	_ = squirrel.Expr("x = '' AND " + col)
	_ = squirrel.Expr("x = '" + kind + "'")
	_ = squirrel.Expr(fmt.Sprintf("%s LIKE '%%'", col))
	_ = squirrel.Expr(fmt.Sprintf("x = '%s'", kind))
	_ = squirrel.Expr("x = '" + strings.ReplaceAll(id, "'", "''") + "'")
	_ = squirrel.Expr("a = ?", id)
	return errors.New("schema '" + id + "' not registered")
}
