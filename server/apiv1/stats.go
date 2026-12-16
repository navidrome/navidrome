package apiv1

import (
	"slices"

	"github.com/navidrome/navidrome/model/criteria"
)

func (f entityFields) statFields(fields []string) ([]criteria.StatField, error) {
	columns := make([]criteria.StatField, len(fields))
	for i, path := range fields {
		if len(f.aggregates[path]) == 0 {
			return nil, groupError("stats", "the field has no stats")
		}
		columns[i] = criteria.StatField{Name: f.criteria[path], NullZero: f.nullable[path] && f.types[path] == FieldTypeInteger}
	}
	return columns, nil
}

func (f entityFields) stats(fields []string, result criteria.Stats) *map[string]FieldStats {
	out := make(map[string]FieldStats, len(fields))
	for _, path := range fields {
		v := result.Fields[f.criteria[path]]
		stats := FieldStats{Min: new(scalarValue(f.types[path], v.Min)), Max: new(scalarValue(f.types[path], v.Max))}
		if slices.Contains(f.aggregates[path], AggregateSum) {
			stats.Sum = new(v.Sum)
		}
		out[path] = stats
	}
	return &out
}
