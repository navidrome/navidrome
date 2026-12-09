package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
)

// ListFields serves only tracks, the one entity the spec's enum allows.
func (rt *Router) ListFields(ctx context.Context, req ListFieldsRequestObject) (ListFieldsResponseObject, error) {
	fields := rt.tracks.catalog(slices.Collect(maps.Keys(model.TagMappings())))
	offset := gg.V(req.Params.OffsetParam)
	limit := cmp.Or(gg.V(req.Params.LimitParam), defaultPageSize)
	start := min(offset, len(fields))
	page := fields[start : start+min(limit, len(fields)-start)]
	return ListFields200JSONResponse{Items: page, Total: len(fields), Offset: offset, Limit: limit}, nil
}
