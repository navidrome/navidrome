package apiv1

import (
	"context"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/slice"
)

// GetRelease answers 404 for the scanner's [Unknown Album], which API v1 never shows.
func (rt *Router) GetRelease(ctx context.Context, req GetReleaseRequestObject) (GetReleaseResponseObject, error) {
	inc, err := rt.includes(ctx, rt.releases, req.Params.Include)
	if err != nil {
		return nil, err
	}
	al, err := rt.ds.Album().Get(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if al.Name == consts.UnknownAlbum {
		return nil, model.ErrNotFound
	}
	mbids, err := rt.mbzArtistIDs(ctx, []model.Participants{al.Participants}, inc)
	if err != nil {
		return nil, err
	}
	return GetRelease200JSONResponse{Item: toRelease(*al, inc, mbids)}, nil
}

func (rt *Router) ListReleases(ctx context.Context, req ListReleasesRequestObject) (ListReleasesResponseObject, error) {
	p := req.Params
	inc, err := rt.includes(ctx, rt.releases, p.Include)
	if err != nil {
		return nil, err
	}
	c, err := rt.releases.listCriteria(listParams{sort: p.Sort, seed: p.Seed, filter: p.Filter, ids: p.Ids, offset: p.OffsetParam, limit: p.LimitParam},
		criteria.IsNot{"album": consts.UnknownAlbum})
	if err != nil {
		return nil, err
	}
	repo := rt.ds.Album()
	albums, err := repo.GetAllByCriteria(ctx, c)
	if err != nil {
		return nil, err
	}
	total, err := listTotal(ctx, c, len(albums), repo.CountByCriteria)
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, slice.Map(albums, func(al model.Album) model.Participants { return al.Participants }), inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(albums, func(al model.Album) Release { return toRelease(al, inc, mbids) })
	return ListReleases200JSONResponse{Items: items, Total: total, Offset: c.Offset, Limit: c.Limit, Seed: nullable(c.Seed)}, nil
}
