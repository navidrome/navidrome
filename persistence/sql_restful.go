package persistence

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/deluan/rest"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
)

type filterFunc = func(field SQL, value any) Sqlizer

func (r *sqlRepository) parseRestFilters(ctx context.Context, options rest.QueryOptions) Sqlizer {
	if len(options.Filters) == 0 {
		return nil
	}
	filters := And{}
	for f, v := range options.Filters {
		// Ignore filters with empty values
		if v == "" {
			continue
		}
		f = strings.ToLower(f)
		col, err := Ident(f)
		// Look for a custom filter function. Configured tag names need not be identifiers, and their
		// filters don't use col.
		if ff, ok := r.filterMappings[f]; ok {
			if filter := ff(col, v); filter != nil {
				filters = append(filters, filter)
			}
			continue
		}
		if err != nil {
			log.Warn(ctx, "Ignoring invalid filter", "filter", f, "table", r.tableName)
			continue
		}
		// Ignore invalid filters (not based on a field or filter function)
		if r.isFieldWhiteListed != nil && !r.isFieldWhiteListed(f) {
			log.Warn(ctx, "Ignoring filter not whitelisted", "filter", f, "table", r.tableName)
			continue
		}
		// For fields ending in "id", use an exact match
		if strings.HasSuffix(f, "id") {
			filters = append(filters, eqFilter(col, v))
			continue
		}
		// Default to a "starts with" filter
		filters = append(filters, Like{col: fmt.Sprintf("%s%%", v)})
	}
	return filters
}

func (r *sqlRepository) parseRestOptions(ctx context.Context, options ...rest.QueryOptions) model.QueryOptions {
	qo := model.QueryOptions{}
	if len(options) > 0 {
		qo.Sort, qo.Order = r.sanitizeSort(ctx, options[0].Sort, options[0].Order)
		qo.Max = options[0].Max
		qo.Offset = options[0].Offset
		if seed, ok := options[0].Filters["seed"].(string); ok {
			qo.Seed = seed
			delete(options[0].Filters, "seed")
		}
		qo.Filters = r.parseRestFilters(ctx, options[0])
	}
	return qo
}

func (r sqlRepository) sanitizeSort(ctx context.Context, sort, order string) (string, string) {
	if sort != "" {
		sort = toSnakeCase(sort)
		// Validate only: buildSortOrder resolves the mapping later, and mapping here as well would
		// feed sortMapping its own output.
		if _, _, known := r.lookupSortMapping(sort); !known && !r.isFieldWhiteListed(sort) {
			log.Warn(ctx, "Ignoring sort not whitelisted", "sort", sort, "table", r.tableName)
			sort = ""
		}
	}
	if order != "" {
		order = strings.ToLower(order)
		if order != "desc" {
			order = "asc"
		}
	}
	return sort, order
}

func eqFilter(field SQL, value any) Sqlizer {
	return Eq{field: value}
}

func startsWithFilter(field SQL) filterFunc {
	return func(_ SQL, value any) Sqlizer {
		return Like{field: fmt.Sprintf("%s%%", value)}
	}
}

func containsFilter(field SQL) filterFunc {
	return func(_ SQL, value any) Sqlizer {
		return Like{field: fmt.Sprintf("%%%s%%", value)}
	}
}

func booleanFilter(field SQL, value any) Sqlizer {
	v := strings.ToLower(value.(string))
	return Eq{field: v == "true"}
}

func fullTextFilter(tableName SQL, mbidFields ...SQL) filterFunc {
	return func(_ SQL, value any) Sqlizer {
		v := strings.ToLower(value.(string))
		return cmp.Or[Sqlizer](
			mbidExpr(tableName, v, mbidFields...),
			getSearchStrategy(tableName, v),
		)
	}
}

func substringFilter(field SQL, value any) Sqlizer {
	parts := strings.Fields(value.(string))
	filters := And{}
	for _, part := range parts {
		filters = append(filters, Like{field: "%" + part + "%"})
	}
	return filters
}

func idFilter(tableName SQL) filterFunc {
	return func(_ SQL, value any) Sqlizer { return Eq{tableName + ".id": value} }
}

func invalidFilter(field SQL, value any) Sqlizer {
	log.Warn("Invalid filter", "fieldName", field, "value", value)
	return Eq{"1": "0"}
}

var (
	whiteList = map[string]map[string]struct{}{}
	mutex     sync.RWMutex
)

func registerModelWhiteList(instance any) fieldWhiteListedFunc {
	name := reflect.TypeOf(instance).String()
	registerFieldWhiteList(name, instance)
	return getFieldWhiteListedFunc(name)
}

func registerFieldWhiteList(name string, instance any) {
	mutex.Lock()
	defer mutex.Unlock()
	if whiteList[name] != nil {
		return
	}
	whiteList[name] = map[string]struct{}{}
	for _, col := range slices.Concat(sqlrun.ColumnsOf(reflect.Indirect(reflect.ValueOf(instance)).Type()), sqlrun.Columns[model.Annotations]()) {
		whiteList[name][string(col)] = struct{}{}
	}
}

type fieldWhiteListedFunc func(field string) bool

func getFieldWhiteListedFunc(tableName string) fieldWhiteListedFunc {
	return func(field string) bool {
		mutex.RLock()
		defer mutex.RUnlock()
		if _, ok := whiteList[tableName]; !ok {
			return false
		}
		_, ok := whiteList[tableName][field]
		return ok
	}
}
