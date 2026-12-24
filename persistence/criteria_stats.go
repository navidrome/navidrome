package persistence

import (
	"context"
	"fmt"
	"strconv"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/slice"
)

func (r *mediaFileRepository) StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.StatField) (criteria.Stats, error) {
	return r.listStats(ctx, c, trackEntity, fields)
}

func (r *albumRepository) StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.StatField) (criteria.Stats, error) {
	return r.listStats(ctx, c, albumEntity, fields)
}

func (r sqlRepository) listStats(ctx context.Context, c criteria.Criteria, entity criteriaEntity, fields []criteria.StatField) (criteria.Stats, error) {
	q, err := r.groupSource(ctx, c, entity, true, nil)
	if err != nil {
		return criteria.Stats{}, err
	}
	return r.queryStats(ctx, q, fields)
}

func (r *artistRepository) StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.StatField) (criteria.Stats, error) {
	q, err := r.artistGroupSource(ctx, c)
	if err != nil {
		return criteria.Stats{}, err
	}
	return r.queryStats(ctx, q, fields)
}

// queryStats computes count and min/max/sum for all requested fields in one scan.
func (r sqlRepository) queryStats(ctx context.Context, q groupQuery, fields []criteria.StatField) (criteria.Stats, error) {
	sq := q.visible(slice.Map(fields, func(f criteria.StatField) string { return f.Name })...)
	joins := q.expressionJoins()
	for i, field := range fields {
		col, ok := q.entity.fieldFor(field.Name)
		if !ok || col.expr == "" {
			return criteria.Stats{}, fmt.Errorf("unknown statistics field %q", field.Name)
		}
		joins |= col.joinType
		expr := col.expr
		if field.NullZero {
			expr = "nullif(" + expr + ", 0)"
		}
		sq = sq.Columns(expr + " AS v" + Int(i))
	}
	sq = q.withJoins(sq, joins)
	outer := Select("count(*) AS count").With("matches AS (?)", sq).From("matches")
	for i := range fields {
		n := Int(i)
		outer = outer.Columns("coalesce(min(v"+n+"), '') AS min"+n, "coalesce(max(v"+n+"), '') AS max"+n, "total(v"+n+") AS sum"+n)
	}
	res, err := r.queryOneMap(ctx, outer)
	if err != nil {
		return criteria.Stats{}, err
	}
	count, err := strconv.Atoi(res["count"].String)
	if err != nil {
		return criteria.Stats{}, err
	}
	stats := criteria.Stats{Count: count, Fields: make(map[string]criteria.FieldStats, len(fields))}
	for i, field := range fields {
		n := strconv.Itoa(i)
		sum, err := strconv.ParseFloat(res["sum"+n].String, 64)
		if err != nil {
			return criteria.Stats{}, err
		}
		stats.Fields[field.Name] = criteria.FieldStats{Min: res["min"+n].String, Max: res["max"+n].String, Sum: sum}
	}
	return stats, nil
}
