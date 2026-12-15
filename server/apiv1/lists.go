package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/random"
	"github.com/navidrome/navidrome/utils/str"
)

// listParams holds the query parameters every list takes.
type listParams struct {
	q, sort, seed *string
	filter, ids   *[]string
	offset, limit *int
	total         *bool
}

// listCriteria compiles a list request to criteria: its search, sort, filters, ids, page and, for a random order,
// its seed.
func (f entityFields) listCriteria(p listParams, filters ...criteria.Expression) (criteria.Criteria, error) {
	q := criteria.SearchText(gg.V(p.q))
	// One letter matches most of a library and its ranking says nothing, but one CJK character can be a whole word.
	if utf8.RuneCountInString(q) == 1 && !str.ContainsCJK(q) {
		return criteria.Criteria{}, validationFailed(ValidationError{Field: "q", Message: "q needs at least 2 characters"})
	}
	sort, err := f.parseSort(gg.V(p.sort), q != "")
	if err != nil {
		return criteria.Criteria{}, err
	}
	parsed, err := f.parseFilters(gg.V(p.filter))
	if err != nil {
		return criteria.Criteria{}, err
	}
	filters = append(parsed, filters...)
	if p.ids != nil {
		filters = append(filters, criteria.Is{"id": *p.ids})
	}
	c := criteria.Criteria{Expression: criteria.All(filters), Search: q, Sort: sort, Offset: gg.V(p.offset),
		Limit: cmp.Or(gg.V(p.limit), defaultPageSize), HideUnknownArtist: true}
	if sort == "random" {
		c.Seed = cmp.Or(gg.V(p.seed), strconv.FormatUint(random.Uint64(), 36))
	}
	return c, nil
}

// pageTotal counts the matches only when a page of n items cannot tell: when it is full, or empty past the end.
func (p listParams) pageTotal(ctx context.Context, c criteria.Criteria, n int, count func(context.Context, criteria.Criteria) (int64, error)) (*int, error) {
	if p.total != nil && !*p.total {
		return nil, nil
	}
	if n < c.Limit && (n > 0 || c.Offset == 0) {
		return new(c.Offset + n), nil
	}
	total, err := count(ctx, c)
	return new(int(total)), err
}

// includes parses the include param. library.path reveals the server's filesystem layout, so only admins get it.
func (rt *Router) includes(ctx context.Context, f entityFields, raw *[]string) (includeSet, error) {
	inc, err := f.parseIncludes(gg.V(raw))
	if err != nil {
		return nil, err
	}
	if user, _ := request.UserFrom(ctx); !user.IsAdmin && inc.has("library") {
		members := inc["library"]
		if members == nil {
			members = maps.Clone(f.extras["library"])
		}
		delete(members, "path")
		inc["library"] = members
	}
	return inc, nil
}

// mbzArtistIDs reads the MusicBrainz ids of every participant with one query, since the participant lists don't store them.
// TODO Add mbids to the participants columns
func (rt *Router) mbzArtistIDs(ctx context.Context, participants []model.Participants, inc includeSet) (map[string]string, error) {
	if !inc.asked("musicBrainz")("artistIds") {
		return nil, nil
	}
	ids := map[string]bool{}
	for _, ps := range participants {
		for _, list := range ps {
			for _, p := range list {
				ids[p.ID] = true
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	artists, err := rt.ds.Artist().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"artist.id": slices.Collect(maps.Keys(ids))}})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(artists))
	for _, a := range artists {
		if a.MbzArtistID != "" {
			out[a.ID] = a.MbzArtistID
		}
	}
	return out, nil
}
