package apiv1

import (
	"cmp"
	"context"

	"github.com/navidrome/navidrome/utils/gg"
)

// ListFields serves only tracks, the one entity the spec's enum allows.
func (rt *Router) ListFields(ctx context.Context, req ListFieldsRequestObject) (ListFieldsResponseObject, error) {
	tags, err := rt.ds.Tag().GetNames(ctx)
	if err != nil {
		return nil, err
	}
	fields := rt.tracks.catalog(tags)
	offset := gg.V(req.Params.OffsetParam)
	limit := cmp.Or(gg.V(req.Params.LimitParam), defaultPageSize)
	start := min(offset, len(fields))
	page := fields[start : start+min(limit, len(fields)-start)]
	return ListFields200JSONResponse{Items: page, Total: len(fields), Offset: offset, Limit: limit}, nil
}
