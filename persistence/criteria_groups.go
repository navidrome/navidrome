package persistence

import (
	"context"
	"fmt"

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
	base       SelectBuilder
	unfiltered bool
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
	var sq SelectBuilder
	var err error
	unfiltered := aggregate && leadSort == nil && r.tableName == "media_file" &&
		q.Text == "" && isEmptyCriteriaExpr(q.Expression) && r.skipsLibraryFilter(ctx)
	if unfiltered {
		// Excluding missing rows by rowid lets SQLite scan single-column covering indexes (year, duration, etc.).
		sq = r.newSelect(ctx).Where(Expr("media_file.rowid NOT IN (SELECT rowid FROM media_file WHERE missing = 1)"))
	} else {
		sq, err = whereCriteria(r.applyLibraryFilter(ctx, r.newSelect(ctx)), q, leadSort)
	}
	return groupQuery{smartPlaylistCriteria: q, base: sq, unfiltered: unfiltered}, err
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
	rows         SelectBuilder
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

func (s facetSource) distinctCount() SelectBuilder {
	matches := s.matches(criteria.GroupDistinctCount)
	if s.lookup == "" {
		return matches.Columns("count(DISTINCT key) AS count")
	}
	keys := matches.Columns("key").GroupBy("key")
	return Select("count(*) AS count").With("agg AS (?)", keys).From("agg").Join(s.lookup, s.args...)
}

func (s facetSource) counts() SelectBuilder {
	grouped := s.matches(criteria.GroupCounts).Columns("key").GroupBy("key")
	count := SQL("count(*) AS count")
	if s.distinctItem != "" {
		count = "count(DISTINCT item_id) AS count"
	}
	switch {
	case s.lookup != "":
		return Select("agg.key AS key", "coalesce("+s.label+", '') AS label", "agg.count AS count", "0 AS variants").
			With("agg AS (?)", grouped.Columns(count)).From("agg").Join(s.lookup, s.args...)
	case s.label == "":
		return grouped.Columns("key AS label", count, "0 AS variants")
	default:
		return grouped.Columns("min(label) AS label", count, "min(label) != max(label) AS variants")
	}
}

func (q groupQuery) facetSource(f criteria.GroupField) (facetSource, error) {
	table := q.entity.table
	s := facetSource{rows: q.base}
	joins := q.expressionJoins()
	switch {
	case q.isIndexedTag(f):
		s.rows = q.groupLinks("_tags", "bt")
		s.key, s.nonEmpty = "bt.tag_id", q.unfiltered
		s.lookup, s.args = "tag t ON t.id = agg.key AND t.tag_name = ?", []any{f.Name}
		s.label = "t.tag_value"
	case q.isParticipant(f):
		filter, err := q.subRoleFilter(f.Name)
		if err != nil {
			return s, err
		}
		s.rows = q.groupLinks("_artists", "ba").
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
		case f.Granularity == "decade" && f.NullZero && !f.Timestamp:
			s.rows = s.rows.Where(GtOrEq{col.sort: 1000})
			s.key, s.nonEmpty = "("+col.sort+" / 10) * 10", true
		default:
			s.key = col.granularityKey(f, criteria.GroupCounts)
		}
	}
	s.rows = q.withJoins(s.rows, joins)
	return s, nil
}

// groupLinks skips the parent table only when filters and library permissions allow every visible track.
func (q groupQuery) groupLinks(suffix, alias SQL) SelectBuilder {
	table := q.entity.table
	id := alias + "." + table + "_id"
	links := table + suffix + " " + alias
	if q.unfiltered {
		return Select().From(links).Where(Expr(id + " NOT IN (SELECT id FROM media_file WHERE missing = 1)"))
	}
	return q.base.Join(links + " ON " + id + " = " + table + ".id")
}
