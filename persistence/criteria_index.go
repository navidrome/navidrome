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
	sq := q.withJoins(q.base, q.expressionJoins()|col.joins)
	if f.Name == "artist" || f.Name == "albumartist" {
		return r.artistLetterIndex(ctx, sq, col, groupDescending(f))
	}
	dir := groupDirection(f)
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
