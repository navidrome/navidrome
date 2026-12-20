package apiv1

import (
	"cmp"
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
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/id"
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
	credits := map[string]*criteria.Credit{}
	for _, path := range paths {
		terms := byPath[path]
		_, field, _ := f.queryField(path)
		role := strings.TrimSuffix(strings.TrimSuffix(field, ".subrole"), "_id")
		if _, ok := model.AllRoles[role]; !ok || excludesOnly(terms) {
			all = append(all, terms)
			continue
		}
		if credits[role] == nil {
			credits[role] = &criteria.Credit{Role: role}
			all = append(all, credits[role])
		}
		credits[role].Filters = append(credits[role].Filters, terms)
	}
	return all, nil
}

// excludesOnly identifies item-wide constraints that need no matching credit.
func excludesOnly(terms criteria.Any) bool {
	for _, term := range terms {
		if _, negative := term.(criteria.IsNot); !negative {
			return false
		}
	}
	return true
}

// parseFilter reads field:operator:value, where a missing or unknown operator means eq of all after the field.
func (f entityFields) parseFilter(filter string) (string, criteria.Expression, error) {
	path, rest, ok := strings.Cut(filter, ":")
	if !ok {
		return "", nil, invalidFilter(filter, "expected field:operator:value")
	}
	path = cmp.Or(f.aliases[path], path)
	prefix, value, hasOp := strings.Cut(rest, ":")
	op := FilterOperator(prefix)
	unknownOp := hasOp && !op.Valid()
	if !hasOp || unknownOp {
		op, value = FilterOperatorEq, rest
	}
	key, field, t := f.queryField(path)
	ops, ok := f.operators(key, t)
	if !ok {
		return "", nil, invalidFilter(filter, "unknown field")
	}
	if !slices.Contains(ops, op) {
		return "", nil, invalidFilter(filter, fmt.Sprintf("%s does not allow %s", path, op))
	}
	v, err := parseFilterValue(path, t, op, value)
	if err != nil {
		if unknownOp {
			return "", nil, invalidFilter(filter, fmt.Sprintf("unknown operator %q, or %v", prefix, err))
		}
		return "", nil, invalidFilter(filter, err.Error())
	}
	if f.float32[path] {
		v = toFloat32(v)
	}
	if (key == "tags.*" || key == "genres.name") && t == FieldTypeString && slices.Contains(tagIDOperators, op) &&
		hasTagIDs(field) {
		// Stored ids hash the lowercased value, so matching the value's id ignores case.
		field, v = field+"_id", tagIDs(field, v)
	}
	expr := filterExprs[op](field, v)
	if zero, ok := zeroValues[t]; ok && f.nullable[path] && !nullColumns[path] {
		// The response sends a nullable field's zero value as null, which no filter matches.
		expr = criteria.All{expr, criteria.IsNot{field: zero}}
	}
	top, _, _ := strings.Cut(path, ".")
	if hidden, ok := f.placeholders[top]; ok {
		expr = criteria.All{expr, hidden}
	}
	return path, expr, nil
}

// trackPlaceholders leaves out the [Unknown Album] placeholder toTrack hides. The criteria skip the [Unknown Artist]
// (HideUnknownArtist), so a track it alone credits filters as one with no artist, as the response shows it.
var trackPlaceholders = map[string]criteria.Expression{"release": criteria.IsNot{"album": consts.UnknownAlbum}}

var zeroValues = map[FieldType]any{FieldTypeInteger: 0, FieldTypeNumber: 0, FieldTypeString: "", FieldTypeUuid: "",
	FieldTypeDate: ""}

// nullColumns holds the nullable fields stored as NULL when absent, so their zero is a real value.
var nullColumns = map[string]bool{"replayGain.trackGain": true, "replayGain.trackPeak": true,
	"replayGain.albumGain": true, "replayGain.albumPeak": true}

// tagIDs returns the stored ids of the tag values in v, a value or a list of values.
func tagIDs(tag string, v any) any {
	if values, isList := v.([]any); isList {
		ids := make([]any, len(values))
		for i, value := range values {
			ids[i] = id.NewTagID(tag, fmt.Sprint(value))
		}
		return ids
	}
	return id.NewTagID(tag, fmt.Sprint(v))
}

func parseFilterValue(path string, t FieldType, op FilterOperator, raw string) (any, error) {
	if op != FilterOperatorIn && op != FilterOperatorNotIn && op != FilterOperatorBetween {
		return parseFilterScalar(path, t, raw)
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
		v, err := parseFilterScalar(path, t, part)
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

func parseFilterScalar(path string, t FieldType, raw string) (any, error) {
	switch t {
	case FieldTypeRef:
		return nil, errors.New("filter a reference by id or name")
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
		switch path {
		case "roles":
			role, ok := apiRoles()[raw]
			if !ok {
				return nil, fmt.Errorf("unknown artist role %q", raw)
			}
			return role.String(), nil
		case "explicitStatus":
			for stored, sent := range explicitStatuses {
				if raw == sent {
					return stored, nil
				}
			}
			return nil, fmt.Errorf("%q is not explicit or clean", raw)
		}
	}
	return raw, nil
}

func invalidFilter(filter, msg string) error {
	return validationFailed(ValidationError{Field: "filter", Message: fmt.Sprintf("%q: %s", filter, msg)})
}
