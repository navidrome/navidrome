package apiv1

import (
	"context"
	"fmt"
	"slices"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
)

func (f entityFields) listStats(ctx context.Context, repo model.CriteriaRepository, c criteria.Criteria, fields []string) (*map[string]FieldStats, int, error) {
	columns := make([]criteria.StatField, len(fields))
	for i, path := range fields {
		if len(f.aggregates[path]) == 0 {
			return nil, 0, groupError("stats", fmt.Sprintf("no aggregates for %q", path))
		}
		columns[i] = criteria.StatField{Name: f.criteria[path], NullZero: f.nullable[path] && f.types[path] == FieldTypeInteger}
	}
	out := make(map[string]FieldStats, len(fields))
	if len(fields) == 0 {
		return &out, 0, nil
	}
	result, err := repo.StatsByCriteria(ctx, c, columns)
	if err != nil {
		return nil, 0, err
	}
	for _, path := range fields {
		v := result.Fields[f.criteria[path]]
		stats := FieldStats{Min: scalarValue(f.types[path], v.Min), Max: scalarValue(f.types[path], v.Max)}
		if slices.Contains(f.aggregates[path], AggregateSum) {
			stats.Sum = new(v.Sum)
		}
		out[path] = stats
	}
	return &out, result.Count, nil
}
