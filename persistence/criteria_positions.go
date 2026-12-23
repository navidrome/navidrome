package persistence

import (
	"context"
	"errors"
	"iter"
	"strings"

	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

func (r *mediaFileRepository) PositionsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.GroupField) (criteria.Positions, error) {
	return r.listPositions(ctx, c, trackEntity, fields)
}

func (r *albumRepository) PositionsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.GroupField) (criteria.Positions, error) {
	return r.listPositions(ctx, c, albumEntity, fields)
}

func (r sqlRepository) listPositions(ctx context.Context, c criteria.Criteria, entity criteriaEntity, fields []criteria.GroupField) (criteria.Positions, error) {
	if len(fields) == 0 {
		return criteria.Positions{}, errors.New("positions require a group field")
	}
	q, err := r.groupSource(ctx, c, entity, false, leadingGroupSort(fields[0]))
	if err != nil {
		return criteria.Positions{}, err
	}
	return r.queryPositions(ctx, q, fields)
}

func (r *artistRepository) PositionsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.GroupField) (criteria.Positions, error) {
	q, err := r.artistGroupSource(ctx, c)
	if err != nil {
		return criteria.Positions{}, err
	}
	return r.queryPositions(ctx, q, fields)
}

func (r sqlRepository) queryPositions(ctx context.Context, q groupQuery, fields []criteria.GroupField) (criteria.Positions, error) {
	joins := q.requiredJoins()
	sq := q.base.Columns(r.tableName + ".id AS id")
	var orders []SQL
	for i, field := range fields {
		var col positionColumns
		var err error
		sq, col, err = q.positionColumns(sq, field)
		if err != nil {
			return criteria.Positions{}, err
		}
		joins |= col.joins
		prefix := gg.If[SQL](i == 0, "", "sub_")
		sq = sq.Columns("coalesce("+col.key+", '') AS "+prefix+"key", "coalesce("+col.label+", '') AS "+prefix+"label")
		orders = append(orders, col.order...)
	}
	sq = q.withJoins(sq, joins)
	sq, err := orderGroupPage(sq, q.smartPlaylistCriteria, orders)
	if err != nil {
		return criteria.Positions{}, err
	}
	if canPageSections(q.Criteria, fields) {
		page, ok, err := r.sectionPage(ctx, sq, q, fields[0])
		if err != nil || ok {
			return page, err
		}
	}
	rows, err := sq.Iter[criteria.Position](ctx, r.db)
	return criteria.Positions{Rows: rows}, err
}

func canPageSections(c criteria.Criteria, fields []criteria.GroupField) bool {
	if c.Limit == 0 || c.Offset <= 500 || len(fields) != 1 {
		return false
	}
	f := fields[0]
	return !f.Multi && f.Granularity == "value" && (f.Name == "album_id" || f.Name == "year" || f.Name == "library_id")
}

// sectionPage uses indexed boundary counts to avoid reading all preceding positions.
func (r sqlRepository) sectionPage(ctx context.Context, sq SelectBuilder, q groupQuery, field criteria.GroupField) (criteria.Positions, bool, error) {
	items, err := sq.Limit(uint64(q.Limit)).Offset(uint64(q.Offset)).All[[]criteria.Position](ctx, r.db)
	page := criteria.Positions{Rows: sliceCursor(items), Offset: q.Offset}
	if err != nil || len(items) == 0 {
		return page, true, err
	}
	first, last := items[0].Key, items[len(items)-1].Key
	full := len(items) == q.Limit
	// A full page inside one section cannot tell us where the section started.
	if first == "" || last == "" || full && first == last {
		return criteria.Positions{}, false, nil
	}
	keys := []string{first}
	if full {
		keys = append(keys, last)
	}
	// Counts can use covering indexes even when the position query needs the full row.
	source, err := r.groupSource(ctx, q.Criteria, q.entity, true, nil)
	if err != nil {
		return criteria.Positions{}, false, err
	}
	// Match the raw column so the boundary lookup can use its index even for nullable years.
	col, ok := q.entity.fieldFor(field.Name)
	if !ok {
		return criteria.Positions{}, false, nil
	}
	source.base, source.matchesAll = source.base.Where(Eq{col.expr: keys}), false
	rows, err := r.queryGroups(ctx, source, criteria.Grouping{Field: field})
	if err != nil {
		return criteria.Positions{}, false, err
	}
	for row, err := range rows {
		if err != nil {
			return criteria.Positions{}, false, err
		}
		switch row.Key {
		case first:
			page.Before = row.Count
		case last:
			page.After = row.Count
		}
	}
	for _, item := range items {
		if item.Key == first {
			page.Before--
		} else if full && item.Key == last {
			page.After--
		}
	}
	return page, page.Before >= 0 && page.After >= 0, nil
}

func sliceCursor[T any](rows []T) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for _, row := range rows {
			if !yield(row, nil) {
				return
			}
		}
	}
}

// orderGroupPage combines group orders with the list page sort, dropping adjacent duplicates.
func orderGroupPage(sq SelectBuilder, q smartPlaylistCriteria, prefix []SQL) (SelectBuilder, error) {
	prev := ""
	add := func(term SQL) {
		norm := strings.ToLower(strings.TrimSpace(string(term)))
		if norm == "" || norm == prev {
			return
		}
		prev = norm
		sq = sq.OrderBy(term)
	}
	for _, term := range prefix {
		add(term)
	}
	fields := q.OrderByFields()
	if q.Seed != "" && len(fields) == 1 && fields[0].Field == "random" {
		return q.orderPage(sq, fields)
	}
	order, err := q.sortSQL(fields)
	if err != nil {
		return sq, err
	}
	for _, part := range Split(order, ',') {
		add(part)
	}
	return sq.OrderBy(q.entity.table + ".rowid asc"), nil
}

type positionColumns struct {
	key, label SQL
	order      []SQL
	joins      smartPlaylistJoinType
}

// positionColumns keeps items with no value in the list and separates equal labels by id.
func (q groupQuery) positionColumns(sq SelectBuilder, f criteria.GroupField) (SelectBuilder, positionColumns, error) {
	table, dir := q.entity.table, groupDirection(f)
	var col positionColumns
	switch {
	case q.isIndexedTag(f):
		sq = sq.LeftJoin(table + "_tags bt ON bt." + table + "_id = " + table + ".id").
			LeftJoin("tag t ON t.id = bt.tag_id")
		col.key, col.label = "bt.tag_id", "t.tag_value"
	case q.isParticipant(f):
		return q.participantPositions(sq, f)
	case f.Multi:
		path, err := JSONPath(f.Name)
		if err != nil {
			return sq, col, err
		}
		col.key, col.label = "json_extract(entry.value, '$.id')", "json_extract(entry.value, '$.value')"
		sq = sq.LeftJoin("json_each("+table+".tags, "+path+") AS entry ON 1").
			GroupBy(table+".id", col.key)
	case f.Name == "library_id":
		sq = sq.Join("library AS group_library ON group_library.id = " + table + ".library_id")
		col.key, col.label = "group_library.id", "group_library.name"
	case f.Name == "album_id":
		col, err := q.albumPositions(f)
		return sq, col, err
	default:
		field, err := q.entity.scalarGroup(f)
		if err != nil {
			return sq, col, err
		}
		col.key, col.label, col.joins = field.valueKey(f), field.label, field.joins
		col.order = []SQL{field.sort + dir}
		return sq, col, nil
	}
	col.order = []SQL{col.label + " COLLATE NOCASE" + dir, col.key + dir}
	return sq, col, nil
}

func (q groupQuery) participantPositions(sq SelectBuilder, f criteria.GroupField) (SelectBuilder, positionColumns, error) {
	table, dir := q.entity.table, groupDirection(f)
	filter, err := q.subRoleFilter(f.Name)
	if err != nil {
		return sq, positionColumns{}, err
	}
	joinCond := table + "_artists ba ON ba." + table + "_id = " + table + ".id AND ba.role = ? AND ba.artist_id != ?"
	if filter == nil {
		joinCond += " AND (ba.sub_role = '' OR NOT EXISTS (SELECT 1 FROM " + table + "_artists d" +
			" WHERE d.artist_id = ba.artist_id AND d." + table + "_id = ba." + table + "_id AND d.role = ba.role AND d.sub_role < ba.sub_role))"
	}
	// Exclude hidden credits before the outer join can turn them into extra empty sections.
	joinCond += " AND ba.artist_id NOT IN (SELECT id FROM artist WHERE name = ?)"
	sq = sq.LeftJoin(joinCond, f.Name, consts.UnknownArtistID, consts.UnknownArtist).
		LeftJoin("artist a ON a.id = ba.artist_id")
	if filter != nil {
		sq = sq.Where(filter).GroupBy(table+".id", "a.id")
	}
	return sq, positionColumns{key: "a.id", label: "a.name", order: []SQL{"a.name COLLATE NOCASE" + dir, "a.id" + dir}}, nil
}

func (q groupQuery) albumPositions(f criteria.GroupField) (positionColumns, error) {
	dir := groupDirection(f)
	var col positionColumns
	col.key, col.label = namedAlbumValue("media_file.album_id"), "media_file.album"
	for _, sf := range f.Order {
		order, err := q.entity.sortExpr(sf.Field, false)
		if err != nil {
			return col, err
		}
		col.joins |= q.entity.fieldJoinType(sf.Field)
		dir = gg.If[SQL](sf.Desc, " DESC", " ASC")
		col.order = append(col.order, order+dir)
	}
	// Ordering by raw album_id after order_album_name matches media_file_album_sort while keeping unknown albums adjacent.
	tieKey := col.key
	if len(f.Order) == 1 && f.Order[0].Field == "album" {
		tieKey = "media_file.album_id"
	}
	col.order = append(col.order, tieKey+dir)
	return col, nil
}
