package apiv1

import (
	"context"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/slice"
)

func (rt *Router) GetTrack(ctx context.Context, req GetTrackRequestObject) (GetTrackResponseObject, error) {
	inc, err := rt.includes(ctx, rt.tracks, req.Params.Include)
	if err != nil {
		return nil, err
	}
	mfs, err := rt.ds.MediaFile().GetAllByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": req.Id}})
	if err != nil {
		return nil, err
	}
	if len(mfs) == 0 {
		return nil, model.ErrNotFound
	}
	mf := mfs[0]
	mbids, err := rt.mbzArtistIDs(ctx, []model.Participants{mf.Participants}, inc)
	if err != nil {
		return nil, err
	}
	return GetTrack200JSONResponse{Item: toTrack(mf, inc, mbids)}, nil
}

func (rt *Router) ListTracks(ctx context.Context, req ListTracksRequestObject) (ListTracksResponseObject, error) {
	p := req.Params
	inc, err := rt.includes(ctx, rt.tracks, p.Include)
	if err != nil {
		return nil, err
	}
	lp := listParams{q: p.Q, sort: p.Sort, seed: p.Seed, filter: p.Filter, ids: p.Ids, offset: p.OffsetParam, limit: p.ListLimitParam, total: p.Total,
		sections: p.Sections, index: p.Index, facets: p.Facets, facetLimit: p.FacetLimit, facetMode: p.FacetMode, stats: p.Stats}
	q, err := rt.tracks.listQuery(lp)
	if err != nil {
		return nil, err
	}
	repo := rt.ds.MediaFile()
	mfs, err := pageItems(ctx, q, func(ctx context.Context) ([]model.MediaFile, error) { return repo.GetAllByCriteria(ctx, q.Criteria) })
	if err != nil {
		return nil, err
	}
	blocks, err := q.blocks(ctx, repo)
	if err != nil {
		return nil, err
	}
	total, err := lp.pageTotal(ctx, q.Criteria, len(mfs), repo.CountByCriteria)
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, slice.Map(mfs, func(mf model.MediaFile) model.Participants { return mf.Participants }), inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(mfs, func(mf model.MediaFile) Track { return toTrack(mf, inc, mbids) })
	return ListTracks200JSONResponse{Items: items, Total: total, Offset: q.Offset, Limit: q.Limit, Seed: nullable(q.Seed),
		ExpandedBy: blocks.expandedBy, Sections: blocks.sections, Index: blocks.index, Facets: blocks.facets, Stats: blocks.stats}, nil
}
