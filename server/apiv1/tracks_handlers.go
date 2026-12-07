package apiv1

import (
	"cmp"
	"context"
	"strconv"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/random"
	"github.com/navidrome/navidrome/utils/slice"
)

func (rt *Router) GetTrack(ctx context.Context, req GetTrackRequestObject) (GetTrackResponseObject, error) {
	inc, err := rt.tracks.parseIncludes(gg.V(req.Params.Include))
	if err != nil {
		return nil, err
	}
	mf, err := rt.ds.MediaFile().Get(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if mf.Missing {
		return nil, model.ErrNotFound
	}
	return GetTrack200JSONResponse(toTrack(*mf, inc)), nil
}

func (rt *Router) ListTracks(ctx context.Context, req ListTracksRequestObject) (ListTracksResponseObject, error) {
	inc, err := rt.tracks.parseIncludes(gg.V(req.Params.Include))
	if err != nil {
		return nil, err
	}
	sortFields, err := parseSort(gg.V(req.Params.Sort))
	if err != nil {
		return nil, err
	}
	var seed string
	if sortFields[0].Field == "random" {
		seed = cmp.Or(gg.V(req.Params.Seed), strconv.FormatUint(random.Uint64(), 36))
	}
	filters := sqlb.Eq{"media_file.missing": false}
	if req.Params.Ids != nil {
		filters["media_file.id"] = *req.Params.Ids
	}
	offset := gg.V(req.Params.OffsetParam)
	limit := cmp.Or(gg.V(req.Params.LimitParam), defaultPageSize)
	repo := rt.ds.MediaFile()
	mfs, err := repo.GetAll(ctx, model.QueryOptions{
		Filters: filters, SortFields: sortFields, Seed: seed, Offset: offset, Max: limit,
	})
	if err != nil {
		return nil, err
	}
	total, err := repo.CountAll(ctx, model.QueryOptions{Filters: filters})
	if err != nil {
		return nil, err
	}
	items := slice.Map(mfs, func(mf model.MediaFile) Track { return toTrack(mf, inc) })
	return ListTracks200JSONResponse{Items: items, Total: int(total), Offset: offset, Limit: limit, Seed: nullable(seed)}, nil
}
