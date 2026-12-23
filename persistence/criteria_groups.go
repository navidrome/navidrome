package persistence

import (
	"context"
	"fmt"
	"slices"

	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model/criteria"
)

func (r *mediaFileRepository) GroupsByCriteria(ctx context.Context, c criteria.Criteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	return r.listGroups(ctx, c, trackEntity, g)
}

func (r *albumRepository) GroupsByCriteria(ctx context.Context, c criteria.Criteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	return r.listGroups(ctx, c, albumEntity, g)
}

type groupQuery struct {
	smartPlaylistCriteria
	base SelectBuilder
	// matchesAll means that base lists tracks with no filter or text, but the user may not see every library.
	matchesAll bool
	// unfiltered means that base has every track, even the missing ones. Use visible to leave them out.
	unfiltered bool
}

// statsFields are the fields in the media_file_stats index.
var statsFields = []string{"codec", "duration", "size", "year"}

// visible leaves out the missing tracks. It takes the fields to read, if the query reads nothing else.
func (q groupQuery) visible(fields ...string) SelectBuilder {
	uncovered := func(field string) bool { return !slices.Contains(statsFields, field) }
	switch {
	case q.matchesAll && len(fields) > 0 && !slices.ContainsFunc(fields, uncovered):
		// SQLite uses the media_file_stats index only for this exact condition.
		return q.base.Where(Expr("NOT media_file.missing"))
	case q.unfiltered:
		// Excluding missing rows by rowid lets SQLite scan single-column covering indexes (channels, bit rate, etc.).
		return q.base.Where(Expr("media_file.rowid NOT IN (SELECT rowid FROM media_file WHERE missing = 1)"))
	}
	return q.base
}

func (r sqlRepository) listGroups(ctx context.Context, c criteria.Criteria, entity criteriaEntity, g criteria.Grouping) (criteria.GroupCursor, error) {
	var leadSort []criteria.SortField
	if g.Mode != criteria.GroupCounts {
		leadSort = leadingGroupSort(g.Field)
	}
	q, err := r.groupSource(ctx, c, entity, true, leadSort)
	if err != nil {
		return nil, err
	}
	return r.queryGroups(ctx, q, g)
}

func (r sqlRepository) groupSource(ctx context.Context, c criteria.Criteria, entity criteriaEntity, aggregate bool, leadSort []criteria.SortField) (groupQuery, error) {
	q := newSmartPlaylistCriteria(c, withCriteriaEntity(entity), withSmartPlaylistOwner(*loggedUser(ctx)))
	matchesAll := r.tableName == "media_file" && q.Text == "" && isEmptyCriteriaExpr(q.Expression)
	if aggregate && leadSort == nil && matchesAll && r.skipsLibraryFilter(ctx) {
		return groupQuery{smartPlaylistCriteria: q, base: r.newSelect(ctx), matchesAll: true, unfiltered: true}, nil
	}
	sq, err := whereCriteria(r.applyLibraryFilter(ctx, r.newSelect(ctx)), q, leadSort)
	return groupQuery{smartPlaylistCriteria: q, base: sq, matchesAll: matchesAll}, err
}

func (r *artistRepository) GroupsByCriteria(ctx context.Context, c criteria.Criteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	q, err := r.artistGroupSource(ctx, c)
	if err != nil {
		return nil, err
	}
	return r.queryGroups(ctx, q, g)
}

func (r *artistRepository) artistGroupSource(ctx context.Context, c criteria.Criteria) (groupQuery, error) {
	q, err := r.artistQuery(ctx, c)
	if err != nil {
		return groupQuery{}, err
	}
	sq, err := q.filter(q.base)
	if err != nil {
		return groupQuery{}, err
	}
	return groupQuery{smartPlaylistCriteria: q.smartPlaylistCriteria, base: q.withRoleScope(sq)}, nil
}

func isEmptyCriteriaExpr(expr criteria.Expression) bool {
	if expr == nil {
		return true
	}
	all, ok := expr.(criteria.All)
	return ok && len(all) == 0
}

// leadingGroupSort returns the group's sort only when it can use a title index.
func leadingGroupSort(f criteria.GroupField) []criteria.SortField {
	if f.Name != "title" || f.Multi {
		return nil
	}
	return []criteria.SortField{{Field: f.Name}}
}

func (q groupQuery) withJoins(sq SelectBuilder, joins smartPlaylistJoinType) SelectBuilder {
	if q.entity.table == "media_file" {
		return q.applyFilterJoins(sq, joins, q.owner.ID)
	}
	return sq
}

func (r sqlRepository) queryGroups(ctx context.Context, q groupQuery, g criteria.Grouping) (criteria.GroupCursor, error) {
	if g.Mode == criteria.GroupIndex {
		return r.queryGroupIndex(ctx, q, g.Field)
	}
	source, err := q.facetSource(g.Field)
	if err != nil {
		return nil, err
	}
	if g.Mode == criteria.GroupDistinctCount {
		return source.distinctCount().Iter[criteria.GroupRow](ctx, r.db)
	}
	grouped := source.counts()
	if g.RefSort != "" {
		refEntity := source.refEntity
		if refEntity == nil {
			return nil, fmt.Errorf("cannot order %s by %s", g.Field.Name, g.RefSort)
		}
		rc := newSmartPlaylistCriteria(criteria.Criteria{Sort: g.RefSort}, withCriteriaEntity(*refEntity))
		refOrder, err := rc.sortSQL(rc.OrderByFields())
		if err != nil {
			return nil, err
		}
		grouped = grouped.OrderBy(refOrder, refEntity.table+".rowid ASC", "agg.key ASC")
		if g.Limit > 0 {
			grouped = grouped.Columns("count(*) OVER () AS total").Limit(uint64(g.Limit)).Offset(uint64(g.Offset))
		}
		return grouped.Iter[criteria.GroupRow](ctx, r.db)
	}
	if g.Order == "" {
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

// facetSource delays reference lookups until each item has been counted once per non-empty key.
type facetSource struct {
	rows SelectBuilder
	// missing has the links of missing tracks, to subtract when rows has them too. It needs a lookup.
	missing      *SelectBuilder
	key, label   SQL
	nonEmpty     bool
	distinctItem SQL
	lookup       SQL
	args         []any
	refEntity    *criteriaEntity
}

func (s facetSource) matches(mode criteria.GroupMode) SelectBuilder {
	key := s.key
	if !s.nonEmpty {
		key = "coalesce(" + key + ", '')"
	}
	rows := s.rows.Columns(key + " AS key")
	if s.distinctItem != "" {
		rows = rows.Columns(s.distinctItem + " AS item_id")
	}
	if mode == criteria.GroupCounts && s.lookup == "" && s.label != "" {
		rows = rows.Columns("coalesce(" + s.label + ", '') AS label")
	}
	matches := Select().With("matches AS (?)", rows).From("matches")
	if !s.nonEmpty {
		matches = matches.Where(NotEq{"key": ""})
	}
	return matches
}

// visibleCounts subtracts the missing tracks from the count of each key.
func (s facetSource) visibleCounts() SelectBuilder {
	return Select("key", "sum(n) AS count").
		With("parts AS (? UNION ALL ?)",
			s.rows.Columns(s.key+" AS key", "count(*) AS n").GroupBy(s.key),
			s.missing.Columns(s.key+" AS key", "-count(*) AS n").GroupBy(s.key)).
		From("parts").GroupBy("key").Having(Expr("sum(n) > 0"))
}

// grouped returns each key once, with its count unless only the number of keys matters.
func (s facetSource) grouped(mode criteria.GroupMode) SelectBuilder {
	if s.missing != nil {
		return s.visibleCounts()
	}
	keys := s.matches(mode).Columns("key").GroupBy("key")
	switch {
	case mode == criteria.GroupDistinctCount:
		return keys
	case s.distinctItem != "":
		return keys.Columns("count(DISTINCT item_id) AS count")
	default:
		return keys.Columns("count(*) AS count")
	}
}

func (s facetSource) distinctCount() SelectBuilder {
	if s.lookup == "" {
		return s.matches(criteria.GroupDistinctCount).Columns("count(DISTINCT key) AS count")
	}
	return Select("count(*) AS count").With("agg AS (?)", s.grouped(criteria.GroupDistinctCount)).
		From("agg").Join(s.lookup, s.args...)
}

func (s facetSource) counts() SelectBuilder {
	grouped := s.grouped(criteria.GroupCounts)
	switch {
	case s.lookup != "":
		return Select("agg.key AS key", "coalesce("+s.label+", '') AS label", "agg.count AS count", "0 AS variants").
			With("agg AS (?)", grouped).From("agg").Join(s.lookup, s.args...)
	case s.label == "":
		return grouped.Columns("key AS label", "0 AS variants")
	default:
		return grouped.Columns("min(label) AS label", "min(label) != max(label) AS variants")
	}
}

func (q groupQuery) facetSource(f criteria.GroupField) (facetSource, error) {
	table := q.entity.table
	s := facetSource{rows: q.visible()}
	joins := q.expressionJoins()
	switch {
	case q.isIndexedTag(f):
		return q.tagSource(f), nil
	case q.isParticipant(f):
		filter, err := q.subRoleFilter(f.Name)
		if err != nil {
			return s, err
		}
		s.rows = q.artistLinks().
			Where(Eq{"ba.role": f.Name}).Where(NotEq{"ba.artist_id": consts.UnknownArtistID}).Where(filter)
		s.key, s.nonEmpty = "ba.artist_id", true
		s.distinctItem = table + ".rowid"
		if q.unfiltered {
			s.distinctItem = "ba." + table + "_id"
		}
		s.lookup, s.args = "artist ON artist.id = agg.key AND artist.name != ?", []any{consts.UnknownArtist}
		s.label, s.refEntity = "artist.name", &artistEntity
	case f.Multi:
		path, err := JSONPath(f.Name)
		if err != nil {
			return s, err
		}
		s.key, s.label = "json_extract(entry.value, '$.id')", "json_extract(entry.value, '$.value')"
		s.rows = s.rows.Join("json_each(" + table + ".tags, " + path + ") AS entry ON 1")
		s.distinctItem = table + ".rowid"
	case f.Name == "library_id" && table != "artist":
		s.key = table + ".library_id"
		s.lookup, s.label = "library group_library ON group_library.id = agg.key", "group_library.name"
	case f.Name == "library_id":
		s.rows = s.rows.Join("library AS group_library ON group_library.id = " + table + ".library_id")
		s.key, s.label = "group_library.id", "group_library.name"
	case f.Name == "album_id":
		s.key = "media_file.album_id"
		s.lookup, s.args = "album ON album.id = agg.key AND album.name != ?", []any{consts.UnknownAlbum}
		s.label, s.refEntity = "album.name", &albumEntity
	default:
		col, err := q.entity.scalarGroup(f)
		if err != nil {
			return s, err
		}
		joins |= col.joins
		switch {
		case f.Granularity == "" || f.Granularity == "value":
			s.key, s.label = col.valueKey(f), col.label
			s.rows = q.visible(f.Name)
			if s.key == s.label {
				s.label = ""
			}
		case f.Granularity == "decade" && f.NullZero && !f.Timestamp:
			year := col.sort
			if q.matchesAll {
				// The + stops SQLite from using the year index, which would read every full track.
				s.rows, year = q.visible(f.Name), "+"+year
			}
			s.rows = s.rows.Where(GtOrEq{year: 1000})
			s.key, s.nonEmpty = "("+col.sort+" / 10) * 10", true
		default:
			s.key = col.granularityKey(f, criteria.GroupCounts)
		}
	}
	s.rows = q.withJoins(s.rows, joins)
	return s, nil
}

// tagSource picks the links by item id, because joining the items can make SQLite look up one item for every link.
func (q groupQuery) tagSource(f criteria.GroupField) facetSource {
	table := q.entity.table
	links := Select().From(table + "_tags bt")
	linksOf := func(items SelectBuilder) SelectBuilder {
		return links.Where(Expr("bt."+table+"_id IN (?)", items.Columns(table+".id")))
	}
	s := facetSource{key: "bt.tag_id", nonEmpty: true, label: "t.tag_value",
		lookup: "tag t ON t.id = agg.key AND t.tag_name = ?", args: []any{f.Name}}
	switch {
	case q.unfiltered:
		s.rows, s.missing = links, new(linksOf(q.base.Where(Expr("media_file.missing = 1"))))
	case q.matchesAll:
		// This condition is always true. It makes SQLite read the ids in order, so it builds the list faster.
		s.rows = linksOf(q.base.Where(Expr("media_file.id >= ''")))
	default:
		s.rows = linksOf(q.withJoins(q.base, q.expressionJoins()))
	}
	return s
}

// artistLinks skips the parent table only when filters and library permissions allow every visible track.
func (q groupQuery) artistLinks() SelectBuilder {
	table := q.entity.table
	id := "ba." + table + "_id"
	links := table + "_artists ba"
	if q.unfiltered {
		return Select().From(links).Where(Expr(id + " NOT IN (SELECT id FROM media_file WHERE missing = 1)"))
	}
	return q.base.Join(links + " ON " + id + " = " + table + ".id")
}
