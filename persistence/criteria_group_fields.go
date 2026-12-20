package persistence

import (
	"fmt"
	"slices"

	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

func groupDescending(f criteria.GroupField) bool {
	return len(f.Order) > 0 && f.Order[0].Desc
}

func groupDirection(f criteria.GroupField) SQL {
	return gg.If[SQL](groupDescending(f), " DESC", " ASC")
}

type scalarGroup struct {
	sort, label SQL
	joins       smartPlaylistJoinType
}

func (e criteriaEntity) scalarGroup(f criteria.GroupField) (scalarGroup, error) {
	key, err := e.sortExpr(f.Name, false)
	if err != nil {
		return scalarGroup{}, err
	}
	field, ok := e.fieldFor(f.Name)
	if !ok {
		return scalarGroup{}, fmt.Errorf("unknown group field %q", f.Name)
	}
	col := scalarGroup{sort: key, label: field.expr, joins: field.joinType}
	switch f.Name {
	case "albumartist":
		col.label = e.table + ".album_artist"
	case "artist":
		col.label = e.table + ".artist"
	}
	return col, nil
}

func (col scalarGroup) valueKey(f criteria.GroupField) SQL {
	key := col.sort
	if f.NullZero {
		return "nullif(" + key + ", 0)"
	}
	switch f.Name {
	case "artist", "albumartist":
		return "CASE WHEN " + col.label + " = '" + consts.UnknownArtist + "' THEN '' ELSE lower(" + key + ") END"
	case "title", "album", "artistname":
		// The sort key may come from a mixed-case sort tag.
		return "lower(" + key + ")"
	}
	return key
}

func (q groupQuery) isIndexedTag(f criteria.GroupField) bool {
	return f.Multi && q.entity.table != "artist" && slices.Contains(indexedTagNames, model.TagName(f.Name))
}

func (q groupQuery) isParticipant(f criteria.GroupField) bool {
	_, ok := model.AllRoles[f.Name]
	return f.Multi && q.entity.table != "artist" && ok
}

func (col scalarGroup) granularityKey(f criteria.GroupField, mode criteria.GroupMode) SQL {
	expr, label := col.sort, col.label
	if f.Granularity == "letter" {
		empty := expr + " IS NULL OR " + expr + " = ''"
		if f.Name == "artist" || f.Name == "albumartist" {
			empty += " OR " + label + " = '" + consts.UnknownArtist + "'"
		}
		return "CASE WHEN " + empty + " THEN ''" +
			" WHEN " + expr + " >= 'a' COLLATE NOCASE AND " + expr + " < '{' COLLATE NOCASE THEN upper(substr(" + expr + ", 1, 1))" +
			" WHEN " + expr + " < 'a' COLLATE NOCASE THEN " + gg.If[SQL](mode == criteria.GroupIndex, "'#0'", "'#'") +
			" ELSE " + gg.If[SQL](mode == criteria.GroupIndex, "'~#'", "'#'") + " END"
	}
	if f.Granularity == "decade" && f.NullZero && !f.Timestamp {
		return "CASE WHEN " + expr + " >= 1000 THEN CAST((" + expr + " / 10) * 10 AS TEXT) ELSE '' END"
	}
	var format, length SQL
	switch f.Granularity {
	case "decade", "year":
		format, length = "%Y", "4"
	case "month":
		format, length = "%Y-%m", "7"
	case "day":
		format, length = "%Y-%m-%d", "10"
	default:
		return expr
	}
	val, empty := expr, "length("+expr+") < "+length
	if f.Timestamp {
		val = "strftime('" + format + "', CAST(" + expr + " AS REAL) / 1000.0, 'unixepoch')"
		empty = expr + " IS NULL OR " + expr + " = ''"
	}
	if f.Granularity == "decade" {
		val = "substr(" + val + ", 1, 3) || '0'"
	} else if !f.Timestamp {
		val = "substr(" + val + ", 1, " + length + ")"
	}
	return "CASE WHEN " + empty + " THEN '' ELSE " + val + " END"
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
				field: {expr: "nullif(ba.sub_role, '')"},
			}}}
			q.entity.participantFilters = true
			match, _, err := q.creditTerms(row, terms)
			return match, err
		}
	}
	return nil, nil
}
