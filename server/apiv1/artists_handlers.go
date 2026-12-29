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

type artistListRepository struct {
	model.ArtistRepository
	fields model.ArtistFields
}

func (r artistListRepository) GetAllByCriteria(ctx context.Context, c criteria.Criteria) (model.Artists, error) {
	return r.ArtistRepository.GetAllByCriteria(ctx, c, r.fields)
}

func (rt *Router) ListArtists(ctx context.Context, req ListArtistsRequestObject) (ListArtistsResponseObject, error) {
	p := req.Params
	inc, err := rt.includes(ctx, rt.artists, p.Include)
	if err != nil {
		return nil, err
	}
	repo := artistListRepository{ArtistRepository: rt.ds.Artist(), fields: inc.artistFields()}
	artists, page, err := readList(ctx, rt.artists, listParams(p), repo, func(item model.Artist) string { return item.ID })
	if err != nil {
		return nil, err
	}
	items := slice.Map(artists, func(a model.Artist) Artist { return toArtist(a, inc) })
	return ListArtists200JSONResponse{Items: items, Total: page.total, Offset: page.Offset, Limit: page.Limit, Seed: nullable(page.Seed),
		Sections: page.sections, Index: page.index, Stats: page.stats, Facets: page.facets}, nil
}
