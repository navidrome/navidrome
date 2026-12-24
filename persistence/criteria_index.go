package persistence

import (
	"context"
	"slices"

	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model/criteria"
)

// queryGroupIndex returns a nil cursor when only the ordered positions can give exact offsets.
func (r sqlRepository) queryGroupIndex(ctx context.Context, q groupQuery, f criteria.GroupField) (criteria.GroupCursor, error) {
	if f.Multi || f.Granularity == "value" && f.Name != "year" {
		return nil, nil
	}
	col, err := q.entity.scalarGroup(f)
	if err != nil {
		return nil, err
	}
	dir := groupDirection(f)
	// A filter would run once for each letter.
	if q.scope != someTracks && f.Granularity == "letter" && col.sort == titleSort {
		return q.titleLetterIndex(f, dir).Iter[criteria.GroupRow](ctx, r.db)
	}
	sq := q.withJoins(q.visible(f.Name), q.expressionJoins()|col.joins)
	if f.Name == "artist" || f.Name == "albumartist" {
		return r.artistLetterIndex(ctx, sq, col, groupDescending(f))
	}
	grouped := Select("key").From("matches").GroupBy("key")
	if f.Granularity == "value" || f.Granularity == "" {
		key := col.valueKey(f)
		sq = sq.Columns("coalesce("+key+", '') AS key", "coalesce("+col.label+", '') AS label", key+" AS ord")
		grouped = grouped.Columns("min(label) AS label", "count(*) AS count", "min(label) != max(label) AS variants").
			OrderBy("min(ord)" + dir)
	} else {
		sq = sq.Columns("coalesce(" + col.granularityKey(f, criteria.GroupIndex) + ", '') AS key")
		grouped = grouped.Columns("key AS label", "count(*) AS count", "0 AS variants")
	}
	return grouped.With("matches AS (?)", sq).OrderBy("key" + dir).Iter[criteria.GroupRow](ctx, r.db)
}

// titleSort is the title order that titleRanges follows. The sort options of the server can change the title order.
const titleSort SQL = "(media_file.order_title collate nocase)"

// titleRanges lists the first title of each letter key and the first title after it. char(0) sorts right after an
// empty title, and a blob after any text.
const titleRanges SQL = `letters(code) AS (VALUES (97) UNION ALL SELECT code + 1 FROM letters WHERE code < 122),
	ranges(first, next) AS (
		VALUES ('', char(0)), (char(0), 'a'), ('{', x'')
		UNION ALL SELECT char(code), char(code + 1) FROM letters)`

func (q groupQuery) titleLetterIndex(f criteria.GroupField, dir SQL) SelectBuilder {
	titles := q.visible().Columns("count(*)").
		Where(Expr("media_file.order_title >= ranges.first AND media_file.order_title < ranges.next"))
	key := scalarGroup{sort: "ranges.first"}.granularityKey(f, criteria.GroupIndex)
	counts := Select(key+" AS key").ColumnExpr("(?) AS count", titles).From("ranges")
	return Select("key", "key AS label", "count", "0 AS variants").
		With(titleRanges).With("counts AS MATERIALIZED (?)", counts).
		From("counts").Where(Gt{"count": 0}).OrderBy("key" + dir)
}

// artistLetterIndex preserves the position of hidden artists even when a sort tag puts them inside a letter.
func (r sqlRepository) artistLetterIndex(ctx context.Context, sq SelectBuilder, col scalarGroup, desc bool) (criteria.GroupCursor, error) {
	type artistRun struct {
		Key           string
		Count, Hidden int
	}
	rows, err := sq.Columns("coalesce(substr("+col.sort+", 1, 1), '') AS key", "count(*) AS count",
		"count(*) FILTER (WHERE "+col.label+" = '"+consts.UnknownArtist+"') AS hidden").
		GroupBy(col.sort).OrderBy(col.sort).Iter[artistRun](ctx, r.db)
	if err != nil {
		return nil, err
	}
	var runs []criteria.GroupRow
	for row, err := range rows {
		if err != nil {
			return nil, err
		}
		// Only the remaining sort fields can break a tie with a visible artist.
		if row.Hidden > 0 && row.Hidden < row.Count {
			return nil, nil
		}
		if row.Hidden > 0 {
			row.Key = ""
		}
		if len(runs) == 0 || runs[len(runs)-1].Key != row.Key {
			runs = append(runs, criteria.GroupRow{Key: row.Key})
		}
		runs[len(runs)-1].Count += row.Count
	}
	if desc {
		slices.Reverse(runs)
	}
	return sliceCursor(runs), nil
}
