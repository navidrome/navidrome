package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
)

type artistQuery struct {
	smartPlaylistCriteria
	base       SelectBuilder
	roles      []string
	without    Or
	unfiltered Sqlizer
}

func (r *artistRepository) artistQuery(ctx context.Context, c criteria.Criteria) (artistQuery, error) {
	q := artistQuery{
		smartPlaylistCriteria: newSmartPlaylistCriteria(c, withCriteriaEntity(artistEntity)),
		base:                  r.applyLibraryFilterToArtistQuery(ctx, r.newSelect(ctx)).GroupBy("artist.id"),
	}
	if c.HideUnknownArtist {
		q.base = q.base.Where(And{NotEq{"artist.id": consts.UnknownArtistID}, NotEq{"artist.name": consts.UnknownArtist}})
	}
	if !q.names("artistrole") && !q.names("library_id") {
		return q, nil
	}
	if err := q.splitScope(); err != nil {
		return q, err
	}
	err := q.applyRoles()
	return q, err
}

func (q *artistQuery) splitScope() error {
	groups, ok := q.Expression.(criteria.All)
	if !ok {
		groups = criteria.All{q.Expression}
	}
	var rest criteria.All
	for _, group := range groups {
		terms, ok := group.(criteria.Any)
		if !ok {
			terms = criteria.Any{group}
		}
		switch {
		case artistFilterGroup(terms, "library_id"):
			cond, err := q.exprSQL(group)
			if err != nil {
				return err
			}
			q.base = q.base.Where(cond)
		case artistFilterGroup(terms, "artistrole"):
			for _, term := range terms {
				roles := restValues(criteria.Fields(term)["artistrole"])
				for _, name := range roles {
					if role := model.RoleFromString(name); role == model.RoleInvalid || role == model.RoleMainCredit {
						return fmt.Errorf("invalid artist role: %q", name)
					}
				}
				switch term.(type) {
				case criteria.Is:
					q.roles = append(q.roles, roles...)
				case criteria.IsNot:
					q.without = append(q.without, Expr("max(?) = 0", hasArtistRole(roles)))
				default:
					return fmt.Errorf("unsupported artist role filter %T", term)
				}
			}
		default:
			rest = append(rest, group)
		}
	}
	q.Expression = rest
	return nil
}

func artistFilterGroup(terms criteria.Any, field string) bool {
	for _, term := range terms {
		fields := criteria.Fields(term)
		if _, ok := fields[field]; !ok || len(fields) != 1 {
			return false
		}
	}
	return len(terms) > 0
}

func hasArtistRole(roles []string) Or {
	var matches Or
	for _, role := range roles {
		matches = append(matches, roleFilter("", role))
	}
	return matches
}

func artistRoleOrder(filter SQL) SQL {
	return `min((select min(case key when 'albumartist' then 'releaseartist' else key end)
		from json_each(library_artist.stats) where key not in ('total', 'maincredit')` + filter + "))"
}

func (q *artistQuery) applyRoles() error {
	if len(q.roles) == 0 {
		if len(q.without) > 0 {
			q.base = q.base.Having(q.without)
		}
		return nil
	}

	slices.Sort(q.roles)
	q.roles = slices.Compact(q.roles)
	q.entity.fields = maps.Clone(q.entity.fields)
	matches := hasArtistRole(q.roles)
	var unfiltered SQL
	if len(q.without) > 0 {
		// A satisfied negative alternative selects all credits in the artist's selected libraries.
		q.unfiltered = q.base.Columns("artist.id").Having(q.without)
		q.base = q.base.LeftJoin("unfiltered ON unfiltered.id = artist.id")
		unfiltered = " OR unfiltered.id IS NOT NULL"
		matches = append(matches, Expr("unfiltered.id IS NOT NULL"))
	}
	q.base = q.base.Where(matches)
	if key := q.statsKey(); key != "" {
		role, err := Ident(key)
		if err != nil {
			return err
		}
		q.entity.fields["artistsongcount"] = smartPlaylistField{expr: artistSongCount(role)}
		q.entity.fields["artistalbumcount"] = smartPlaylistField{expr: artistAlbumCount(role)}
		order := SQL("min(1)")
		if key == model.RoleMainCredit.String() {
			order = artistRoleOrder(" AND key IN ('artist','albumartist')")
		}
		q.entity.fields["artistrole"] = smartPlaylistField{order: order}
		return nil
	}

	roles, err := json.Marshal(q.roles)
	if err != nil {
		return err
	}
	q.base = q.base.With("selected_roles(role) AS (SELECT value FROM json_each(?))", string(roles))
	q.entity.fields["artistrole"] = smartPlaylistField{order: artistRoleOrder(" AND (key IN selected_roles" + unfiltered + ")")}
	q.entity.fields["artistsongcount"] = smartPlaylistField{expr: "sum(" + q.roleCount("m", "mfa.media_file_id") + ")"}
	q.entity.fields["artistalbumcount"] = smartPlaylistField{expr: namedAlbumCount(q.roleCount("a", "mf.album_id"))}
	return nil
}

func (q artistQuery) roleCount(stat, column SQL) SQL {
	// Only libraries with multiple matching roles need a distinct count across overlapping credits.
	count := `coalesce((SELECT max(json_extract(value, '$.` + stat + `'))
		FROM json_each(library_artist.stats) WHERE key IN selected_roles HAVING count(*) = 1),
		(SELECT count(DISTINCT ` + column + `) FROM media_file_artists mfa
		 JOIN media_file mf ON mf.id = mfa.media_file_id
		 WHERE mfa.artist_id = library_artist.artist_id AND mf.library_id = library_artist.library_id
		 AND mfa.role IN selected_roles))`
	if q.unfiltered != nil {
		count = "CASE WHEN unfiltered.id IS NOT NULL THEN coalesce(json_extract(library_artist.stats, '$.total." + stat + "'), 0) ELSE " + count + " END"
	}
	return count
}

func (q artistQuery) withRoleScope(sq SelectBuilder) SelectBuilder {
	if q.unfiltered != nil {
		return sq.With("unfiltered AS MATERIALIZED (?)", q.unfiltered)
	}
	return sq
}

func (q artistQuery) statsKey() string {
	switch {
	case len(q.roles) == 0:
		return "total"
	case len(q.without) != 0:
		return ""
	case len(q.roles) == 1:
		return q.roles[0]
	case slices.Equal(q.roles, []string{"albumartist", "artist"}):
		return model.RoleMainCredit.String()
	}
	return ""
}
