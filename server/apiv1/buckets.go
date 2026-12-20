package apiv1

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/core/browse"
	"github.com/navidrome/navidrome/model/criteria"
)

func groupError(field string, message rule) error {
	return validationFailed(ValidationError{Field: field, Message: string(message)})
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
	if len(f.granularities[key]) == 0 {
		if param == "granularity" {
			param = "field"
		}
		return bucketField{}, groupError(param, "the field cannot group")
	}
	if !slices.Contains(f.granularities[key], Granularity(gran)) {
		return bucketField{}, groupError(param, "the field has no such granularity")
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

func (f bucketField) field() browse.Field {
	field := browse.Field{Column: f.column}
	if f.path == "explicitStatus" {
		field.Labels = explicitStatuses
	}
	return field
}

func (f bucketField) bucket(v browse.Bucket) Bucket {
	b := Bucket{Key: v.Key, Count: v.Count, Offset: v.Offset, Selected: v.Selected}
	if v.Key == "" {
		return b
	}
	b.Label = new(v.Label)
	if f.gran == GranularityLetter {
		return b
	}
	if f.gran != GranularityValue {
		b.Value, b.Filter = f.period(v.Key)
		return b
	}
	value := v.Label
	if f.kind == FieldTypeRef {
		b.Ref = &EntityRef{Id: v.Key, Name: v.Label}
		value = v.Key
	} else {
		b.Value = scalarValue(f.kind, v.Label)
	}
	if f.filter == "" || v.Variants && f.kind == FieldTypeString {
		return b
	}
	if op, _, found := strings.Cut(value, ":"); found && FilterOperator(op).Valid() {
		value = "eq:" + value
	}
	b.Filter = new(f.filter + ":" + value)
	return b
}

func (f bucketField) period(key string) (any, *string) {
	from, to := key, key
	var value any = key
	switch f.gran {
	case GranularityLetter, GranularityValue, GranularityDay:
	case GranularityDecade:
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
	return value, new(f.filter + ":between:" + from + "," + to)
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
