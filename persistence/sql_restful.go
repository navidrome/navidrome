package persistence

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/slice"
)

type filterFunc = func(field SQL, value any) Sqlizer

// restfulRepository is for a table that clients can sort and filter by name, through the native API.
type restfulRepository struct {
	sqlRepository
	columns        func() []SQL // that work without a mapping
	filterMappings map[string]filterFunc
}

// tableConfig maps the names clients sort and filter by to SQL. Its keys must be in snake_case.
// A name without a mapping works too, if it is a column of the repository's model.
type tableConfig struct {
	filters map[string]filterFunc

	// A key here also applies to that name inside a comma-separated sort list. Wrap a value that has
	// spaces in parentheses, or it is split at the space: "(lyrics != '[]')".
	sorts map[string]SQL

	// sortTable is the alias holding the order_* and sort_* columns, when it is not the table itself.
	sortTable SQL
}

// newRestfulRepository returns the repository for a table whose rows load into T.
func newRestfulRepository[T any](db DBTX, tableName SQL, cfg tableConfig) restfulRepository {
	// Sorting by these expressions is only fast with an index on them.
	if conf.Server().PreferSortTags || conf.Server().EnableNaturalSorting {
		for k, v := range cfg.sorts {
			cfg.sorts[k] = mapSortOrder(cmp.Or(cfg.sortTable, tableName), v)
		}
	}
	return restfulRepository{
		tableName:      tableName,
		db:             db,
		sortMappings:   cfg.sorts,
		columns:        ColumnsOf[T],
		filterMappings: cfg.filters,
	}
}

// isField reports whether name is a column clients may sort and filter by.
func (r restfulRepository) isField(name string) bool {
	return slices.ContainsFunc(r.columns(), func(col SQL) bool { return string(col) == name })
}

// parseRestFilters turns REST filters into a condition. It ignores names that are neither in
// tableConfig.filters nor a column of the model.
func (r restfulRepository) parseRestFilters(ctx context.Context, options rest.QueryOptions) Sqlizer {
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
		if !r.isField(f) {
			log.Warn(ctx, "Ignoring filter not whitelisted", "filter", f, "table", r.tableName)
			continue
		}
		// Joined tables can have the same column. Annotations are the only fields not in the model's table.
		if !slices.Contains(ColumnsOf[model.Annotations](), col) {
			col = r.tableName + "." + col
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

// parseRestOptions makes a REST request's options safe to use in queries. Call it in every REST list or
// count method.
func (r restfulRepository) parseRestOptions(ctx context.Context, options ...rest.QueryOptions) model.QueryOptions {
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

// sanitizeSort blanks a sort that is neither in tableConfig.sorts nor a column of the model.
func (r restfulRepository) sanitizeSort(ctx context.Context, sort, order string) (string, string) {
	if sort != "" {
		sort = toSnakeCase(sort)
		// Validate only: buildSortOrder resolves the mapping later, and mapping here as well would
		// feed sortMapping its own output.
		if _, _, known := r.lookupSortMapping(sort); !known && !r.isField(sort) {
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

// textFilter makes a filter for one text accept any REST value. A list matches any of its values, and
// null or an empty list does not filter, like an empty text.
func textFilter(filter func(field SQL, value string) Sqlizer) filterFunc {
	return func(field SQL, value any) Sqlizer {
		var conds Or
		for _, v := range restValues(value) {
			if cond := filter(field, v); cond != nil {
				conds = append(conds, cond)
			}
		}
		switch len(conds) {
		case 0:
			return nil
		case 1:
			return conds[0]
		default:
			return conds
		}
	}
}

// restValues returns the values in a REST filter: text or a list from the URL, or any type from JSON.
func restValues(value any) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case []string:
		return v
	case []any:
		return slice.Map(v, func(item any) string { return fmt.Sprint(item) })
	default:
		return []string{fmt.Sprint(v)}
	}
}

var booleanFilter = textFilter(func(field SQL, value string) Sqlizer {
	return Eq{field: strings.EqualFold(value, "true")}
})

func fullTextFilter(tableName SQL, mbidFields ...SQL) filterFunc {
	return textFilter(func(_ SQL, value string) Sqlizer {
		v := strings.ToLower(value)
		return cmp.Or[Sqlizer](
			mbidExpr(tableName, v, mbidFields...),
			getSearchStrategy(tableName, v),
		)
	})
}

func substringFilter(field SQL, value string) Sqlizer {
	parts := strings.Fields(value)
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
