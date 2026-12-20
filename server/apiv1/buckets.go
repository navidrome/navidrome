package apiv1

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

func groupError(field, message string) error {
	return validationFailed(ValidationError{Field: field, Message: message})
}

type bucketField struct {
	path   string
	gran   Granularity
	kind   FieldType
	column criteria.GroupField
	filter string
}

func (f entityFields) bucket(raw, param string) (bucketField, error) {
	path, gran, specified := strings.Cut(raw, ":")
	if !specified {
		gran = string(GranularityValue)
	}
	key, name, kind := f.queryField(path)
	if role, ok := strings.CutPrefix(path, "participants."); ok {
		if r, found := apiRoles()[role]; found {
			key, name, kind = "participants.*", r.String(), FieldTypeRef
		}
	}
	if len(f.buckets[key]) == 0 {
		if param == "granularity" {
			param = "field"
		}
		return bucketField{}, groupError(param, "unsupported bucket field: "+path)
	}
	if !slices.Contains(f.buckets[key], Granularity(gran)) {
		return bucketField{}, groupError(param, "unsupported granularity for "+path)
	}
	filter := path
	if kind == FieldTypeRef {
		filter = path + ".id"
		if key != "participants.*" {
			name = f.criteria[filter]
			if f.multi[key] {
				name = f.criteria[path+".name"]
			}
		}
	} else if _, ok := f.filterable[key]; !ok {
		filter = ""
	}
	return bucketField{path: path, gran: Granularity(gran), kind: kind, filter: filter,
		column: criteria.GroupField{
			Name: name, Granularity: gran, Multi: f.multi[key],
			NullZero: f.nullable[key] && kind == FieldTypeInteger, Timestamp: kind == FieldTypeDateTime,
		}}, nil
}

type bucketRun struct {
	bucket     Bucket
	key, label string
	other      int
}

func (r *bucketRun) add(field bucketField, raw, label string, pos int, finish func()) {
	r.addKey(field, field.key(raw, label), label, pos, 1, finish)
}

func (r *bucketRun) addKey(field bucketField, key, label string, pos, count int, finish func()) {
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
	r.bucket.Count += count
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
func (f bucketField) bucketFromAgg(row criteria.GroupRow) Bucket {
	key := row.Key
	if f.path == "explicitStatus" {
		key = gg.V(toExplicitStatus(key))
	}
	b := f.bucket(key, row.Label)
	if row.Variants && f.gran == GranularityValue && f.kind == FieldTypeString {
		b.Filter = nil
	}
	b.Count = row.Count
	return b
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
