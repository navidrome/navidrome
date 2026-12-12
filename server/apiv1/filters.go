package apiv1

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

// operatorsByType lists the filter operators each field type allows, in the order clients see them.
var operatorsByType = map[FieldType][]FilterOperator{
	FieldTypeString: {FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
		FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
	FieldTypeInteger: numberOperators,
	FieldTypeNumber:  numberOperators,
	FieldTypeDate: {FilterOperatorEq, FilterOperatorNe, FilterOperatorBefore, FilterOperatorAfter,
		FilterOperatorBetween},
	FieldTypeDateTime: {FilterOperatorBefore, FilterOperatorAfter, FilterOperatorBetween},
	FieldTypeBoolean:  {FilterOperatorEq},
	FieldTypeUuid:     {FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn},
}

var numberOperators = []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorGt, FilterOperatorGte,
	FilterOperatorLt, FilterOperatorLte, FilterOperatorBetween, FilterOperatorIn, FilterOperatorNotIn}

// filterExprs builds each operator's criteria expression. The value of in and notIn is a list, which Is and
// IsNot compile to IN and NOT IN, and the value of between is a pair.
var filterExprs = map[FilterOperator]func(field string, value any) criteria.Expression{
	FilterOperatorEq:         func(f string, v any) criteria.Expression { return criteria.Is{f: v} },
	FilterOperatorNe:         func(f string, v any) criteria.Expression { return criteria.IsNot{f: v} },
	FilterOperatorGt:         func(f string, v any) criteria.Expression { return criteria.Gt{f: v} },
	FilterOperatorGte:        func(f string, v any) criteria.Expression { return criteria.Any{criteria.Gt{f: v}, criteria.Is{f: v}} },
	FilterOperatorLt:         func(f string, v any) criteria.Expression { return criteria.Lt{f: v} },
	FilterOperatorLte:        func(f string, v any) criteria.Expression { return criteria.Any{criteria.Lt{f: v}, criteria.Is{f: v}} },
	FilterOperatorBetween:    func(f string, v any) criteria.Expression { return criteria.InTheRange{f: v} },
	FilterOperatorContains:   func(f string, v any) criteria.Expression { return criteria.Contains{f: v} },
	FilterOperatorStartsWith: func(f string, v any) criteria.Expression { return criteria.StartsWith{f: v} },
	FilterOperatorEndsWith:   func(f string, v any) criteria.Expression { return criteria.EndsWith{f: v} },
	FilterOperatorIn:         func(f string, v any) criteria.Expression { return criteria.Is{f: v} },
	FilterOperatorNotIn:      func(f string, v any) criteria.Expression { return criteria.IsNot{f: v} },
	FilterOperatorBefore:     func(f string, v any) criteria.Expression { return criteria.Before{f: v} },
	FilterOperatorAfter:      func(f string, v any) criteria.Expression { return criteria.After{f: v} },
}

// checkOperators fails unless every FilterOperator in the spec has a criteria expression. The Go tables can only
// name generated constants, so they cannot hold an operator the spec lacks.
func checkOperators(doc *openapi3.T) error {
	ref := doc.Components.Schemas["FilterOperator"]
	if ref == nil || ref.Value == nil {
		return errors.New("the spec has no FilterOperator schema")
	}
	var errs []error
	for _, v := range ref.Value.Enum {
		if op := FilterOperator(fmt.Sprint(v)); filterExprs[op] == nil {
			errs = append(errs, fmt.Errorf("filter operator %s has no criteria expression", op))
		}
	}
	return errors.Join(errs...)
}

// parseFilters compiles filters to one criteria expression: filters on different fields must all match, and
// filters on the same field match when any of them does.
func (f entityFields) parseFilters(filters []string) (criteria.All, error) {
	var paths []string
	byPath := map[string]criteria.Any{}
	for _, filter := range filters {
		path, expr, err := f.parseFilter(filter)
		if err != nil {
			return nil, err
		}
		if _, seen := byPath[path]; !seen {
			paths = append(paths, path)
		}
		byPath[path] = append(byPath[path], expr)
	}
	all := make(criteria.All, 0, len(paths))
	for _, path := range paths {
		all = append(all, byPath[path])
	}
	return all, nil
}

// parseFilter reads field:operator:value, where a missing or unknown operator means eq of all after the field.
func (f entityFields) parseFilter(filter string) (string, criteria.Expression, error) {
	path, rest, ok := strings.Cut(filter, ":")
	if !ok {
		return "", nil, invalidFilter(filter, "expected field:operator:value")
	}
	prefix, value, hasOp := strings.Cut(rest, ":")
	op := FilterOperator(prefix)
	unknownOp := hasOp && !op.Valid()
	if !hasOp || unknownOp {
		op, value = FilterOperatorEq, rest
	}
	field, t, ops, ok := f.filterField(path)
	if !ok {
		return "", nil, invalidFilter(filter, "unknown field")
	}
	if !slices.Contains(ops, op) {
		return "", nil, invalidFilter(filter, fmt.Sprintf("%s does not allow %s", path, op))
	}
	v, err := parseFilterValue(t, op, value)
	if err != nil {
		if unknownOp {
			return "", nil, invalidFilter(filter, fmt.Sprintf("unknown operator %q, or %v", prefix, err))
		}
		return "", nil, invalidFilter(filter, err.Error())
	}
	if f.float32[path] {
		v = toFloat32(v)
	}
	if path == "explicitStatus" {
		if v, err = toStoredExplicitStatus(v); err != nil {
			return "", nil, invalidFilter(filter, err.Error())
		}
	}
	expr := filterExprs[op](field, v)
	if zero, ok := zeroValues[t]; ok && f.nullable[path] && !nullColumns[path] {
		// The response sends a nullable field's zero value as null, which no filter matches.
		expr = criteria.All{expr, criteria.IsNot{field: zero}}
	}
	top, rest, _ := strings.Cut(path, ".")
	if top == "participants" {
		role, _, _ := strings.Cut(rest, ".")
		top += "." + role
	}
	if hidden, ok := f.placeholders[top]; ok {
		expr = criteria.All{expr, hidden}
	}
	return path, expr, nil
}

// trackPlaceholders leaves out the scanner placeholders toTrack hides, by the property that hides them.
var trackPlaceholders = map[string]criteria.Expression{
	"release":                    criteria.IsNot{"album": consts.UnknownAlbum},
	"artists":                    criteria.IsNot{"artist_id": consts.UnknownArtistID},
	"releaseArtists":             criteria.IsNot{"albumartist_id": consts.UnknownArtistID},
	"participants.artist":        criteria.IsNot{"artist_id": consts.UnknownArtistID},
	"participants.releaseartist": criteria.IsNot{"albumartist_id": consts.UnknownArtistID},
}

// releasePlaceholders leaves out the scanner placeholders toRelease hides, by the property that hides them.
var releasePlaceholders = map[string]criteria.Expression{
	"artists":                    criteria.IsNot{"albumartist_id": consts.UnknownArtistID},
	"participants.artist":        criteria.IsNot{"artist_id": consts.UnknownArtistID},
	"participants.releaseartist": criteria.IsNot{"albumartist_id": consts.UnknownArtistID},
}

var zeroValues = map[FieldType]any{FieldTypeInteger: 0, FieldTypeNumber: 0, FieldTypeString: "", FieldTypeUuid: "",
	FieldTypeDate: ""}

// nullColumns holds the nullable fields stored as NULL when absent, so their zero is a real value.
var nullColumns = map[string]bool{"replayGain.trackGain": true, "replayGain.trackPeak": true,
	"replayGain.albumGain": true, "replayGain.albumPeak": true}

// toStoredExplicitStatus turns the explicit statuses the API sends into the ones the database holds.
func toStoredExplicitStatus(v any) (any, error) {
	if list, ok := v.([]any); ok {
		for i := range list {
			s, err := toStoredExplicitStatus(list[i])
			if err != nil {
				return nil, err
			}
			list[i] = s
		}
		return list, nil
	}
	for stored, sent := range explicitStatuses {
		if v == sent {
			return stored, nil
		}
	}
	return nil, fmt.Errorf("%q is not explicit or clean", v)
}

// filterField resolves a filter path to its criteria field, its type and its operators.
func (f entityFields) filterField(path string) (field string, t FieldType, ops []FilterOperator, ok bool) {
	key, field, dynamic := f.expand(path)
	if !dynamic {
		key, field = path, f.criteria[path]
	}
	t = gg.If(key == "tags.*", tagType(field), f.types[key])
	ops, ok = f.operators(key, t)
	return field, t, ops, ok
}

func parseFilterValue(t FieldType, op FilterOperator, raw string) (any, error) {
	if op != FilterOperatorIn && op != FilterOperatorNotIn && op != FilterOperatorBetween {
		return parseFilterScalar(t, raw)
	}
	parts, err := splitList(raw)
	if err != nil {
		return nil, err
	}
	if op == FilterOperatorBetween && len(parts) != 2 {
		return nil, errors.New("between takes two values, low,high")
	}
	values := make([]any, len(parts))
	for i, part := range parts {
		v, err := parseFilterScalar(t, part)
		if err != nil {
			return nil, err
		}
		values[i] = v
	}
	return values, nil
}

// splitList splits a list value on commas. A value holds a comma as \, and a backslash as \\.
func splitList(raw string) ([]string, error) {
	var parts []string
	var part strings.Builder
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; c {
		case ',':
			parts = append(parts, part.String())
			part.Reset()
		case '\\':
			if i+1 == len(raw) || (raw[i+1] != ',' && raw[i+1] != '\\') {
				return nil, errors.New(`a \ must come before a , or another \ in a list`)
			}
			i++
			part.WriteByte(raw[i])
		default:
			part.WriteByte(c)
		}
	}
	return append(parts, part.String()), nil
}

// toFloat32 rounds numbers to the float32 the column holds, so a value copied from the response matches.
func toFloat32(v any) any {
	switch x := v.(type) {
	case float64:
		return float64(float32(x))
	case []any:
		for i := range x {
			x[i] = toFloat32(x[i])
		}
	}
	return v
}

func parseFilterScalar(t FieldType, raw string) (any, error) {
	switch t {
	case FieldTypeInteger:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not an integer", raw)
		}
		return n, nil
	case FieldTypeNumber:
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, fmt.Errorf("%q is not a number", raw)
		}
		return n, nil
	case FieldTypeBoolean:
		b, ok := map[string]bool{"true": true, "false": false}[raw]
		if !ok {
			return nil, fmt.Errorf("%q is not true or false", raw)
		}
		return b, nil
	case FieldTypeUuid:
		u, err := uuid.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%q is not a UUID", raw)
		}
		return u.String(), nil
	case FieldTypeDate:
		for _, layout := range []string{time.DateOnly, "2006-01", "2006"} {
			if _, err := time.Parse(layout, raw); err == nil {
				return raw, nil
			}
		}
		return nil, fmt.Errorf("%q is not a date, as YYYY, YYYY-MM or YYYY-MM-DD", raw)
	case FieldTypeDateTime:
		for _, layout := range []string{time.DateOnly, time.RFC3339} {
			if d, err := time.Parse(layout, raw); err == nil {
				return d, nil
			}
		}
		return nil, fmt.Errorf("%q is not a date or an RFC 3339 timestamp", raw)
	case FieldTypeString:
	}
	return raw, nil
}

func invalidFilter(filter, msg string) error {
	return validationFailed(ValidationError{Field: "filter", Message: fmt.Sprintf("%q: %s", filter, msg)})
}
