package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/random"
	"github.com/navidrome/navidrome/utils/slice"
)

func (rt *Router) GetTrack(ctx context.Context, req GetTrackRequestObject) (GetTrackResponseObject, error) {
	inc, err := rt.trackIncludes(ctx, req.Params.Include)
	if err != nil {
		return nil, err
	}
	mf, err := rt.ds.MediaFile().Get(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, model.MediaFiles{*mf}, inc)
	if err != nil {
		return nil, err
	}
	return GetTrack200JSONResponse{Item: toTrack(*mf, inc, mbids)}, nil
}

func (rt *Router) ListTracks(ctx context.Context, req ListTracksRequestObject) (ListTracksResponseObject, error) {
	inc, err := rt.trackIncludes(ctx, req.Params.Include)
	if err != nil {
		return nil, err
	}
	sort, err := rt.tracks.parseSort(gg.V(req.Params.Sort))
	if err != nil {
		return nil, err
	}
	filters, err := rt.tracks.parseFilters(gg.V(req.Params.Filter))
	if err != nil {
		return nil, err
	}
	if req.Params.Ids != nil {
		filters = append(filters, criteria.Is{"id": *req.Params.Ids})
	}
	c := criteria.Criteria{Expression: filters, Sort: sort, Offset: gg.V(req.Params.OffsetParam), Limit: cmp.Or(gg.V(req.Params.LimitParam), defaultPageSize)}
	if sort == "random" {
		c.Seed = cmp.Or(gg.V(req.Params.Seed), strconv.FormatUint(random.Uint64(), 36))
	}
	repo := rt.ds.MediaFile()
	mfs, err := repo.GetAllByCriteria(ctx, c)
	if err != nil {
		return nil, err
	}
	total := int64(c.Offset + len(mfs))
	// Only a full page, or an empty one past the end, leaves the total unknown.
	if len(mfs) == c.Limit || len(mfs) == 0 && c.Offset > 0 {
		if total, err = repo.CountByCriteria(ctx, c); err != nil {
			return nil, err
		}
	}
	mbids, err := rt.mbzArtistIDs(ctx, mfs, inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(mfs, func(mf model.MediaFile) Track { return toTrack(mf, inc, mbids) })
	return ListTracks200JSONResponse{Items: items, Total: int(total), Offset: c.Offset, Limit: c.Limit, Seed: nullable(c.Seed)}, nil
}

// trackIncludes parses the include param. library.path reveals the server's filesystem layout, so only admins get it.
func (rt *Router) trackIncludes(ctx context.Context, raw *[]string) (includeSet, error) {
	inc, err := rt.tracks.parseIncludes(gg.V(raw))
	if err != nil {
		return nil, err
	}
	if user, _ := request.UserFrom(ctx); !user.IsAdmin && inc.has("library") {
		members := inc["library"]
		if members == nil {
			members = maps.Clone(rt.tracks.extras["library"])
		}
		delete(members, "path")
		inc["library"] = members
	}
	return inc, nil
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
