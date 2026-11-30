package a

import (
	"fmt"
	"strings"

	"github.com/Masterminds/squirrel"
)

const kind = "media_file"

func concat(id, id2, role, col string, n int) {
	_ = squirrel.Expr("user_id = '" + id + "'")      // want `id is spliced inside a quoted SQL literal`
	_ = "a = '" + id + "' AND b = '" + id2 + "'"     // want `id is spliced` `id2 is spliced`
	_ = "JSON_EXTRACT(s, '$." + role + ".m')"        // want `role is spliced`
	_ = ("a = '" + id) + "'"                         // want `id is spliced`
	_ = "f(" + strings.ToUpper("a = '"+id+"'") + ")" // want `id is spliced`
	_ = "x = '" + fmt.Sprint(n) + "'"                // want `fmt.Sprint\(n\) is spliced`

	_ = "t." + col + " = 'x'"
	_ = "x = 'it''s' AND " + col
	_ = "x = '" + kind + "'"
	_ = "a = ?" + id
	_ = `json_tree(tags, "$.` + role + `")` // want `role is spliced`
	_ = `"` + col + `" = 'x'`               // want `col is spliced`
	_ = "x = 'say \"hi\"' AND " + col
}

func sprintf(key, table string, n int) {
	_ = fmt.Sprintf("SEEDEDRAND('%s', %s.id)", key, table) // want `key is spliced`
	_ = fmt.Sprintf("x = '%d' AND y = %d", n, n)           // want `n is spliced`
	_ = fmt.Sprintf("%s LIKE '%%'", table)
	_ = fmt.Sprintf("x = '%s'", kind)
	_ = fmt.Sprintf("%*s = '%s'", n, table, key)    // want `key is spliced`
	_ = fmt.Sprintf(`json_tree(tags, "$.%s")`, key) // want `key is spliced`
	_ = fmt.Sprintf(`x = '"' AND %s = 1`, key)
}
