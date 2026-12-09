package apiv1

import (
	"errors"
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/navidrome/navidrome/model/criteria"
)

// operatorsByType lists the filter operators each field type allows, in the order clients see them.
var operatorsByType = map[FieldType][]FilterOperator{
	FieldTypeString: {FilterOperatorEq, FilterOperatorNe, FilterOperatorContains, FilterOperatorStartsWith,
		FilterOperatorEndsWith, FilterOperatorIn, FilterOperatorNotIn},
	FieldTypeNumber: {FilterOperatorEq, FilterOperatorNe, FilterOperatorGt, FilterOperatorGte, FilterOperatorLt,
		FilterOperatorLte, FilterOperatorIn, FilterOperatorNotIn},
	FieldTypeDate:    {FilterOperatorBefore, FilterOperatorAfter},
	FieldTypeBoolean: {FilterOperatorEq},
}

// filterExprs builds each operator's criteria expression. The value of in and notIn is a list, which Is and
// IsNot compile to IN and NOT IN.
var filterExprs = map[FilterOperator]func(field string, value any) criteria.Expression{
	FilterOperatorEq:         func(f string, v any) criteria.Expression { return criteria.Is{f: v} },
	FilterOperatorNe:         func(f string, v any) criteria.Expression { return criteria.IsNot{f: v} },
	FilterOperatorGt:         func(f string, v any) criteria.Expression { return criteria.Gt{f: v} },
	FilterOperatorGte:        func(f string, v any) criteria.Expression { return criteria.Any{criteria.Gt{f: v}, criteria.Is{f: v}} },
	FilterOperatorLt:         func(f string, v any) criteria.Expression { return criteria.Lt{f: v} },
	FilterOperatorLte:        func(f string, v any) criteria.Expression { return criteria.Any{criteria.Lt{f: v}, criteria.Is{f: v}} },
	FilterOperatorContains:   func(f string, v any) criteria.Expression { return criteria.Contains{f: v} },
	FilterOperatorStartsWith: func(f string, v any) criteria.Expression { return criteria.StartsWith{f: v} },
	FilterOperatorEndsWith:   func(f string, v any) criteria.Expression { return criteria.EndsWith{f: v} },
	FilterOperatorIn:         func(f string, v any) criteria.Expression { return criteria.Is{f: v} },
	FilterOperatorNotIn:      func(f string, v any) criteria.Expression { return criteria.IsNot{f: v} },
	FilterOperatorBefore:     func(f string, v any) criteria.Expression { return criteria.Before{f: v} },
	FilterOperatorAfter:      func(f string, v any) criteria.Expression { return criteria.After{f: v} },
}

// checkOperators fails unless the operator tables use only the spec's FilterOperator values, and build every one.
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
	for op := range filterExprs {
		if !op.Valid() {
			errs = append(errs, fmt.Errorf("filter operator %s is not in the spec", op))
		}
	}
	for t, ops := range operatorsByType {
		for _, op := range ops {
			if filterExprs[op] == nil {
				errs = append(errs, fmt.Errorf("field type %s allows filter operator %s, which has no criteria expression", t, op))
			}
		}
	}
	return errors.Join(errs...)
}
