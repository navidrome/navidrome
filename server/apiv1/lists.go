package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"

	"github.com/navidrome/navidrome/core/browse"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/random"
	"github.com/navidrome/navidrome/utils/slice"
)

// listParams holds the query parameters every list takes.
type listParams ListTracksParams

type listPage struct {
	Limit, Offset int
	Seed          string
	total         *int
	sections      *[]Section
	index         *BucketIndex
	expandedBy    *string
	facets        *map[string]Facet
	stats         *map[string]FieldStats
}

// listPlan retains public field names and types for the response.
type listPlan struct {
	query    browse.Request
	sections []bucketField
	index    *bucketField
	facets   []bucketField
}

func readList[S ~[]T, T any](ctx context.Context, f entityFields, p listParams, repo model.CriteriaRepository[S], id func(T) string) (S, listPage, error) {
	plan, err := f.listRequest(p)
	if err != nil {
		return nil, listPage{}, err
	}
	items, result, err := browse.List(ctx, repo, plan.query, id)
	if err != nil {
		return nil, listPage{}, err
	}
	return items, plan.response(f, p, result), nil
}

func (f entityFields) listRequest(p listParams) (listPlan, error) {
	var plan listPlan
	c, err := f.listCriteria(p)
	if err != nil {
		return plan, err
	}
	plan.query.Criteria, plan.query.WantTotal = c, p.wantTotal()
	if p.Sections != nil || p.Index != nil {
		if err := f.planGrouping(&plan, p); err != nil {
			return plan, err
		}
	}
	plan.query.Stats, err = f.statFields(gg.V(p.Stats))
	if err != nil {
		return plan, err
	}
	for _, raw := range gg.V(p.Facets) {
		field, err := f.bucket(raw, "facets")
		if err != nil {
			return plan, err
		}
		req, err := f.facetRequest(p, field, true)
		if err != nil {
			return plan, err
		}
		req.Order, req.Limit = "-count", cmp.Or(gg.V(p.FacetLimit), 10)
		plan.facets = append(plan.facets, field)
		plan.query.Facets = append(plan.query.Facets, req)
	}
	return plan, nil
}

func (plan listPlan) response(f entityFields, p listParams, result browse.Page) listPage {
	c := plan.query.Criteria
	page := listPage{Limit: c.Limit, Offset: c.Offset, Seed: c.Seed, total: result.Total}
	if len(plan.sections) > 0 {
		page.sections = new(slice.Map(result.Sections, plan.section))
		for _, level := range plan.sections {
			if level.column.Multi {
				page.expandedBy = new(level.path)
			}
		}
	}
	if index := result.Index; index != nil {
		page.index = &BucketIndex{
			Field: plan.index.path, Granularity: plan.index.gran,
			HasMore: index.HasMore, Buckets: slice.Map(index.Buckets, plan.index.bucket),
		}
	}
	if p.Stats != nil {
		page.stats = f.stats(*p.Stats, result.Stats)
	}
	if p.Facets != nil {
		facets := make(map[string]Facet, len(result.Facets))
		for i, v := range result.Facets {
			facets[(*p.Facets)[i]] = Facet{
				Buckets: slice.Map(v.Buckets, plan.facets[i].bucket),
				HasMore: v.HasMore, TotalValues: v.TotalValues,
			}
		}
		page.facets = &facets
	}
	return page
}

// listCriteria compiles a list request to criteria: its sort, filters, ids, page and, for a random order, its seed.
func (f entityFields) listCriteria(p listParams) (criteria.Criteria, error) {
	sort, err := f.parseSort(gg.V(p.Sort))
	if err != nil {
		return criteria.Criteria{}, err
	}
	filters, err := f.parseFilters(gg.V(p.Filter))
	if err != nil {
		return criteria.Criteria{}, err
	}
	if f.baseFilter != nil {
		filters = append(filters, f.baseFilter)
	}
	if p.Ids != nil {
		filters = append(filters, criteria.Is{"id": *p.Ids})
	}
	c := criteria.Criteria{Expression: filters, Text: gg.V(p.Q), Sort: sort, Offset: gg.V(p.OffsetParam),
		Limit: defaultPageSize, HideUnknownArtist: true}
	if p.Limit != nil {
		c.Limit = *p.Limit
	}
	if sort == "random" {
		c.Seed = cmp.Or(gg.V(p.Seed), strconv.FormatUint(random.Uint64(), 36))
	}
	return c, nil
}

func (p listParams) wantTotal() bool {
	return p.Total == nil || *p.Total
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
	artists, err := rt.ds.Artist().GetByIDs(ctx, slices.Collect(maps.Keys(ids)))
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
