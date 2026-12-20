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
	repo := rt.ds.MediaFile()
	mfs, page, err := readList(ctx, rt.tracks, listParams(p), repo, repo.GetAllByCriteria, func(item model.MediaFile) string { return item.ID })
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, slice.Map(mfs, func(mf model.MediaFile) model.Participants { return mf.Participants }), inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(mfs, func(mf model.MediaFile) Track { return toTrack(mf, inc, mbids) })
	return ListTracks200JSONResponse{Items: items, Total: page.total, Offset: page.Offset, Limit: page.Limit, Seed: nullable(page.Seed),
		Sections: page.sections, Index: page.index, Stats: page.stats, Facets: page.facets, ExpandedBy: page.expandedBy}, nil
}
