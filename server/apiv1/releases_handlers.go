package apiv1

import (
	"context"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/slice"
)

// knownAlbum leaves out the scanner's [Unknown Album], which API v1 never shows as a release.
var knownAlbum = criteria.IsNot{"album": consts.UnknownAlbum}

// GetRelease answers 404 for the scanner's [Unknown Album].
func (rt *Router) GetRelease(ctx context.Context, req GetReleaseRequestObject) (GetReleaseResponseObject, error) {
	inc, err := rt.includes(ctx, rt.releases, req.Params.Include)
	if err != nil {
		return nil, err
	}
	albums, err := rt.ds.Album().GetAllByCriteria(ctx, criteria.Criteria{
		Expression: criteria.All{criteria.Is{"id": req.Id}, knownAlbum},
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
	lp := listParams{q: p.Q, sort: p.Sort, seed: p.Seed, filter: p.Filter, ids: p.Ids, offset: p.OffsetParam, limit: p.ListLimitParam, total: p.Total,
		sections: p.Sections, index: p.Index, facets: p.Facets, facetLimit: p.FacetLimit, facetMode: p.FacetMode, stats: p.Stats}
	q, err := rt.releases.listQuery(lp, knownAlbum)
	if err != nil {
		return nil, err
	}
	repo := rt.ds.Album()
	albums, err := pageItems(ctx, q, func(ctx context.Context) ([]model.Album, error) { return repo.GetAllByCriteria(ctx, q.Criteria) })
	if err != nil {
		return nil, err
	}
	blocks, err := q.blocks(ctx, repo)
	if err != nil {
		return nil, err
	}
	total, err := lp.pageTotal(ctx, q.Criteria, len(albums), repo.CountByCriteria)
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, slice.Map(albums, func(al model.Album) model.Participants { return al.Participants }), inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(albums, func(al model.Album) Release { return toRelease(al, inc, mbids) })
	return ListReleases200JSONResponse{Items: items, Total: total, Offset: q.Offset, Limit: q.Limit, Seed: nullable(q.Seed),
		ExpandedBy: blocks.expandedBy, Sections: blocks.sections, Index: blocks.index, Facets: blocks.facets, Stats: blocks.stats}, nil
}
