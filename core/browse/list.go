// Package browse assembles ordered pages and summaries of a music library.
package browse

import (
	"context"
	"errors"
	"slices"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
)

type Request struct {
	Criteria  criteria.Criteria
	WantTotal bool
	Sections  []Field
	Index     *Field
	Stats     []criteria.StatField
	Facets    []FacetRequest
}

// Page describes the returned items. Facets follow request order.
type Page struct {
	Total    *int
	Sections []Section
	Index    *Index
	Stats    criteria.Stats
	Facets   []Facet
}

type listPage struct {
	Page
	req      Request
	expanded bool
	// A nil slice uses ordinary paging. Otherwise load exactly these positions, including repeats.
	ids []string
}

var errStalePositions = errors.New("a grouped item no longer matches the list")

// List keeps totals in list positions even when a multi-valued section repeats items.
func List[S ~[]T, T any](ctx context.Context, repo model.CriteriaRepository[S], req Request, id func(T) string) (S, Page, error) {
	items, page, err := readList(ctx, repo, req, id)
	// A scan can invalidate positions before hydration. Rebuild the page once with fresh offsets.
	if errors.Is(err, errStalePositions) {
		return readList(ctx, repo, req, id)
	}
	return items, page, err
}

func readList[S ~[]T, T any](ctx context.Context, repo model.CriteriaRepository[S], req Request, id func(T) string) (S, Page, error) {
	p := listPage{req: req}
	if req.Index != nil || len(req.Sections) > 0 {
		p.expanded = slices.ContainsFunc(req.Sections, func(f Field) bool { return f.Column.Multi })
		if err := p.group(ctx, repo); err != nil {
			return nil, Page{}, err
		}
	}
	items, err := loadPage(ctx, repo, p.req.Criteria, p.ids, id)
	if err != nil {
		return nil, Page{}, err
	}
	if len(req.Stats) > 0 {
		p.Stats, err = repo.StatsByCriteria(ctx, p.req.Criteria, req.Stats)
		if err != nil {
			return nil, Page{}, err
		}
		if req.WantTotal && !p.expanded {
			p.Total = new(p.Stats.Count)
		}
	}
	if req.WantTotal && p.Total == nil {
		p.Total, err = pageTotal(ctx, repo, p.req.Criteria, len(items))
		if err != nil {
			return nil, Page{}, err
		}
	}
	for _, facet := range req.Facets {
		values, err := FacetValues(ctx, repo, facet)
		if err != nil {
			return nil, Page{}, err
		}
		p.Facets = append(p.Facets, values)
	}
	return items, p.Page, nil
}

// pageTotal skips the count for a short page unless it starts past the end.
func pageTotal(ctx context.Context, repo model.CriteriaAggregator, c criteria.Criteria, n int) (*int, error) {
	if n < c.Limit && (n > 0 || c.Offset == 0) {
		return new(c.Offset + n), nil
	}
	total, err := repo.CountByCriteria(ctx, c)
	return new(int(total)), err
}

func loadPage[S ~[]T, T any](ctx context.Context, repo model.CriteriaRepository[S], c criteria.Criteria, positions []string, id func(T) string) (S, error) {
	if c.Limit == 0 {
		return nil, nil
	}
	if positions == nil {
		return repo.GetAllByCriteria(ctx, c)
	}
	if len(positions) == 0 {
		return nil, nil
	}
	// Load each item once within the original role and library scope, then replay expanded positions.
	ids := criteria.Is{"id": positions}
	switch expr := c.Expression.(type) {
	case nil:
		c.Expression = ids
	case criteria.All:
		c.Expression = append(slices.Clip(expr), ids)
	default:
		c.Expression = criteria.All{expr, ids}
	}
	c.Limit, c.Offset, c.Sort = 0, 0, ""
	rows, err := repo.GetAllByCriteria(ctx, c)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]int, len(rows))
	for i, row := range rows {
		byID[id(row)] = i
	}
	items := make(S, 0, len(positions))
	for _, key := range positions {
		i, ok := byID[key]
		if !ok {
			return nil, errStalePositions
		}
		items = append(items, rows[i])
	}
	return items, nil
}
