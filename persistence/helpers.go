package persistence

import (
	"regexp"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/utils/slice"
)

var matchFirstCap = regexp.MustCompile("(.)([A-Z][a-z]+)")
var matchAllCap = regexp.MustCompile("([a-z0-9])([A-Z])")

func toSnakeCase(str string) string {
	snake := matchFirstCap.ReplaceAllString(str, "${1}_${2}")
	snake = matchAllCap.ReplaceAllString(snake, "${1}_${2}")
	return strings.ToLower(snake)
}

// sentFields returns the writable fields found in cols, the JSON keys of a REST update, in any case as the
// decoder accepts them. If it returns none, skip the update: with no columns, put writes the whole row.
func sentFields(writable, cols []string) []string {
	return slice.Filter(writable, func(field string) bool {
		return slices.ContainsFunc(cols, func(c string) bool { return strings.EqualFold(c, field) })
	})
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
	return recentlyAddedColumn(table) + ", " + table + ".id"
}

// recentlyAddedColumn is the table's column for the RecentlyAddedBy timestamp.
func recentlyAddedColumn(table sqlb.SQL) sqlb.SQL {
	switch conf.Server().RecentlyAddedBy {
	case consts.RecentlyAddedByModTime:
		return table + ".updated_at"
	case consts.RecentlyAddedByBirth:
		return table + ".birth_time"
	}
	return table + ".created_at"
}

// mapSortOrder replaces every order_* column in order with a collated expression. With PreferSortTags,
// that expression uses the sort_* column, and falls back to order_* when it is empty. Example:
//
//	order_album_name -> (coalesce(nullif(album.sort_album_name,''),album.order_album_name) collate nocase)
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
