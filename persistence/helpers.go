package persistence

import (
	"regexp"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
)

var matchFirstCap = regexp.MustCompile("(.)([A-Z][a-z]+)")
var matchAllCap = regexp.MustCompile("([a-z0-9])([A-Z])")

func toSnakeCase(str string) string {
	snake := matchFirstCap.ReplaceAllString(str, "${1}_${2}")
	snake = matchAllCap.ReplaceAllString(snake, "${1}_${2}")
	return strings.ToLower(snake)
}

// allowedColumns returns the columns in allowed that keys name, as columns or Go field names of T,
// or all of allowed when keys is empty.
func allowedColumns[T any](allowed []sqlb.SQL, keys []string) []string {
	var cols []string
	for _, k := range keys {
		if col, ok := sqlb.ColumnOf[T](k); ok && slices.Contains(allowed, col) {
			cols = append(cols, string(col))
		}
	}
	if len(keys) == 0 {
		for _, col := range allowed {
			cols = append(cols, string(col))
		}
	}
	return cols
}

var matchUnderscore = regexp.MustCompile("_([A-Za-z])")

func toCamelCase(str string) string {
	return matchUnderscore.ReplaceAllStringFunc(str, func(s string) string {
		return strings.ToUpper(strings.ReplaceAll(s, "_", ""))
	})
}

func Exists(subTable sqlb.SQL, cond sqlb.Sqlizer) sqlb.Sqlizer {
	return sqlb.Expr("exists (select 1 from "+subTable+" where ?)", cond)
}

func NotExists(subTable sqlb.SQL, cond sqlb.Sqlizer) sqlb.Sqlizer {
	return sqlb.Expr("not exists (select 1 from "+subTable+" where ?)", cond)
}

var sortOrderRegex = regexp.MustCompile(`order_([a-z_]+)`)

// naturalSort makes a plain text column sort numbers by value, leaving it alone
// otherwise so it keeps its declared collation. Parens guard buildSortOrder's space split.
func naturalSort(col sqlb.SQL) sqlb.SQL {
	if !conf.Server().EnableNaturalSorting {
		return col
	}
	return "(" + col + " collate " + db.NaturalCollation + ")"
}

// recentlyAddedSort orders album and media_file rows by the RecentlyAddedBy timestamp, with id as tiebreaker.
func recentlyAddedSort(table sqlb.SQL) sqlb.SQL {
	var col sqlb.SQL = "created_at"
	switch conf.Server().RecentlyAddedBy {
	case consts.RecentlyAddedByModTime:
		col = "updated_at"
	case consts.RecentlyAddedByBirth:
		col = "birth_time"
	}
	return table + "." + col + ", " + table + ".id"
}

// mapSortOrder converts the order_* columns to a collated sort expression, falling back to the
// sort_* column when those are preferred. Example:
// order_album_name -> (coalesce(nullif(sort_album_name,”),order_album_name) collate nocase)
// It finds order column names anywhere in the substring
func mapSortOrder(tableName, order sqlb.SQL) sqlb.SQL {
	col := tableName + ".order_$1"
	if conf.Server().PreferSortTags {
		col = "coalesce(nullif(" + tableName + ".sort_$1,'')," + tableName + ".order_$1)"
	}
	var collation sqlb.SQL = "nocase"
	if conf.Server().EnableNaturalSorting {
		collation = db.NaturalCollation
	}
	return sqlb.ReplaceAllRegexp(sortOrderRegex, sqlb.ToLower(order), "("+col+" collate "+collation+")")
}
