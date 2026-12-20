package persistence

import (
	"context"
	"fmt"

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

func (r sqlRepository) listGroups(ctx context.Context, c criteria.Criteria, entity criteriaEntity, g criteria.Grouping) (criteria.GroupCursor, error) {
	q := newSmartPlaylistCriteria(c, withCriteriaEntity(entity), withSmartPlaylistOwner(*loggedUser(ctx)))
	sq, err := whereCriteria(r.applyLibraryFilter(ctx, r.newSelect(ctx)), q, q.OrderByFields())
	if err != nil {
		return nil, err
	}
	return r.projectGroups(ctx, sq, q, g)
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
	return r.projectGroups(ctx, q.withRoleScope(sq), q.smartPlaylistCriteria, g)
}

type groupColumns struct {
	key, label SQL
	order      []SQL
	joins      smartPlaylistJoinType
}

func (r sqlRepository) projectGroups(ctx context.Context, sq SelectBuilder, q smartPlaylistCriteria, g criteria.Grouping) (criteria.GroupCursor, error) {
	ordered := !g.Counts && !g.Stats
	joins := q.expressionJoins()
	if ordered {
		sq = sq.Columns(r.tableName + ".id AS id")
		joins = q.requiredJoins()
	}
	for i, field := range g.Fields {
		var col groupColumns
		var err error
		sq, col, err = q.groupColumns(sq, field)
		if err != nil {
			return nil, err
		}
		joins |= col.joins
		prefix := gg.If[SQL](i == 0, "", "sub_")
		if g.Stats {
			sq = sq.Columns(col.key + " AS amount")
		} else {
			sq = sq.Columns("coalesce("+col.key+", '') AS "+prefix+"key", "coalesce("+col.label+", '') AS "+prefix+"label")
		}
		if ordered {
			sq = sq.OrderBy(col.order...)
		}
	}
	if r.tableName == "media_file" {
		sq = q.applyFilterJoins(sq, joins, q.owner.ID)
	}
	// Artist counts and multi-valued fields already group rows in the inner query.
	switch {
	case g.Stats:
		sq = Select("coalesce(min(amount), '') AS min", "coalesce(max(amount), '') AS max", "total(amount) AS sum").
			With("matches AS (?)", sq).From("matches")
	case g.Counts:
		sq = Select("key", "min(label) AS label", "count(*) AS count", "min(label) != max(label) AS variants").
			With("matches AS (?)", sq).From("matches").GroupBy("key")
	default:
		var err error
		sq, err = q.orderPage(sq, q.OrderByFields())
		if err != nil {
			return nil, err
		}
	}
	return sq.Iter[criteria.GroupRow](ctx, r.db)
}

func (q smartPlaylistCriteria) groupColumns(sq SelectBuilder, f criteria.GroupField) (SelectBuilder, groupColumns, error) {
	e := q.entity
	var col groupColumns
	dir := gg.If[SQL](len(f.Order) > 0 && f.Order[0].Desc, " DESC", " ASC")
	switch {
	case f.Multi:
		path, err := JSONPath(f.Name)
		if err != nil {
			return sq, col, err
		}
		col.key = "json_extract(entry.value, '$.id')"
		if _, role := model.AllRoles[f.Name]; role {
			col.label = "json_extract(entry.value, '$.name')"
			sq = sq.LeftJoin("json_each("+e.table+".participants, "+path+") AS entry ON "+col.key+" != ? AND "+col.label+" != ?", consts.UnknownArtistID, consts.UnknownArtist)
			filter, err := q.subRoleFilter(f.Name)
			if err != nil {
				return sq, col, err
			}
			sq = sq.Where(filter)
		} else {
			col.label = "json_extract(entry.value, '$.value')"
			sq = sq.LeftJoin("json_each(" + e.table + ".tags, " + path + ") AS entry ON 1")
		}
		// A performer may have several credits on the same item.
		sq = sq.GroupBy(e.table+".id", col.key)
		col.order = []SQL{col.label + " COLLATE NOCASE" + dir, col.key + dir}
	case f.Name == "library_id":
		sq = sq.Join("library AS group_library ON group_library.id = " + e.table + ".library_id")
		col.key, col.label = "group_library.id", "group_library.name"
		col.order = []SQL{col.label + " COLLATE NOCASE" + dir, col.key + dir}
	case f.Name == "album_id":
		col.key = namedAlbumValue("media_file.album_id")
		col.label = "media_file.album"
		for _, sf := range f.Order {
			order, err := e.sortExpr(sf.Field, false)
			if err != nil {
				return sq, col, err
			}
			col.joins |= e.fieldJoinType(sf.Field)
			dir = gg.If[SQL](sf.Desc, " DESC", " ASC")
			col.order = append(col.order, order+dir)
		}
		col.order = append(col.order, col.key+dir)
	default:
		key, err := e.sortExpr(f.Name, false)
		if err != nil {
			return sq, col, err
		}
		field, ok := e.fieldFor(f.Name)
		if !ok {
			return sq, col, fmt.Errorf("unknown group field %q", f.Name)
		}
		col.key, col.label, col.joins = key, field.expr, field.joinType
		switch f.Name {
		case "albumartist":
			col.label = e.table + ".album_artist"
		case "artist":
			col.label = e.table + ".artist"
		}
		switch f.Name {
		case "artist", "albumartist", "title", "album", "artistname":
			// The sort key may come from a mixed-case sort tag.
			col.key = "lower(" + key + ")"
		}
		if f.NullZero {
			col.key = "nullif(" + key + ", 0)"
		}
		col.order = []SQL{key + dir}
	}
	return sq, col, nil
}

// subRoleFilter keeps a matching item's other instruments out of performer buckets.
func (q smartPlaylistCriteria) subRoleFilter(role string) (Sqlizer, error) {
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
				field: {expr: "nullif(json_extract(entry.value, '$.subRole'), '')"},
			}}}
			q.entity.participantFilters = true
			match, _, err := q.creditTerms(row, terms)
			return match, err
		}
	}
	return nil, nil
}
