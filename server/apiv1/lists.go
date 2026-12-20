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
type listParams ListTracksParams

type listPage struct {
	criteria.Criteria
	// A nil ids slice uses ordinary paging. Otherwise it gives the exact positions to load, including repeats.
	ids        []string
	total      *int
	sections   *[]Section
	index      *BucketIndex
	expandedBy *string
	facets     *map[string]Facet
	stats      *map[string]FieldStats
}

func readList[S ~[]T, T any](ctx context.Context, f entityFields, p listParams, repo model.CriteriaRepository[S], id func(T) string) (S, listPage, error) {
	c, err := f.listCriteria(p)
	page := listPage{Criteria: c}
	if err != nil {
		return nil, page, err
	}
	if p.Sections != nil || p.Index != nil {
		plan, err := f.planGrouping(c, p)
		if err != nil {
			return nil, page, err
		}
		if err := page.group(ctx, repo, plan); err != nil {
			return nil, page, err
		}
	}
	items, err := loadPage(ctx, repo, page, id)
	if err != nil {
		return nil, page, err
	}
	if p.Stats != nil {
		var total int
		page.stats, total, err = f.listStats(ctx, repo, page.Criteria, *p.Stats)
		if err != nil {
			return nil, page, err
		}
		// Statistics count items, while multi-valued sections count positions.
		if page.expandedBy == nil && p.wantTotal() && len(*p.Stats) > 0 {
			page.total = &total
		}
	}
	if page.total == nil {
		page.total, err = p.pageTotal(ctx, page.Criteria, len(items), repo.CountByCriteria)
		if err != nil {
			return nil, page, err
		}
	}
	if p.Facets != nil {
		page.facets, err = f.listFacets(ctx, repo, p)
	}
	return items, page, err
}

func loadPage[S ~[]T, T any](ctx context.Context, repo model.CriteriaRepository[S], page listPage, id func(T) string) (S, error) {
	if page.Limit == 0 {
		return nil, nil
	}
	if page.ids == nil {
		return repo.GetAllByCriteria(ctx, page.Criteria)
	}
	if len(page.ids) == 0 {
		return nil, nil
	}
	// Load each item once within the original role and library scope, then replay expanded positions.
	c := page.Criteria
	c.Expression = append(c.Expression.(criteria.All), criteria.Is{"id": page.ids})
	c.Limit, c.Offset, c.Sort = 0, 0, ""
	rows, err := repo.GetAllByCriteria(ctx, c)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]int, len(rows))
	for i, row := range rows {
		byID[id(row)] = i
	}
	items := make(S, 0, len(page.ids))
	for _, key := range page.ids {
		if i, ok := byID[key]; ok {
			items = append(items, rows[i])
		}
	}
	return items, nil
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

// pageTotal counts the matches only when a page of n items cannot tell: when it is full, or empty past the end.
func (p listParams) pageTotal(ctx context.Context, c criteria.Criteria, n int, count func(context.Context, criteria.Criteria) (int64, error)) (*int, error) {
	if !p.wantTotal() {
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
