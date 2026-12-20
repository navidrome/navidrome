package persistence

import (
	"context"
	"errors"
	"iter"
	"strings"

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
		var col groupColumns
		var err error
		sq, col, err = q.groupColumns(sq, field, false, false)
		if err != nil {
			return criteria.Positions{}, err
		}
		joins |= col.joins
		prefix := gg.If[SQL](i == 0, "", "sub_")
		sq = sq.Columns("coalesce("+col.key+", '') AS "+prefix+"key", "coalesce("+col.label+", '') AS "+prefix+"label")
		orders = append(orders, col.order...)
	}
	if r.tableName == "media_file" {
		sq = q.applyFilterJoins(sq, joins, q.owner.ID)
	}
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
	rows, err := r.queryAggregatedGroups(ctx, source, criteria.Grouping{Field: field}, keys)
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
