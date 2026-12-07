package apiv1

import (
	"cmp"
	"context"
	"strconv"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/random"
)

func (rt *Router) GetTrack(ctx context.Context, req GetTrackRequestObject) (GetTrackResponseObject, error) {
	inc, err := rt.tracks.parseIncludes(gg.V(req.Params.Include))
	if err != nil {
		return nil, err
	}
	mfs, err := rt.ds.MediaFile().GetAll(ctx, model.QueryOptions{
		Filters: sqlb.Eq{"media_file.id": req.Id, "media_file.missing": false},
	})
	if err != nil {
		return nil, err
	}
	if len(mfs) == 0 {
		return nil, model.ErrNotFound
	}
	return GetTrack200JSONResponse(toTrack(mfs[0], inc)), nil
}

func (rt *Router) ListTracks(ctx context.Context, req ListTracksRequestObject) (ListTracksResponseObject, error) {
	inc, err := rt.tracks.parseIncludes(gg.V(req.Params.Include))
	if err != nil {
		return nil, err
	}
	sortFields, isRandom, err := rt.tracks.parseSort(gg.V(req.Params.Sort))
	if err != nil {
		return nil, err
	}
	var seed *string
	if isRandom {
		seed = new(cmp.Or(gg.V(req.Params.Seed), strconv.FormatUint(random.Uint64(), 36)))
		sortFields = []criteria.SortField{{Field: "random"}}
	}
	filters := sqlb.Eq{"media_file.missing": false}
	if req.Params.Ids != nil {
		filters["media_file.id"] = *req.Params.Ids
	}
	offset := gg.V(req.Params.OffsetParam)
	limit := cmp.Or(gg.V(req.Params.LimitParam), defaultPageSize)
	mfs, err := rt.ds.MediaFile().GetAll(ctx, model.QueryOptions{
		Filters: filters, SortFields: sortFields, Seed: gg.V(seed), Offset: offset, Max: limit,
	})
	if err != nil {
		return nil, err
	}
	total, err := rt.ds.MediaFile().CountAll(ctx, model.QueryOptions{Filters: filters})
	if err != nil {
		return nil, err
	}
	items := make([]Track, len(mfs))
	for i, mf := range mfs {
		items[i] = toTrack(mf, inc)
	}
	return ListTracks200JSONResponse{Items: items, Total: int(total), Offset: offset, Limit: limit, Seed: seed}, nil
}
