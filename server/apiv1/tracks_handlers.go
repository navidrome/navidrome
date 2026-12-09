package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"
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
	mbids, err := rt.mbzArtistIDs(ctx, model.MediaFiles{*mf}, inc)
	if err != nil {
		return nil, err
	}
	return GetTrack200JSONResponse{Item: toTrack(*mf, inc, mbids)}, nil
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
	// The unary + stops SQLite from picking the (missing, library_id, ...) index, which can't return the sort order.
	filters := sqlb.Eq{"+media_file.missing": false}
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
	mbids, err := rt.mbzArtistIDs(ctx, mfs, inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(mfs, func(mf model.MediaFile) Track { return toTrack(mf, inc, mbids) })
	return ListTracks200JSONResponse{Items: items, Total: int(total), Offset: offset, Limit: limit, Seed: nullable(seed)}, nil
}

// mbzArtistIDs reads the MusicBrainz ids of every participant in mfs with one query, since the track rows don't store them.
// TODO Add mbids to media_file.participants
func (rt *Router) mbzArtistIDs(ctx context.Context, mfs model.MediaFiles, inc includeSet) (map[string]string, error) {
	if !inc.asked("musicBrainz")("artistIds") {
		return nil, nil
	}
	ids := map[string]bool{}
	for _, mf := range mfs {
		for _, list := range mf.Participants {
			for _, p := range list {
				ids[p.ID] = true
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	artists, err := rt.ds.Artist().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"artist.id": slices.Collect(maps.Keys(ids))}})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(artists))
	for _, a := range artists {
		if a.MbzArtistID != "" {
			out[a.ID] = a.MbzArtistID
		}
	}
	return out, nil
}
