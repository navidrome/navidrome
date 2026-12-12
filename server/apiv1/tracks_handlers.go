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
	inc, err := rt.includes(ctx, rt.tracks, req.Params.Include)
	if err != nil {
		return nil, err
	}
	mf, err := rt.ds.MediaFile().Get(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, []model.Participants{mf.Participants}, inc)
	if err != nil {
		return nil, err
	}
	return GetTrack200JSONResponse{Item: toTrack(*mf, inc, mbids)}, nil
}

func (rt *Router) ListTracks(ctx context.Context, req ListTracksRequestObject) (ListTracksResponseObject, error) {
	p := req.Params
	inc, err := rt.includes(ctx, rt.tracks, p.Include)
	if err != nil {
		return nil, err
	}
	c, err := rt.tracks.listCriteria(listParams{sort: p.Sort, seed: p.Seed, filter: p.Filter, ids: p.Ids, offset: p.OffsetParam, limit: p.LimitParam})
	if err != nil {
		return nil, err
	}
	repo := rt.ds.MediaFile()
	mfs, err := repo.GetAllByCriteria(ctx, c)
	if err != nil {
		return nil, err
	}
	total, err := listTotal(ctx, c, len(mfs), repo.CountByCriteria)
	if err != nil {
		return nil, err
	}
	mbids, err := rt.mbzArtistIDs(ctx, slice.Map(mfs, func(mf model.MediaFile) model.Participants { return mf.Participants }), inc)
	if err != nil {
		return nil, err
	}
	items := slice.Map(mfs, func(mf model.MediaFile) Track { return toTrack(mf, inc, mbids) })
	return ListTracks200JSONResponse{Items: items, Total: total, Offset: c.Offset, Limit: c.Limit, Seed: nullable(c.Seed)}, nil
}

// listParams holds the query parameters every list takes.
type listParams struct {
	sort, seed    *string
	filter, ids   *[]string
	offset, limit *int
}

// listCriteria compiles a list request to criteria: its sort, filters, ids, page and, for a random order, its seed.
func (f entityFields) listCriteria(p listParams, filters ...criteria.Expression) (criteria.Criteria, error) {
	sort, err := f.parseSort(gg.V(p.sort))
	if err != nil {
		return criteria.Criteria{}, err
	}
	parsed, err := f.parseFilters(gg.V(p.filter))
	if err != nil {
		return criteria.Criteria{}, err
	}
	filters = append(parsed, filters...)
	if p.ids != nil {
		filters = append(filters, criteria.Is{"id": *p.ids})
	}
	c := criteria.Criteria{Expression: criteria.All(filters), Sort: sort, Offset: gg.V(p.offset), Limit: cmp.Or(gg.V(p.limit), defaultPageSize)}
	if sort == "random" {
		c.Seed = cmp.Or(gg.V(p.seed), strconv.FormatUint(random.Uint64(), 36))
	}
	return c, nil
}

// listTotal counts the matches only when a page of n items cannot tell: when it is full, or empty past the end.
func listTotal(ctx context.Context, c criteria.Criteria, n int, count func(context.Context, criteria.Criteria) (int64, error)) (int, error) {
	if n < c.Limit && (n > 0 || c.Offset == 0) {
		return c.Offset + n, nil
	}
	total, err := count(ctx, c)
	return int(total), err
}

// includes parses the include param. library.path reveals the server's filesystem layout, so only admins get it.
func (rt *Router) includes(ctx context.Context, f entityFields, raw *[]string) (includeSet, error) {
	inc, err := f.parseIncludes(gg.V(raw))
	if err != nil {
		return nil, err
	}
	if user, _ := request.UserFrom(ctx); !user.IsAdmin && inc.has("library") {
		members := inc["library"]
		if members == nil {
			members = maps.Clone(f.extras["library"])
		}
		delete(members, "path")
		inc["library"] = members
	}
	return inc, nil
}

// mbzArtistIDs reads the MusicBrainz ids of every participant with one query, since the participant lists don't store them.
// TODO Add mbids to the participants columns
func (rt *Router) mbzArtistIDs(ctx context.Context, participants []model.Participants, inc includeSet) (map[string]string, error) {
	if !inc.asked("musicBrainz")("artistIds") {
		return nil, nil
	}
	ids := map[string]bool{}
	for _, ps := range participants {
		for _, list := range ps {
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
