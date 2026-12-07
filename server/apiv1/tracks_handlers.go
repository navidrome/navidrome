package apiv1

import (
	"context"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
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
