package apiv1

import (
	"context"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/slice"
)

func (inc includeSet) artistFields() model.ArtistFields {
	return model.ArtistFields{
		SongCount:  inc.has("trackCount"),
		AlbumCount: inc.has("releaseCount"),
		Roles:      inc.has("roles"),
		Libraries:  inc.has("libraries"),
	}
}

func (rt *Router) GetArtist(ctx context.Context, req GetArtistRequestObject) (GetArtistResponseObject, error) {
	inc, err := rt.includes(ctx, rt.artists, req.Params.Include)
	if err != nil {
		return nil, err
	}
	c := criteria.Criteria{Expression: criteria.Is{"id": req.Id}, HideUnknownArtist: true}
	artists, err := rt.ds.Artist().GetAllByCriteria(ctx, c, inc.artistFields())
	if err != nil {
		return nil, err
	}
	if len(artists) == 0 {
		return nil, model.ErrNotFound
	}
	return GetArtist200JSONResponse{Item: toArtist(artists[0], inc)}, nil
}

func (rt *Router) ListArtists(ctx context.Context, req ListArtistsRequestObject) (ListArtistsResponseObject, error) {
	p := req.Params
	inc, err := rt.includes(ctx, rt.artists, p.Include)
	if err != nil {
		return nil, err
	}
	lp := listParams{q: p.Q, sort: p.Sort, seed: p.Seed, filter: p.Filter, ids: p.Ids, offset: p.OffsetParam, limit: p.ListLimitParam, total: p.Total,
		sections: p.Sections, index: p.Index, facets: p.Facets, facetLimit: p.FacetLimit, facetMode: p.FacetMode, stats: p.Stats}
	q, err := rt.artists.listQuery(lp)
	if err != nil {
		return nil, err
	}
	repo := rt.ds.Artist()
	artists, err := pageItems(ctx, q, func(ctx context.Context) ([]model.Artist, error) {
		return repo.GetAllByCriteria(ctx, q.Criteria, inc.artistFields())
	})
	if err != nil {
		return nil, err
	}
	blocks, err := q.blocks(ctx, repo)
	if err != nil {
		return nil, err
	}
	total, err := lp.pageTotal(ctx, q.Criteria, len(artists), repo.CountByCriteria)
	if err != nil {
		return nil, err
	}
	items := slice.Map(artists, func(a model.Artist) Artist { return toArtist(a, inc) })
	return ListArtists200JSONResponse{Items: items, Total: total, Offset: q.Offset, Limit: q.Limit, Seed: nullable(q.Seed),
		Sections: blocks.sections, Index: blocks.index, Facets: blocks.facets, Stats: blocks.stats}, nil
}
