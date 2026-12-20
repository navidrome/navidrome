package apiv1

import (
	"context"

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
	albums, err := rt.ds.Album().GetAllByCriteria(ctx, criteria.Criteria{
		Expression: criteria.All{criteria.Is{"id": req.Id}, rt.releases.baseFilter},
	})
	if err != nil {
		return nil, err
	}
	if len(albums) == 0 {
		return nil, model.ErrNotFound
	}
	al := albums[0]
	mbids, err := rt.mbzArtistIDs(ctx, []model.Participants{al.Participants}, inc)
	if err != nil {
		return nil, err
	}
	return GetRelease200JSONResponse{Item: toRelease(al, inc, mbids)}, nil
}

func (rt *Router) ListReleases(ctx context.Context, req ListReleasesRequestObject) (ListReleasesResponseObject, error) {
	p := req.Params
	inc, err := rt.includes(ctx, rt.releases, p.Include)
	if err != nil {
		return nil, err
	}
	repo := rt.ds.Album()
	albums, page, err := readList(ctx, rt.releases, listParams(p), repo, repo.GetAllByCriteria, func(item model.Album) string { return item.ID })
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, slice.Map(albums, func(al model.Album) model.Participants { return al.Participants }), inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(albums, func(al model.Album) Release { return toRelease(al, inc, mbids) })
	return ListReleases200JSONResponse{Items: items, Total: page.total, Offset: page.Offset, Limit: page.Limit, Seed: nullable(page.Seed),
		Sections: page.sections, Index: page.index, Stats: page.stats, Facets: page.facets, ExpandedBy: page.expandedBy}, nil
}
