package persistence

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/navidrome/navidrome/conf"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/str"
)

func formatFullText(text ...string) string {
	fullText := str.SanitizeStrings(text...)
	return " " + fullText
}

// searchConfig holds per-repository constants for doSearch.
type searchConfig struct {
	NaturalOrder SQL   // ORDER BY for empty-query results (e.g. "album.rowid")
	OrderBy      []SQL // ORDER BY for text search results (e.g. ["name"])
	MBIDFields   []SQL // columns to match when query is a UUID
	// LibraryFilter overrides the default applyLibraryFilter for the rowid Phase 1, for entities whose
	// library access goes through a junction table (e.g. artist → library_artist). It MUST be join-free
	// (Phase 1 has no DISTINCT, so a fan-out JOIN would corrupt offset pagination). See [artistLibraryFilter].
	LibraryFilter func(sq SelectBuilder) SelectBuilder
}

// searchStrategy defines how to execute a text search against a repository table.
// options carries filters and pagination that must reach all query phases,
// including FTS Phase 1 which builds its own query outside sq.
type searchStrategy interface {
	Sqlizer
	execute(ctx context.Context, r sqlRepository, sq SelectBuilder, fetch searchFetchFunc, cfg searchConfig, options model.QueryOptions) error
}

// searchFetchFunc runs a search's final query into the caller's results.
type searchFetchFunc func(sq SelectBuilder) error

// getSearchStrategy returns the appropriate search strategy based on config and query content.
// Returns nil when the query produces no searchable tokens.
func getSearchStrategy(tableName SQL, query string) searchStrategy {
	if conf.Server().Search.Backend == "legacy" || conf.Server().Search.FullString {
		return newLegacySearch(tableName, query)
	}
	// CJK has no spaces between words, so FTS5 indexes a whole CJK phrase as one token.
	if str.ContainsCJK(query) {
		return newLikeSearch(tableName, query)
	}
	return newFTSSearch(tableName, query)
}

// doSearch dispatches a search query: empty → natural order, UUID → MBID match,
// otherwise delegates to getSearchStrategy. sq must already have LIMIT/OFFSET set
// via newSelect(options...). options is forwarded so FTS Phase 1 can apply the same
// filters and pagination independently.
func (r sqlRepository) doSearch[R dbRow[T], T any](ctx context.Context, sq SelectBuilder, q string, cfg searchConfig, options model.QueryOptions) ([]T, error) {
	models := []T{} // some searches return without a fetch
	fetch := func(sel SelectBuilder) (err error) {
		models, err = r.queryModels[R](ctx, sel)
		return err
	}
	if err := r.search(ctx, sq, q, fetch, cfg, options); err != nil {
		return nil, err
	}
	return models, nil
}

// search is doSearch without the row type: it picks how to search, and fetch keeps the results.
func (r sqlRepository) search(ctx context.Context, sq SelectBuilder, q string, fetch searchFetchFunc, cfg searchConfig, options model.QueryOptions) error {
	q = criteria.SearchText(q)

	sq = sq.Where(Eq{r.tableName + ".missing": false})

	// Empty query (OpenSubsonic `search3?query=""`) — return all in natural order.
	if q == "" {
		rowidCore := Select(r.tableName + ".rowid").From(r.tableName).OrderBy(cfg.NaturalOrder)
		return r.executeTwoPhase(ctx, sq, fetch, rowidCore, cfg, options)
	}

	// MBID search: if query is a valid UUID, search by MBID fields instead
	if uuid.Validate(q) == nil && len(cfg.MBIDFields) > 0 {
		sq = sq.Where(mbidExpr(r.tableName, q, cfg.MBIDFields...))
		return fetch(sq)
	}

	// Min-length guard: single-character queries are too broad for search3.
	// This check lives here (not in the strategies) so that fullTextFilter
	// (REST filter path) can still use single-character queries.
	if len(q) < 2 {
		return nil
	}

	strategy := getSearchStrategy(r.tableName, q)
	if strategy == nil {
		return nil
	}

	return strategy.execute(ctx, r, sq, fetch, cfg, options)
}

// executeTwoPhase runs a search in two phases:
//   - Phase 1: rowidCore (strategy-specific FROM/JOINs and ORDER BY) plus the shared search
//     contract applied here — non-missing rows only, library access, options.Filters, and
//     pagination. Keeping Phase 1 free of the full SELECT's JOINs lets SQLite paginate via a
//     covering index; with those JOINs, large offsets degrade to O(offset) join probes —
//     multi-second responses on 100k+ libraries.
//   - Phase 2: full SELECT with all JOINs, scoped to Phase 1's rowid page.
func (r sqlRepository) executeTwoPhase(ctx context.Context, sq SelectBuilder, fetch searchFetchFunc, rowidCore SelectBuilder, cfg searchConfig, options model.QueryOptions) error {
	rowidQuery := rowidCore.
		Where(Eq{r.tableName + ".missing": false})
	if options.Max > 0 {
		rowidQuery = rowidQuery.Limit(uint64(options.Max))
	}
	if options.Offset > 0 {
		rowidQuery = rowidQuery.Offset(uint64(options.Offset))
	}
	if cfg.LibraryFilter != nil {
		rowidQuery = cfg.LibraryFilter(rowidQuery)
	} else {
		rowidQuery = r.applyLibraryFilter(ctx, rowidQuery)
	}
	if options.Filters != nil {
		rowidQuery = rowidQuery.Where(options.Filters)
	}
	return fetch(r.joinRowidPage(sq, rowidQuery))
}

// joinRowidPage joins sq to the ordered rowid set produced by rowidQuery, preserving its
// ordering. rowidQuery must handle pagination itself; sq's LIMIT/OFFSET are stripped.
func (r sqlRepository) joinRowidPage(sq SelectBuilder, rowidQuery SelectBuilder) SelectBuilder {
	sq = sq.RemoveLimit().RemoveOffset()
	sq = sq.Join("(SELECT rowid as _rid, row_number() OVER () AS _rn FROM (?)) AS _ranked"+
		" ON "+r.tableName+".rowid = _ranked._rid", rowidQuery)
	return sq.OrderBy("_ranked._rn")
}

// mbidExpr matches the rows that carry mbid in any of mbidFields. It unions one lookup per column: with an OR, SQLite
// drops the indexes when one column holds the same value on most rows, and then walks the sort index instead.
func mbidExpr(tableName SQL, mbid string, mbidFields ...SQL) Sqlizer {
	if uuid.Validate(mbid) != nil || len(mbidFields) == 0 {
		return nil
	}
	mbid = strings.ToLower(mbid)
	lookups := make([]any, len(mbidFields))
	for i, mbidField := range mbidFields {
		lookups[i] = Select("rowid").From(tableName).Where(Eq{mbidField: mbid})
	}
	return Expr(tableName+".rowid IN ("+Join(slices.Repeat([]SQL{"?"}, len(lookups)), " UNION ")+")", lookups...)
}

// criteriaSearch is the text search of a criteria query: its match and its relevance order.
type criteriaSearch struct {
	match Sqlizer
	rank  func(SelectBuilder) SelectBuilder // set when FTS ranks the matches: joins what order reads
	order SQL
}

// newSearch matches q as search3 does, but runs a one-letter q too.
func (e criteriaEntity) newSearch(q string) *criteriaSearch {
	q = criteria.SearchText(q)
	if q == "" {
		return nil
	}
	if cond := mbidExpr(e.table, q, e.search.MBIDFields...); cond != nil {
		return &criteriaSearch{match: cond, order: e.searchOrder()}
	}
	strategy := getSearchStrategy(e.table, q)
	if fts, ok := strategy.(*ftsSearch); ok {
		if e.grouped {
			return &criteriaSearch{match: fts, rank: fts.rankCTE, order: "search_rank.rank"}
		}
		return &criteriaSearch{match: fts, rank: fts.rankJoin, order: fts.rankExpr}
	}
	if strategy == nil {
		return &criteriaSearch{match: Expr("1 = 0"), order: e.searchOrder()}
	}
	return &criteriaSearch{match: strategy, order: e.searchOrder()}
}

// searchOrder is search3's order for the matches FTS does not rank.
func (e criteriaEntity) searchOrder() SQL {
	orders := make([]SQL, len(e.search.OrderBy))
	for i, ob := range e.search.OrderBy {
		orders[i] = cmp.Or(qualifyOrderBy(e.table, ob), ob)
	}
	return Join(orders, ", ")
}

// withSearch adds the search's match, with its FTS rank only when the order needs it: bm25 costs more than the match.
func (c smartPlaylistCriteria) withSearch(sq SelectBuilder, rank bool) SelectBuilder {
	switch {
	case c.search == nil:
		return sq
	case rank && c.search.rank != nil:
		return c.search.rank(sq)
	}
	return sq.Where(c.search.match)
}

// ranked reports whether the order uses the search's relevance.
func ranked(fields []criteria.SortField) bool {
	return slices.ContainsFunc(fields, func(f criteria.SortField) bool { return f.Field == criteria.RelevanceSort })
}

// rowidPage loads the rows of page from ordered, which sorts them again. Only the matching query can rank by
// relevance, so a relevance page keeps its own order instead, joined to unordered.
func (r sqlRepository) rowidPage(unordered, ordered, page SelectBuilder, fields []criteria.SortField) SelectBuilder {
	if ranked(fields) {
		return r.joinRowidPage(unordered, page)
	}
	return ordered.Where(Expr(r.tableName+".rowid IN (?)", page))
}
