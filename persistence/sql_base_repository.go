package persistence

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"strings"

	"github.com/navidrome/navidrome/conf"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	id2 "github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/hasher"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/zeebo/xxh3"
)

// sqlRepository is a table plus the queries all repositories share. Embed it, plus annotations, bookmarks or
// ownership if the table needs them. Build those without field names: then a forgotten part won't compile.
type sqlRepository struct {
	tableName      SQL
	db             DBTX
	columns        func() []SQL // that clients can sort and filter by without a mapping
	sortMappings   map[string]SQL
	filterMappings map[string]filterFunc
}

// tableConfig maps the names clients sort and filter by to SQL. A name without a mapping works too, if it
// is one of clientColumns.
type tableConfig struct {
	filters map[string]filterFunc // keys in lower case: hasApiKey is looked up as hasapikey

	// Keys in snake_case, also used for that name inside a comma-separated sort list. Wrap a value that has
	// spaces in parentheses, or it is split at the space: "(lyrics != '[]')".
	sorts map[string]SQL

	// sortTable is the alias holding the order_* and sort_* columns, when it is not the table itself.
	sortTable SQL
}

// newRepository returns the repository for a table. T is its model, or struct{} if it has none.
func newRepository[T any](db DBTX, tableName SQL, cfg tableConfig) sqlRepository {
	// Sorting by these expressions is only fast with an index on them.
	if conf.Server().PreferSortTags || conf.Server().EnableNaturalSorting {
		for k, v := range cfg.sorts {
			cfg.sorts[k] = mapSortOrder(cmp.Or(cfg.sortTable, tableName), v)
		}
	}
	return sqlRepository{
		tableName:      tableName,
		db:             db,
		columns:        clientColumns[T],
		sortMappings:   cfg.sorts,
		filterMappings: cfg.filters,
	}
}

// clientColumns returns the columns of T, and the annotation columns if T has model.Annotations.
func clientColumns[T any]() []SQL {
	cols := ColumnsOf[T]()
	if _, annotated := reflect.TypeFor[T]().FieldByName("Annotations"); annotated {
		cols = append(cols, ColumnsOf[model.Annotations]()...)
	}
	return cols
}

const invalidUserId = "-1"

func loggedUser(ctx context.Context) *model.User {
	if user, ok := request.UserFrom(ctx); !ok {
		return &model.User{ID: invalidUserId}
	} else {
		return &user
	}
}

// newSelect selects from the table with the sort, page and filters of options. It has no columns and
// no library or owner filter: add those yourself.
func (r sqlRepository) newSelect(ctx context.Context, options ...model.QueryOptions) SelectBuilder {
	sq := Select().From(r.tableName)
	if len(options) > 0 {
		r.resetSeededRandom(ctx, options)
		sq = r.applyOptions(ctx, sq, options...)
		sq = r.applyFilters(sq, options...)
	}
	return sq
}

// applyOptions adds the sort and page of options, but not their filters: see applyFilters.
func (r sqlRepository) applyOptions(ctx context.Context, sq SelectBuilder, options ...model.QueryOptions) SelectBuilder {
	if len(options) > 0 {
		if options[0].Max > 0 {
			sq = sq.Limit(uint64(options[0].Max))
		}
		if options[0].Offset > 0 {
			sq = sq.Offset(uint64(options[0].Offset))
		}
		switch sort := options[0].Sort; {
		case sort == "random":
			// CAST: playlist_tracks.id is an INTEGER (unlike other tables' TEXT ids); passing it to
			// SEEDEDRAND's string param uncast silently drops every row (go-sqlite3 binding gotcha).
			order := applySortDirection("SEEDEDRAND(?, CAST("+r.tableName+".id AS TEXT))", options[0].Order)
			sq = sq.OrderByClause(order, r.seedKey(ctx))
		case sort == "":
		case len(options[0].SortOrders) > 0:
			sq = sq.OrderBy(r.sortWithKeyOrders(sort, options[0].SortOrders))
		default:
			sq = sq.OrderBy(r.buildSortOrder(sort, options[0].Order))
		}
	}
	return sq
}

// TODO Change all sortMappings to have a consistent case

// sortMapping turns a client's sort keys into ORDER BY terms, and drops the ones that are not valid.
func (r sqlRepository) sortMapping(sort string) SQL {
	if mapping, _, ok := r.lookupSortMapping(sort); ok {
		return mapping
	}
	// Each part of a comma list is resolved on its own, so a mix of mapped keys and plain columns
	// keeps the mappings the recognized parts have. Expressions come only from the mappings.
	var mapped []SQL
	for part := range strings.SplitSeq(sort, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if term, ok := r.sortTerm(part); ok {
			mapped = append(mapped, term)
		} else {
			log.Warn("Ignoring invalid sort field", "sort", part, "table", r.tableName)
		}
	}
	return Join(mapped, ", ")
}

// sortTerm resolves one part of a sort list: a mapped key, or a column with an optional direction.
func (r sqlRepository) sortTerm(part string) (SQL, bool) {
	mapping, snake, ok := r.lookupSortMapping(part)
	if ok {
		return mapping, true
	}
	key, dir, hasDir := strings.Cut(part, " ")
	if hasDir {
		snake = toSnakeCase(key)
	}
	col, err := Ident(snake)
	if err != nil {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(dir)) {
	case "":
		return col, true
	case "asc":
		return col + " asc", true
	case "desc":
		return col + " desc", true
	}
	return "", false
}

// lookupSortMapping also returns the snake_case form when it had to derive one, so a caller's
// fallback doesn't recompute it: toSnakeCase runs two regexps.
func (r sqlRepository) lookupSortMapping(sort string) (mapping SQL, snakeCased string, ok bool) {
	if mapping, ok = r.sortMappings[sort]; ok {
		return mapping, sort, true
	}
	if mapping, ok = r.sortMappings[toCamelCase(sort)]; ok {
		return mapping, "", true
	}
	snakeCased = toSnakeCase(sort)
	mapping, ok = r.sortMappings[snakeCased]
	return mapping, snakeCased, ok
}

// sortWithKeyOrders maps each logical sort key, then marks descending keys so that direction
// applies to every column the mapping expands into. Per-key directions are absolute.
func (r sqlRepository) sortWithKeyOrders(sort string, orders []string) SQL {
	var out []SQL
	for i, key := range strings.Split(sort, ",") {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		mapped := r.sortMapping(key)
		if !descendingOrder(i, orders) {
			out = append(out, mapped)
			continue
		}
		for _, col := range Split(mapped, ',') {
			out = append(out, col+" desc")
		}
	}
	return applySortDirection(Join(out, ", "), "")
}

func descendingOrder(i int, orders []string) bool {
	if len(orders) == 0 {
		return false
	}
	raw := orders[0]
	if i < len(orders) {
		raw = orders[i]
	}
	return raw == "desc"
}

// buildSortOrder is sortMapping plus a direction. With desc, terms that have their own direction flip.
func (r sqlRepository) buildSortOrder(sort, order string) SQL {
	return applySortDirection(r.sortMapping(sort), order)
}

// applySortDirection takes an already mapped ORDER BY, so a mapped column that is also a
// sort key is not expanded a second time.
func applySortDirection(sort SQL, order string) SQL {
	var dir, reverse SQL = "asc", "desc"
	if strings.EqualFold(strings.TrimSpace(order), "desc") {
		dir, reverse = "desc", "asc"
	}
	parts := Split(sort, ',')
	newSort := make([]SQL, 0, len(parts))
	for _, p := range parts {
		f := Split(p, ' ')
		switch {
		case len(f) == 1 || f[1] == "asc":
			newSort = append(newSort, f[0]+" "+dir)
		default:
			newSort = append(newSort, f[0]+" "+reverse)
		}
	}
	return Join(newSort, ", ")
}

// applyFilters adds only the filters of options, for queries that set their own sort and page.
func (r sqlRepository) applyFilters(sq SelectBuilder, options ...model.QueryOptions) SelectBuilder {
	if len(options) > 0 && options[0].Filters != nil {
		sq = sq.Where(options[0].Filters)
	}
	return sq
}

// libraryIdFilter is a filter function to be added to resources that have a library_id column.
func libraryIdFilter(_ SQL, value any) Sqlizer {
	return Eq{"library_id": value}
}

// applyLibraryFilter adds library filtering to queries for tables that have a library_id column
// This ensures users only see content from libraries they have access to
func (r sqlRepository) applyLibraryFilter(ctx context.Context, sq SelectBuilder, tableName ...SQL) SelectBuilder {
	user := loggedUser(ctx)

	// If the user is an admin, or the user ID is invalid (e.g., when no user is logged in), skip the library filter
	if user.IsAdmin || user.ID == invalidUserId {
		return sq
	}

	// A non-admin granted every library sees everything the subquery would return, so applying it is
	// pure overhead. Skip it in that case (same fast path admins get).
	if visible, err := r.visibleLibraryIDs(ctx); err == nil && r.userSeesAllLibraries(ctx, visible) {
		return sq
	}

	table := r.tableName
	if len(tableName) > 0 {
		table = tableName[0]
	}

	// Get user's accessible library IDs
	// Use subquery to filter by user's library access
	return sq.Where(Expr(table+".library_id IN ("+
		"SELECT ul.library_id FROM user_library ul WHERE ul.user_id = ?)", user.ID))
}

// userSeesAllLibraries reports whether the visible set already covers every library, so a
// library filter would exclude nothing.
func (r sqlRepository) userSeesAllLibraries(ctx context.Context, visible []int) bool {
	user := loggedUser(ctx)
	if user.IsAdmin || user.ID == invalidUserId {
		return true // visible is the whole library table
	}
	n, err := r.queryValue[int64](ctx, Select("count(*) as count").From("library"))
	if err != nil || n == 0 {
		return false
	}
	return int64(len(visible)) == n
}

// visibleLibraryIDs returns the libraries the current user can see: all libraries for admin and
// headless processes, otherwise the user's granted libraries.
func (r sqlRepository) visibleLibraryIDs(ctx context.Context) ([]int, error) {
	user := loggedUser(ctx)
	if user.IsAdmin || user.ID == invalidUserId {
		return Select("id").From("library").Column[int](ctx, r.db)
	}
	return slice.Map(user.Libraries, func(lib model.Library) int { return lib.ID }), nil
}

// seedKey names the logged-in user's random order of this table in the hasher package.
func (r sqlRepository) seedKey(ctx context.Context) string {
	// Seed keys must be all lowercase, or else SQLite3 will encode it, making it not match the seed
	// used in the query. Hashing the user ID and converting it to a hex string will do the trick
	userIDHash := xxh3.Hash([]byte(loggedUser(ctx).ID))
	return fmt.Sprintf("%s|%016x", r.tableName, userIDHash)
}

// resetSeededRandom starts a new random order on the first page, and keeps it for the next ones.
func (r sqlRepository) resetSeededRandom(ctx context.Context, options []model.QueryOptions) {
	if len(options) == 0 || options[0].Sort != "random" {
		return
	}
	key := r.seedKey(ctx)
	if options[0].Seed != "" {
		hasher.SetSeed(key, options[0].Seed)
		return
	}
	if options[0].Offset == 0 || hasher.CurrentSeed(key) == "" {
		hasher.Reseed(key)
	}
	// Later queries that reuse these options, like cursor hydration chunks, must not reseed.
	options[0].Seed = hasher.CurrentSeed(key)
}

// executeSQL runs sq and returns how many rows it changed.
func (r sqlRepository) executeSQL(ctx context.Context, sq Sqlizer) (int64, error) {
	res, err := ExecWith(ctx, r.db, sq)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// queryOne returns the first row of sq, or model.ErrNotFound. Use queryModel when T has a dbRow type.
func (r sqlRepository) queryOne[T any](ctx context.Context, sq SelectBuilder) (T, error) {
	res, err := sq.One[T](ctx, r.db)
	return res, notFound(err)
}

// dbRow is how repositories read a T that needs more than its own columns, such as JSON to decode.
type dbRow[T any] interface {
	toModel() *T
}

// queryModel is queryOne for a model with a dbRow type. Name only the row type, as in queryModel[dbUser].
func (r sqlRepository) queryModel[R dbRow[T], T any](ctx context.Context, sq SelectBuilder) (*T, error) {
	row, err := r.queryOne[R](ctx, sq)
	if err != nil {
		return nil, err
	}
	return row.toModel(), nil
}

// queryModels is queryAll for a model with a dbRow type. The options only speed up a big offset: sq must
// already have their filters, sort and page.
func (r sqlRepository) queryModels[R dbRow[T], T any](ctx context.Context, sq SelectBuilder, options ...model.QueryOptions) ([]T, error) {
	rows, err := r.queryAll[[]R](ctx, sq, options...)
	if err != nil {
		return nil, err
	}
	return slice.Map(rows, func(row R) T { return *row.toModel() }), nil
}

// queryCursor is queryModels for results too big to load at once. Ranging over the result is what
// closes the rows, so the caller must do it.
func (r sqlRepository) queryCursor[R dbRow[T], T any](ctx context.Context, sq SelectBuilder) (iter.Seq2[T, error], error) {
	rows, err := sq.Iter[R](ctx, r.db)
	if err != nil {
		return nil, err
	}
	return modelCursor(rows), nil
}

func modelCursor[R dbRow[T], T any](rows iter.Seq2[R, error]) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for row, err := range rows {
			m := row.toModel()
			if m == nil {
				// Don't format row: its String() derefs the nil model (golang/go#81238).
				var zero T
				yield(zero, fmt.Errorf("unexpected nil %T: %w", zero, err))
				return
			}
			if !yield(*m, err) || err != nil {
				return
			}
		}
	}
}

// queryOneMap is queryOne for columns only known at run time. Otherwise, use queryOne with a struct.
func (r sqlRepository) queryOneMap(ctx context.Context, sq Sqlizer) (NullStringMap, error) {
	res, err := OneMapWith(ctx, r.db, sq)
	return res, notFound(err)
}

// queryValue returns the first column of the first row of sq, or model.ErrNotFound. Use it for a
// single value, like max(id) or an INSERT with RETURNING. To count this table's rows, use count.
func (r sqlRepository) queryValue[T any](ctx context.Context, sq Sqlizer) (T, error) {
	res, err := ValueWith[T](ctx, r.db, sq)
	return res, notFound(err)
}

// notFound reports a query that matched no rows as model.ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	return err
}

// queryAll returns all rows of sq. Use queryModels when E has a dbRow type.
func (r sqlRepository) queryAll[S ~[]E, E any](ctx context.Context, sq SelectBuilder, options ...model.QueryOptions) (S, error) {
	if len(options) > 0 && options[0].Offset > 0 {
		sq = r.optimizePagination(sq, options[0])
	}
	return sq.All[S](ctx, r.db)
}

// optimizePagination uses a less inefficient pagination, by not using OFFSET.
// See https://gist.github.com/ssokolow/262503
func (r sqlRepository) optimizePagination(sq SelectBuilder, options model.QueryOptions) SelectBuilder {
	if options.Offset > conf.Server().DevOffsetOptimize {
		sq = sq.RemoveOffset()
		rowidSq := sq.RemoveColumns().Columns(r.tableName + ".rowid").Limit(uint64(options.Offset))
		sq = sq.Where(Expr(r.tableName+".rowid not in (?)", rowidSq))
	}
	return sq
}

// exists reports whether any row of the table matches cond, even one the logged-in user cannot see.
func (r sqlRepository) exists(ctx context.Context, cond Sqlizer) (bool, error) {
	existsQuery := Select("count(*) as exist").From(r.tableName).Where(cond)
	n, err := r.queryValue[int64](ctx, existsQuery)
	return n > 0, err
}

// requireRow returns model.ErrNotFound for an unknown id, so a REST update cannot insert a row with a client-picked id.
func (r sqlRepository) requireRow(ctx context.Context, id string) error {
	ok, err := r.exists(ctx, Eq{"id": id})
	if err == nil && !ok {
		err = model.ErrNotFound
	}
	return err
}

// count counts the distinct ids of countQuery that match the filters of options. It drops the columns,
// sort and page of countQuery, so a list query can be reused.
func (r sqlRepository) count(ctx context.Context, countQuery SelectBuilder, options ...model.QueryOptions) (int64, error) {
	countQuery = countQuery.
		RemoveColumns().Columns("count(distinct " + r.tableName + ".id) as count").
		RemoveOffset().RemoveLimit().
		OrderBy(r.tableName + ".id"). // To remove any ORDER BY clause that could slow down the query
		From(r.tableName)
	countQuery = r.applyFilters(countQuery, options...)
	return r.queryValue[int64](ctx, countQuery)
}

// putByMatch is put for a model that may have no id yet: it then updates the row matching filter, if any.
func (r sqlRepository) putByMatch[T any](ctx context.Context, filter Sqlizer, id string, m *T, colsToUpdate ...string) (string, error) {
	if id != "" {
		return r.put(ctx, id, m, colsToUpdate...)
	}
	existsQuery := r.newSelect(ctx).Columns("id").From(r.tableName).Where(filter)

	existing, err := r.queryValue[string](ctx, existsQuery)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return "", err
	}
	return r.put(ctx, existing, m, colsToUpdate...)
}

// put updates the row with this id, or inserts it if there is none. colsToUpdate limits only the update.
// For a REST update, call requireRow first; for a table with owners, use updateOwned.
func (r sqlRepository) put[T any](ctx context.Context, id string, m *T, colsToUpdate ...string) (newId string, err error) {
	// If there's an ID, try to update first
	if id != "" {
		update := Update(r.tableName).Model(m, colsToUpdate...).Set("id", id).Where(Eq{"id": id})
		count, err := r.executeSQL(ctx, update)
		if err != nil {
			return "", err
		}
		if count > 0 {
			return id, nil
		}
	}
	// If it does not have an ID OR the ID was not found (when it is a new record with predefined id)
	insert := Insert(r.tableName).Model(m)
	if id == "" {
		id = id2.NewRandom()
		insert = insert.Set("id", id)
	}
	_, err = r.executeSQL(ctx, insert)
	return id, err
}

// delete deletes all rows that match cond. No match is not an error: see deleteByID.
func (r sqlRepository) delete(ctx context.Context, cond Sqlizer) error {
	_, err := r.executeSQL(ctx, Delete(r.tableName).Where(cond))
	return err
}

// deleteByID is for single-item deletes that must report a missing row; delete succeeds silently.
func (r sqlRepository) deleteByID(ctx context.Context, id string) error {
	count, err := r.executeSQL(ctx, Delete(r.tableName).Where(Eq{"id": id}))
	if err != nil {
		return err
	}
	if count == 0 {
		return model.ErrNotFound
	}
	return nil
}
