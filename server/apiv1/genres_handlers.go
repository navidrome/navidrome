package apiv1

import (
	"context"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
)

func (rt *Router) ListGenres(ctx context.Context, req ListGenresRequestObject) (ListGenresResponseObject, error) {
	p := req.Params
	page, err := rt.listTagValues(ctx, model.TagGenre, model.TagValueOptions{
		IDs: gg.V(p.Ids), Contains: gg.V(p.Q), Offset: gg.V(p.OffsetParam), Limit: gg.V(p.LimitParam),
		Descending: gg.V(p.Sort) == ListGenresParamsSortMinusName,
	})
	if err != nil {
		return nil, err
	}
	return ListGenres200JSONResponse(GenreList(page)), nil
}
