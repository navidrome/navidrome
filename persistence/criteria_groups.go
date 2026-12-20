package persistence

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

func (r *mediaFileRepository) GroupsByCriteria(ctx context.Context, c criteria.Criteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	return r.listGroups(ctx, c, trackEntity, g)
}

func (r *albumRepository) GroupsByCriteria(ctx context.Context, c criteria.Criteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	return r.listGroups(ctx, c, albumEntity, g)
}

type groupQuery struct {
	smartPlaylistCriteria
	unfiltered bool
}

func (r sqlRepository) listGroups(ctx context.Context, c criteria.Criteria, entity criteriaEntity, g criteria.Grouping) (criteria.GroupCursor, error) {
	q := newSmartPlaylistCriteria(c, withCriteriaEntity(entity), withSmartPlaylistOwner(*loggedUser(ctx)))
	leadSort := leadingGroupSort(q, g)
	usesTitleIndex := len(leadSort) > 0 && leadSort[0].Field == "title"
	var sq SelectBuilder
	var err error
	unfiltered := g.Mode != criteria.GroupRows && !usesTitleIndex && r.tableName == "media_file" && r.unfilteredVisible(ctx, q)
	if unfiltered {
		// Excluding missing rows by rowid lets SQLite scan single-column covering indexes (year, duration, etc.).
		sq = r.newSelect(ctx).Where(Expr("media_file.rowid NOT IN (SELECT rowid FROM media_file WHERE missing = 1)"))
	} else {
		sq, err = whereCriteria(r.applyLibraryFilter(ctx, r.newSelect(ctx)), q, leadSort)
		if err != nil {
			return nil, err
		}
	}
	return r.projectGroups(ctx, sq, groupQuery{smartPlaylistCriteria: q, unfiltered: unfiltered}, g)
}

func (r *artistRepository) GroupsByCriteria(ctx context.Context, c criteria.Criteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	q, err := r.artistQuery(ctx, c)
	if err != nil {
		return nil, err
	}
	sq, err := q.filter(q.base)
	if err != nil {
		return nil, err
	}
	return r.projectGroups(ctx, q.withRoleScope(sq), groupQuery{smartPlaylistCriteria: q.smartPlaylistCriteria}, g)
}

func (r sqlRepository) unfilteredVisible(ctx context.Context, q smartPlaylistCriteria) bool {
	if q.Text != "" || !isEmptyCriteriaExpr(q.Expression) {
		return false
	}
	user := loggedUser(ctx)
	if user.IsAdmin || user.ID == invalidUserId {
		return true
	}
	visible, err := r.visibleLibraryIDs(ctx)
	return err == nil && r.userSeesAllLibraries(ctx, visible)
}

func isEmptyCriteriaExpr(expr criteria.Expression) bool {
	if expr == nil {
		return true
	}
	all, ok := expr.(criteria.All)
	return ok && len(all) == 0
}

// leadingGroupSort returns the effective sort only when the query's leading order matches a title index.
func leadingGroupSort(q smartPlaylistCriteria, g criteria.Grouping) []criteria.SortField {
	if g.Mode == criteria.GroupCounts || g.Mode == criteria.GroupStats {
		return nil
	}
	if len(g.Fields) == 0 {
		return q.OrderByFields()
	}
	f := g.Fields[0]
	if f.Name != "title" || f.Multi {
		return nil
	}
	return []criteria.SortField{{Field: f.Name}}
}

type groupColumns struct {
	key, label   SQL
	ordExpr      SQL
	order        []SQL
	joins        smartPlaylistJoinType
	distinctItem SQL
	matchCol     SQL
	deferredJoin SQL
	deferredArgs []any
	refEntity    *criteriaEntity
	sqlGran      bool
	nonEmptyKey  bool
}

func (r sqlRepository) projectGroups(ctx context.Context, sq SelectBuilder, q groupQuery, g criteria.Grouping) (criteria.GroupCursor, error) {
	if g.Mode == criteria.GroupStats {
		return r.queryStats(ctx, sq, q, g.Fields)
	}
	if g.Mode != criteria.GroupRows {
		return r.queryAggregatedGroups(ctx, sq, q, g)
	}
	joins := q.requiredJoins()
	sq = sq.Columns(r.tableName + ".id AS id")
	var orders []SQL
	for i, field := range g.Fields {
		var col groupColumns
		var err error
		sq, col, err = q.groupColumns(sq, field, criteria.GroupRows)
		if err != nil {
			return nil, err
		}
		joins |= col.joins
		prefix := gg.If[SQL](i == 0, "", "sub_")
		sq = sq.Columns("coalesce("+col.key+", '') AS "+prefix+"key", "coalesce("+col.label+", '') AS "+prefix+"label")
		orders = append(orders, col.order...)
	}
	if r.tableName == "media_file" {
		sq = q.applyFilterJoins(sq, joins, q.owner.ID)
	}
	sq, err := orderGroupPage(sq, q.smartPlaylistCriteria, orders)
	if err != nil {
		return nil, err
	}
	if g.Limit > 0 {
		sq = sq.Limit(uint64(g.Limit)).Offset(uint64(g.Offset))
	}
	return sq.Iter[criteria.GroupRow](ctx, r.db)
}

// orderGroupPage combines group orders with the list page sort, dropping adjacent duplicates.
func orderGroupPage(sq SelectBuilder, q smartPlaylistCriteria, prefix []SQL) (SelectBuilder, error) {
	prev := ""
	add := func(term SQL) {
		norm := strings.ToLower(strings.TrimSpace(string(term)))
		if norm == "" || norm == prev {
			return
		}
		prev = norm
		sq = sq.OrderBy(term)
	}
	for _, term := range prefix {
		add(term)
	}
	fields := q.OrderByFields()
	if q.Seed != "" && len(fields) == 1 && fields[0].Field == "random" {
		sq = sq.OrderByClause("SEEDHASH(?, "+q.entity.table+".id)", q.Seed)
	} else {
		order, err := q.sortSQL(fields)
		if err != nil {
			return sq, err
		}
		for _, part := range Split(order, ',') {
			add(part)
		}
	}
	return sq.OrderBy(q.entity.table + ".rowid asc"), nil
}

// queryStats computes count and min/max/sum for all requested stat fields in one scan.
func (r sqlRepository) queryStats(ctx context.Context, sq SelectBuilder, q groupQuery, fields []criteria.GroupField) (criteria.GroupCursor, error) {
	joins := q.expressionJoins()
	for i, field := range fields {
		var col groupColumns
		var err error
		sq, col, err = q.groupColumns(sq, field, criteria.GroupStats)
		if err != nil {
			return nil, err
		}
		joins |= col.joins
		sq = sq.Columns(col.key + " AS v" + Int(i))
	}
	if r.tableName == "media_file" {
		sq = q.applyFilterJoins(sq, joins, q.owner.ID)
	}
	outer := Select("count(*)").With("matches AS (?)", sq).From("matches")
	for i := range fields {
		v := "v" + Int(i)
		outer = outer.Columns("coalesce(min("+v+"), '')", "coalesce(max("+v+"), '')", "total("+v+")")
	}
	query, args, err := outer.ToSQL()
	if err != nil {
		return nil, err
	}
	var count int
	result := make([]criteria.GroupRow, len(fields))
	dest := []any{&count}
	for i, field := range fields {
		row := &result[i]
		row.Key = field.Name
		dest = append(dest, &row.Min, &row.Max, &row.Sum)
	}
	rows, err := r.db.QueryContext(ctx, string(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return func(yield func(criteria.GroupRow, error) bool) {
		for _, row := range result {
			row.Count = count
			if !yield(row, nil) {
				return
			}
		}
	}, nil
}

func (r sqlRepository) queryAggregatedGroups(ctx context.Context, sq SelectBuilder, q groupQuery, g criteria.Grouping) (criteria.GroupCursor, error) {
	field := g.Fields[0]
	sq, col, err := q.groupColumns(sq, field, g.Mode)
	if err != nil {
		return nil, err
	}
	if r.tableName == "media_file" {
		sq = q.applyFilterJoins(sq, q.expressionJoins()|col.joins, q.owner.ID)
	}
	key := gg.If(col.nonEmptyKey, col.key, "coalesce("+col.key+", '')")
	sq = sq.Columns(key + " AS key")
	if len(g.Keys) > 0 {
		sq = sq.Where(Eq{cmp.Or(col.matchCol, col.key): g.Keys})
	}
	count := SQL("count(*)")
	if col.distinctItem != "" {
		sq = sq.Columns(col.distinctItem + " AS item_id")
		count = "count(DISTINCT item_id)"
	}
	if col.deferredJoin == "" && !col.sqlGran && g.Mode != criteria.GroupDistinctCount {
		sq = sq.Columns("coalesce(" + cmp.Or(col.label, "''") + ", '') AS label")
	}
	if g.Mode == criteria.GroupIndex && !col.sqlGran {
		sq = sq.Columns(cmp.Or(col.ordExpr, col.key) + " AS ord")
	}

	matches := Select().With("matches AS (?)", sq).From("matches")
	if !col.nonEmptyKey && g.Mode != criteria.GroupIndex {
		matches = matches.Where(NotEq{"key": ""})
	}
	if g.Mode == criteria.GroupDistinctCount && col.deferredJoin == "" {
		return matches.Columns("count(DISTINCT key) AS count").Iter[criteria.GroupRow](ctx, r.db)
	}
	grouped := matches.Columns("key").GroupBy("key")
	if col.deferredJoin != "" {
		if g.Mode == criteria.GroupDistinctCount {
			return Select("count(*) AS count").With("agg AS (?)", grouped).From("agg").
				Join(col.deferredJoin, col.deferredArgs...).Iter[criteria.GroupRow](ctx, r.db)
		}
		grouped = Select("agg.key AS key", "coalesce("+col.label+", '') AS label", "agg.count AS count", "0 AS variants").
			With("agg AS (?)", grouped.Columns(count+" AS count")).From("agg").Join(col.deferredJoin, col.deferredArgs...)
	} else if col.sqlGran {
		// Letter and period labels are derived from the key after SQL has paged the buckets.
		grouped = grouped.Columns("key AS label", count+" AS count", "0 AS variants")
	} else {
		grouped = grouped.Columns("min(label) AS label", count+" AS count", "min(label) != max(label) AS variants")
	}
	if g.Mode == criteria.GroupIndex {
		dir := groupDirection(field)
		if !col.sqlGran {
			grouped = grouped.OrderBy("min(ord)" + dir)
		}
		return grouped.OrderBy("key" + dir).Iter[criteria.GroupRow](ctx, r.db)
	}
	return r.finishFacetQuery(ctx, grouped, field, g, col.refEntity)
}

func (r sqlRepository) finishFacetQuery(ctx context.Context, grouped SelectBuilder, field criteria.GroupField, g criteria.Grouping, refEntity *criteriaEntity) (criteria.GroupCursor, error) {
	if g.Order == "" {
		return grouped.Iter[criteria.GroupRow](ctx, r.db)
	}
	if g.Order == "ref" {
		if refEntity == nil {
			return nil, fmt.Errorf("cannot order %s by ref", field.Name)
		}
		rc := newSmartPlaylistCriteria(criteria.Criteria{Sort: g.RefSort}, withCriteriaEntity(*refEntity))
		refOrder, err := rc.sortSQL(rc.OrderByFields())
		if err != nil {
			return nil, err
		}
		if g.Limit > 0 {
			grouped = grouped.Columns("count(*) OVER () AS total")
		}
		grouped = grouped.OrderBy(refOrder, refEntity.table+".rowid ASC", "agg.key ASC")
		if g.Limit > 0 {
			grouped = grouped.Limit(uint64(g.Limit)).Offset(uint64(g.Offset))
		}
		return grouped.Iter[criteria.GroupRow](ctx, r.db)
	}
	orderSQL := facetOrderSQL(g.Order)
	if g.Limit > 0 {
		out := Select("key", "label", "count", "variants", "(SELECT count(*) FROM grouped) AS total").
			With("grouped AS MATERIALIZED (?)", grouped).From("grouped").
			OrderBy(orderSQL).Limit(uint64(g.Limit)).Offset(uint64(g.Offset))
		return out.Iter[criteria.GroupRow](ctx, r.db)
	}
	return grouped.OrderBy(orderSQL).Iter[criteria.GroupRow](ctx, r.db)
}

func facetOrderSQL(order string) SQL {
	switch order {
	case "count":
		return "count ASC, label COLLATE NOCASE ASC, key ASC"
	case "label":
		return "label COLLATE NOCASE ASC, key ASC"
	case "-label":
		return "label COLLATE NOCASE DESC, key ASC"
	default:
		return "count DESC, label COLLATE NOCASE ASC, key ASC"
	}
}

func groupDirection(f criteria.GroupField) SQL {
	return gg.If[SQL](len(f.Order) > 0 && f.Order[0].Desc, " DESC", " ASC")
}

func (q groupQuery) groupColumns(sq SelectBuilder, f criteria.GroupField, mode criteria.GroupMode) (SelectBuilder, groupColumns, error) {
	dir := groupDirection(f)
	agg := mode != criteria.GroupRows
	switch {
	case f.Multi:
		return q.multiGroupColumns(sq, f, agg, dir)
	case f.Name == "library_id":
		sq, col := q.libraryGroupColumns(sq, agg, dir)
		return sq, col, nil
	case f.Name == "album_id":
		return q.albumGroupColumns(sq, f, agg, dir)
	default:
		return q.scalarGroupColumns(sq, f, agg, mode == criteria.GroupIndex, dir)
	}
}

// groupLinks skips the parent table only when filters and library permissions allow every visible track.
func (q groupQuery) groupLinks(sq SelectBuilder, suffix, alias SQL) SelectBuilder {
	table := q.entity.table
	id := alias + "." + table + "_id"
	links := table + suffix + " " + alias
	if q.unfiltered {
		return Select().From(links).Where(Expr(id + " NOT IN (SELECT id FROM media_file WHERE missing = 1)"))
	}
	return sq.Join(links + " ON " + id + " = " + table + ".id")
}

func (q groupQuery) multiGroupColumns(sq SelectBuilder, f criteria.GroupField, agg bool, dir SQL) (SelectBuilder, groupColumns, error) {
	e := q.entity
	var col groupColumns
	switch {
	case e.table != "artist" && slices.Contains(indexedTagNames, model.TagName(f.Name)):
		if agg {
			sq = q.groupLinks(sq, "_tags", "bt")
			col.key, col.nonEmptyKey = "bt.tag_id", q.unfiltered
			col.deferredJoin, col.deferredArgs, col.label = "tag t ON t.id = agg.key AND t.tag_name = ?", []any{f.Name}, "t.tag_value"
		} else {
			sq = sq.LeftJoin(e.table + "_tags bt ON bt." + e.table + "_id = " + e.table + ".id").
				LeftJoin("tag t ON t.id = bt.tag_id")
			col.key, col.label = "bt.tag_id", "t.tag_value"
			col.order = []SQL{"t.tag_value COLLATE NOCASE" + dir, "bt.tag_id" + dir}
		}
	case e.table != "artist" && isParticipantRole(f.Name):
		filter, err := q.subRoleFilter(f.Name, "nullif(ba.sub_role, '')")
		if err != nil {
			return sq, col, err
		}
		if agg {
			sq = q.groupLinks(sq, "_artists", "ba").
				Where(Eq{"ba.role": f.Name}).Where(NotEq{"ba.artist_id": consts.UnknownArtistID}).Where(filter)
			col.key, col.nonEmptyKey = "ba.artist_id", true
			col.distinctItem = gg.If(q.unfiltered, "ba."+e.table+"_id", e.table+".rowid")
			col.deferredJoin, col.deferredArgs, col.label, col.refEntity = "artist ON artist.id = agg.key AND artist.name != ?", []any{consts.UnknownArtist}, "artist.name", &artistEntity
		} else {
			joinCond := e.table + "_artists ba ON ba." + e.table + "_id = " + e.table + ".id AND ba.role = ? AND ba.artist_id != ?"
			if filter == nil {
				joinCond += " AND (ba.sub_role = '' OR NOT EXISTS (SELECT 1 FROM " + e.table + "_artists d" +
					" WHERE d.artist_id = ba.artist_id AND d." + e.table + "_id = ba." + e.table + "_id AND d.role = ba.role AND d.sub_role < ba.sub_role))"
			}
			// Exclude hidden credits before the outer join can turn them into extra empty sections.
			joinCond += " AND ba.artist_id NOT IN (SELECT id FROM artist WHERE name = ?)"
			sq = sq.LeftJoin(joinCond, f.Name, consts.UnknownArtistID, consts.UnknownArtist).
				LeftJoin("artist a ON a.id = ba.artist_id")
			if filter != nil {
				sq = sq.Where(filter).GroupBy(e.table+".id", "a.id")
			}
			col.key, col.label = "a.id", "a.name"
			col.order = []SQL{"a.name COLLATE NOCASE" + dir, "a.id" + dir}
		}
	default:
		path, err := JSONPath(f.Name)
		if err != nil {
			return sq, col, err
		}
		col.key, col.label = "json_extract(entry.value, '$.id')", "json_extract(entry.value, '$.value')"
		if agg {
			sq = sq.Join("json_each(" + e.table + ".tags, " + path + ") AS entry ON 1")
			col.distinctItem = e.table + ".rowid"
		} else {
			sq = sq.LeftJoin("json_each(" + e.table + ".tags, " + path + ") AS entry ON 1")
			sq = sq.GroupBy(e.table+".id", col.key)
			col.order = []SQL{col.label + " COLLATE NOCASE" + dir, col.key + dir}
		}
	}
	return sq, col, nil
}

func (q smartPlaylistCriteria) libraryGroupColumns(sq SelectBuilder, agg bool, dir SQL) (SelectBuilder, groupColumns) {
	e := q.entity
	var col groupColumns
	if agg && e.table != "artist" {
		col.key = e.table + ".library_id"
		col.matchCol = col.key
		col.deferredJoin, col.label = "library group_library ON group_library.id = agg.key", "group_library.name"
		return sq, col
	}
	sq = sq.Join("library AS group_library ON group_library.id = " + e.table + ".library_id")
	col.key, col.label, col.ordExpr = "group_library.id", "group_library.name", "group_library.name COLLATE NOCASE"
	col.order = []SQL{col.ordExpr + dir, col.key + dir}
	return sq, col
}

func (q smartPlaylistCriteria) albumGroupColumns(sq SelectBuilder, f criteria.GroupField, agg bool, dir SQL) (SelectBuilder, groupColumns, error) {
	var col groupColumns
	if agg {
		col.key, col.matchCol = "media_file.album_id", "media_file.album_id"
		col.deferredJoin, col.deferredArgs, col.label, col.refEntity = "album ON album.id = agg.key AND album.name != ?", []any{consts.UnknownAlbum}, "album.name", &albumEntity
		return sq, col, nil
	}
	col.key, col.label = namedAlbumValue("media_file.album_id"), "media_file.album"
	for _, sf := range f.Order {
		order, err := q.entity.sortExpr(sf.Field, false)
		if err != nil {
			return sq, col, err
		}
		col.joins |= q.entity.fieldJoinType(sf.Field)
		dir = gg.If[SQL](sf.Desc, " DESC", " ASC")
		col.order = append(col.order, order+dir)
	}
	// Ordering by raw album_id after order_album_name matches media_file_album_sort while keeping unknown albums adjacent.
	tieKey := col.key
	if len(f.Order) == 1 && f.Order[0].Field == "album" {
		tieKey = "media_file.album_id"
	}
	col.order = append(col.order, tieKey+dir)
	return sq, col, nil
}

func (q smartPlaylistCriteria) scalarGroupColumns(sq SelectBuilder, f criteria.GroupField, agg, forIndex bool, dir SQL) (SelectBuilder, groupColumns, error) {
	e := q.entity
	var col groupColumns
	key, err := e.sortExpr(f.Name, false)
	if err != nil {
		return sq, col, err
	}
	field, ok := e.fieldFor(f.Name)
	if !ok {
		return sq, col, fmt.Errorf("unknown group field %q", f.Name)
	}
	col.key, col.label, col.ordExpr, col.joins = key, field.expr, key, field.joinType
	switch f.Name {
	case "albumartist":
		col.label = e.table + ".album_artist"
	case "artist":
		col.label = e.table + ".artist"
	}
	if f.NullZero {
		col.key = "nullif(" + key + ", 0)"
		if agg {
			col.matchCol = key
		}
	} else if agg && field.expr != "" && !isTextSortField(f.Name) {
		col.matchCol = field.expr
	}
	if agg && f.Granularity != "" && f.Granularity != "value" {
		if !forIndex && f.Granularity == "decade" && f.NullZero && !f.Timestamp {
			sq = sq.Where(GtOrEq{key: 1000})
			col.key, col.nonEmptyKey = "("+key+" / 10) * 10", true
		} else {
			col.key = sqlGranularityKey(key, col.label, f, forIndex)
		}
		col.sqlGran = true
	} else {
		switch f.Name {
		case "artist", "albumartist":
			col.key = "CASE WHEN " + col.label + " = '" + consts.UnknownArtist + "' THEN '' ELSE lower(" + key + ") END"
		case "title", "album", "artistname":
			// The sort key may come from a mixed-case sort tag.
			col.key = "lower(" + key + ")"
		}
	}
	col.order = []SQL{key + dir}
	return sq, col, nil
}

func isTextSortField(name string) bool {
	switch name {
	case "artist", "albumartist", "title", "album", "artistname":
		return true
	}
	return false
}

func isParticipantRole(name string) bool {
	_, ok := model.AllRoles[name]
	return ok
}

func sqlGranularityKey(expr, label SQL, f criteria.GroupField, forIndex bool) SQL {
	if f.Granularity == "letter" {
		empty := expr + " IS NULL OR " + expr + " = ''"
		if f.Name == "artist" || f.Name == "albumartist" {
			empty += " OR " + label + " = '" + consts.UnknownArtist + "'"
		}
		return "CASE WHEN " + empty + " THEN ''" +
			" WHEN " + expr + " >= 'a' COLLATE NOCASE AND " + expr + " < '{' COLLATE NOCASE THEN upper(substr(" + expr + ", 1, 1))" +
			" WHEN " + expr + " < 'a' COLLATE NOCASE THEN " + gg.If[SQL](forIndex, "'#0'", "'#'") +
			" ELSE " + gg.If[SQL](forIndex, "'~#'", "'#'") + " END"
	}
	if f.Granularity == "decade" && f.NullZero && !f.Timestamp {
		return "CASE WHEN " + expr + " >= 1000 THEN CAST((" + expr + " / 10) * 10 AS TEXT) ELSE '' END"
	}
	periodSpecs := map[string]struct {
		fmt   SQL
		chars SQL
		min   SQL
	}{
		"decade": {"%Y", "3", "4"},
		"year":   {"%Y", "4", "4"},
		"month":  {"%Y-%m", "7", "7"},
		"day":    {"%Y-%m-%d", "10", "10"},
	}
	spec, ok := periodSpecs[f.Granularity]
	if !ok {
		return expr
	}
	if f.Timestamp {
		val := "strftime('" + spec.fmt + "', CAST(" + expr + " AS REAL) / 1000.0, 'unixepoch')"
		if f.Granularity == "decade" {
			val = "substr(" + val + ", 1, 3) || '0'"
		}
		return "CASE WHEN " + expr + " IS NULL OR " + expr + " = '' THEN '' ELSE " + val + " END"
	}
	val := "substr(" + expr + ", 1, " + spec.chars + ")"
	if f.Granularity == "decade" {
		val += " || '0'"
	}
	return "CASE WHEN length(" + expr + ") < " + spec.min + " THEN '' ELSE " + val + " END"
}

// subRoleFilter keeps a matching item's other instruments out of performer buckets.
func (q smartPlaylistCriteria) subRoleFilter(role string, subRoleExpr SQL) (Sqlizer, error) {
	field := role + ".subrole"
	filters, _ := q.Expression.(criteria.All)
	for _, filter := range filters {
		credit, ok := filter.(*criteria.Credit)
		if !ok || credit.Role != role {
			continue
		}
		for _, terms := range credit.Filters {
			if len(terms) == 0 {
				continue
			}
			if _, ok := criteria.Fields(terms[0])[field]; !ok {
				continue
			}
			row := smartPlaylistCriteria{entity: criteriaEntity{columnsOnly: true, fields: map[string]smartPlaylistField{
				field: {expr: subRoleExpr},
			}}}
			q.entity.participantFilters = true
			match, _, err := q.creditTerms(row, terms)
			return match, err
		}
	}
	return nil, nil
}
