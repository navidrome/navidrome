package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/random"
)

// listParams holds the query parameters every list takes.
type listParams struct {
	q, sort, seed, index          *string
	filter, ids, sections, facets *[]string
	stats                         *[]string
	offset, limit, facetLimit     *int
	facetMode                     *FacetMode
	total                         *bool
}

// listQuery is a parsed list request.
type listQuery struct {
	criteria.Criteria
	groups      []filterGroup         // the filter param
	fixed       []criteria.Expression // ids and the handler's own filters, which facets always keep
	sections    []bucketField
	index       *bucketField
	facets      map[string]bucketField // by the field as sent
	stats       []statField
	facetLimit  int
	conjunctive bool
}

// listQuery compiles a list request: its sort, filters, ids, page, grouping blocks and, for a random order, its seed.
func (f entityFields) listQuery(p listParams, fixed ...criteria.Expression) (listQuery, error) {
	keys, err := f.parseSortKeys(gg.V(p.sort))
	if err != nil {
		return listQuery{}, err
	}
	groups, err := f.parseFilterGroups(gg.V(p.filter))
	if err != nil {
		return listQuery{}, err
	}
	sections, index, keys, err := f.grouping(p, keys)
	if err != nil {
		return listQuery{}, err
	}
	facets := make(map[string]bucketField)
	for _, raw := range gg.V(p.facets) {
		if facets[raw], err = f.parseBucketField(raw, "facets"); err != nil {
			return listQuery{}, err
		}
	}
	stats, err := f.parseStats(gg.V(p.stats))
	if err != nil {
		return listQuery{}, err
	}
	if p.ids != nil {
		fixed = append([]criteria.Expression{criteria.Is{"id": *p.ids}}, fixed...)
	}
	q := listQuery{groups: groups, fixed: fixed, sections: sections, index: index, facets: facets, stats: stats,
		facetLimit: cmp.Or(gg.V(p.facetLimit), defaultFacetLimit), conjunctive: gg.V(p.facetMode) == FacetModeConjunctive,
		Text: gg.V(p.q), Sort: f.sortString(keys), Offset: gg.V(p.offset), Limit: defaultPageSize, HideUnknownArtist: true}
	if p.limit != nil {
		q.Limit = *p.limit
	}
	if b := expansion(sections); b != nil {
		q.Expand = b.model.Field
	}
	if q.Sort == "random" {
		q.Seed = cmp.Or(gg.V(p.seed), strconv.FormatUint(random.Uint64(), 36))
	}
	q.Criteria = q.without(func(string) bool { return false })
	return q, nil
}

// without rebuilds the criteria leaving out the filter groups owns names; facets use it for disjunctive counts.
func (q listQuery) without(owns func(path string) bool) criteria.Criteria {
	all := make(criteria.All, 0, len(q.groups)+len(q.fixed))
	for _, g := range q.groups {
		if !owns(g.path) {
			all = append(all, g.expr())
		}
	}
	c := q.Criteria
	c.Expression = append(all, q.fixed...)
	return c
}

// pageItems gets the page of q, skipping the query for limit=0, which the criteria take as no limit.
func pageItems[T any](ctx context.Context, q listQuery, get func(context.Context) ([]T, error)) ([]T, error) {
	if q.Limit == 0 {
		return []T{}, nil
	}
	return get(ctx)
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
