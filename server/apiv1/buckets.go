package apiv1

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

type bucketRun struct {
	bucket     Bucket
	key, label string
	other      int
}

func (r *bucketRun) add(field bucketField, raw, label string, pos int, finish func()) {
	key := field.key(raw, label)
	if r.bucket.Count == 0 || r.key != key {
		if r.bucket.Count > 0 {
			finish()
		}
		r.key, r.label = key, label
		r.bucket = field.bucket(key, label)
		r.bucket.Offset = new(pos)
		if field.gran == GranularityLetter && key == "#" {
			r.other++
			r.bucket.Key += strconv.Itoa(r.other)
		}
	} else if field.gran == GranularityValue && field.kind == FieldTypeString && r.label != label {
		r.bucket.Filter = nil
	}
	r.bucket.Count++
}

func (f bucketField) key(raw, label string) string {
	if raw == "" || (f.column.Name == "artist" || f.column.Name == "albumartist") && label == consts.UnknownArtist {
		return ""
	}
	switch f.gran {
	case GranularityValue:
		if f.path == "explicitStatus" {
			return gg.V(toExplicitStatus(raw))
		}
	case GranularityLetter:
		c := raw[0]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c >= 'A' && c <= 'Z' {
			return string(c)
		}
		return "#"
	case GranularityDecade, GranularityYear, GranularityMonth, GranularityDay:
		if f.kind == FieldTypeDateTime {
			ms, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return ""
			}
			raw = time.UnixMilli(ms).UTC().Format(time.DateOnly)
		}
		if len(raw) < 4 {
			return ""
		}
		if f.gran == GranularityDecade {
			return raw[:3] + "0"
		}
		if f.gran == GranularityYear {
			return raw[:4]
		}
		if f.gran == GranularityMonth {
			return raw[:7]
		}
	}
	return raw
}

func (f bucketField) bucket(key, label string) Bucket {
	b := Bucket{Key: key}
	if key == "" {
		return b
	}
	if f.gran == GranularityLetter {
		b.Label = new(key)
		return b
	}
	if f.gran != GranularityValue {
		b.Label, b.Value, b.Filter = f.period(key)
		return b
	}
	if f.path == "explicitStatus" {
		label = key
	}
	b.Label = new(label)
	value := label
	if f.kind == FieldTypeRef {
		b.Ref = &EntityRef{Id: key, Name: label}
		value = key
	} else {
		b.Value = scalarValue(f.kind, label)
	}
	if f.filter != "" {
		if op, _, found := strings.Cut(value, ":"); found && FilterOperator(op).Valid() {
			value = "eq:" + value
		}
		b.Filter = new(f.filter + ":" + value)
	}
	return b
}

// bucketFromAgg builds a Bucket from a SQL-aggregated GroupRow whose key already reflects granularity.
func (f bucketField) bucketFromAgg(row criteria.GroupRow) (Bucket, bool) {
	key := row.Key
	if f.path == "explicitStatus" {
		key = gg.V(toExplicitStatus(key))
	}
	if key == "" {
		return Bucket{}, false
	}
	b := f.bucket(key, row.Label)
	if row.Variants && f.gran == GranularityValue && f.kind == FieldTypeString {
		b.Filter = nil
	}
	b.Count = row.Count
	return b, true
}

func (f bucketField) period(key string) (*string, any, *string) {
	label, from, to := key, key, key
	var value any = key
	switch f.gran {
	case GranularityLetter, GranularityValue, GranularityDay:
	case GranularityDecade:
		label += "s"
		n, _ := strconv.Atoi(key)
		value, to = n, strconv.Itoa(n+9)
	case GranularityYear:
		value, _ = strconv.Atoi(key)
	case GranularityMonth:
		start, _ := time.Parse("2006-01", key)
		to = start.AddDate(0, 1, -1).Format(time.DateOnly)
	}
	if f.kind == FieldTypeDate || f.kind == FieldTypeDateTime {
		if len(to) == 4 {
			to += "-12-31"
		}
		if f.kind == FieldTypeDateTime {
			if len(from) == 4 {
				from += "-01-01"
			} else if len(from) == 7 {
				from += "-01"
			}
			to += "T23:59:59.999Z"
		}
	}
	return &label, value, new(f.filter + ":between:" + from + "," + to)
}

func scalarValue(t FieldType, raw string) any {
	if raw == "" {
		return nil
	}
	switch t {
	case FieldTypeBoolean, FieldTypeDate, FieldTypeRef, FieldTypeString, FieldTypeUuid:
	case FieldTypeInteger, FieldTypeNumber:
		if n, err := parseFilterScalar("", t, raw); err == nil {
			return n
		}
	case FieldTypeDateTime:
		ms, _ := strconv.ParseInt(raw, 10, 64)
		return time.UnixMilli(ms).UTC().Format(timestampLayout)
	}
	return raw
}

func (f entityFields) listStats(ctx context.Context, repo groupRepository, c criteria.Criteria, fields []string) (*map[string]FieldStats, int, error) {
	groupFields := make([]criteria.GroupField, len(fields))
	for i, path := range fields {
		if len(f.aggregates[path]) == 0 {
			return nil, 0, groupError("stats", fmt.Sprintf("no aggregates for %q", path))
		}
		groupFields[i] = criteria.GroupField{Name: f.criteria[path], NullZero: f.nullable[path] && f.types[path] == FieldTypeInteger}
	}
	out := make(map[string]FieldStats, len(fields))
	if len(fields) == 0 {
		return &out, 0, nil
	}
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Fields: groupFields, Mode: criteria.GroupStats})
	if err != nil {
		return nil, 0, err
	}
	total, i := 0, 0
	for row, err := range rows {
		if err != nil {
			return nil, 0, err
		}
		path := fields[i]
		total = row.Count
		stats := FieldStats{Min: scalarValue(f.types[path], row.Min), Max: scalarValue(f.types[path], row.Max)}
		if slices.Contains(f.aggregates[path], AggregateSum) {
			stats.Sum = new(row.Sum)
		}
		out[path] = stats
		i++
	}
	return &out, total, nil
}
