package apiv1

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/navidrome/navidrome/core/browse"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

func (rt *Router) ListTrackFacetValues(ctx context.Context, req ListTrackFacetValuesRequestObject) (ListTrackFacetValuesResponseObject, error) {
	page, err := rt.facetValues(ctx, rt.tracks, rt.ds.MediaFile(), req.Field, req.Params)
	return ListTrackFacetValues200JSONResponse(page), err
}

func (rt *Router) ListReleaseFacetValues(ctx context.Context, req ListReleaseFacetValuesRequestObject) (ListReleaseFacetValuesResponseObject, error) {
	page, err := rt.facetValues(ctx, rt.releases, rt.ds.Album(), req.Field, ListTrackFacetValuesParams(req.Params))
	return ListReleaseFacetValues200JSONResponse(page), err
}

func (rt *Router) ListArtistFacetValues(ctx context.Context, req ListArtistFacetValuesRequestObject) (ListArtistFacetValuesResponseObject, error) {
	page, err := rt.facetValues(ctx, rt.artists, rt.ds.Artist(), req.Field, ListTrackFacetValuesParams(req.Params))
	return ListArtistFacetValues200JSONResponse(page), err
}

func (rt *Router) facetValues(ctx context.Context, f entityFields, repo model.CriteriaGrouper, path string, p ListTrackFacetValuesParams) (FacetValueList, error) {
	page := FacetValueList{Limit: cmp.Or(gg.V(p.LimitParam), defaultPageSize), Offset: gg.V(p.OffsetParam)}
	if strings.Contains(path, ":") {
		return page, groupError("field", "use the granularity parameter")
	}
	gran := cmp.Or(gg.V(p.Granularity), GranularityValue)
	b, err := f.bucket(path+":"+string(gran), "granularity")
	if err != nil {
		return page, err
	}
	itemFields := rt.artists
	if path == "release" {
		itemFields = rt.releases
	}
	withItems, inc, err := rt.itemIncludes(ctx, b, itemFields, p.Include)
	if err != nil {
		return page, err
	}
	if err := b.loadValues(ctx, f, repo, itemFields, p, &page); err != nil {
		return page, err
	}
	if withItems && len(page.Items) > 0 {
		err = rt.facetItems(ctx, page.Items, path, inc)
	}
	return page, err
}

// itemIncludes parses include, where item adds each value's release or artist and item.<extra> adds it with that
// extra.
func (rt *Router) itemIncludes(ctx context.Context, b bucketField, itemFields entityFields, include *[]string) (bool, includeSet, error) {
	if include == nil {
		return false, nil, nil
	}
	var extras []string
	for _, name := range *include {
		extra, nested := strings.CutPrefix(name, "item.")
		switch {
		case nested:
			extras = append(extras, extra)
		case name != "item":
			return false, nil, groupError("include", "unknown field")
		}
	}
	if !b.hasItems() {
		return false, nil, groupError("include", "only releases and artists have items")
	}
	inc, err := rt.includes(ctx, itemFields, &extras)
	return true, inc, err
}

func (b bucketField) hasItems() bool {
	return b.path == "release" || b.kind == FieldTypeRef && b.column.Multi && b.path != "genres"
}

func (b bucketField) loadValues(ctx context.Context, f entityFields, repo model.CriteriaGrouper, itemFields entityFields, p ListTrackFacetValuesParams, page *FacetValueList) error {
	order := cmp.Or(gg.V(p.Sort), "-count")
	lp := listParams{Total: p.Total, Filter: p.ListFilter, Ids: p.ListIds, Q: p.ListQ, Sort: p.ListSort, FacetMode: p.FacetMode}
	if p.ListSort != nil && order != "list" {
		return groupError("listSort", "listSort requires sort=list")
	}
	if order == "list" && p.Q != nil {
		return groupError("q", "sort=list does not support q")
	}
	if _, err := f.parseSort(gg.V(p.ListSort)); err != nil {
		return groupError("listSort", "invalid list order")
	}
	if _, err := f.parseFilters(gg.V(lp.Filter)); err != nil {
		return onListFilter(err)
	}
	req, err := f.valueRequest(lp, b, itemFields, order)
	if err != nil {
		return err
	}
	req.Limit, req.Offset, req.Search = page.Limit, page.Offset, p.Q
	facet, err := browse.FacetValues(ctx, repo, req)
	if err != nil {
		return err
	}
	page.Items = slice.Map(facet.Buckets, b.facetValue)
	if req.WantTotal {
		page.Total = &facet.TotalValues
	}
	return nil
}

func (f entityFields) valueRequest(p listParams, b bucketField, itemFields entityFields, order string) (browse.FacetRequest, error) {
	if order == "list" {
		c, err := f.listCriteria(p)
		if err != nil {
			return browse.FacetRequest{}, err
		}
		levels := []bucketField{b}
		c, err = f.planPositions(c, levels, gg.V(p.Sort), "listSort")
		return browse.FacetRequest{Criteria: c, Field: levels[0].field(), Order: order, WantTotal: p.wantTotal()}, err
	}
	sort, refSort, err := b.parseFacetOrder(itemFields, order)
	if err != nil {
		return browse.FacetRequest{}, err
	}
	req, err := f.facetRequest(p, b, false)
	req.Order, req.RefSort = sort, refSort
	return req, err
}

func (f bucketField) facetValue(v browse.Bucket) FacetValue {
	b := f.bucket(v)
	return FacetValue{Key: b.Key, Label: b.Label, Count: b.Count, Offset: b.Offset,
		Ref: b.Ref, Value: b.Value, Selected: b.Selected, Filter: b.Filter}
}

func (b bucketField) parseFacetOrder(itemFields entityFields, order string) (labelOrder, refSort string, err error) {
	switch order {
	case "label", "-label", "count", "-count":
		return order, "", nil
	default:
		if !b.hasItems() || order == "random" {
			return "", "", invalidSort("unsupported facet sort")
		}
		if b.path != "release" {
			for key := range strings.SplitSeq(order, ",") {
				switch strings.TrimPrefix(key, "-") {
				case "name", "sortName", "addedAt", "updatedAt":
				default:
					return "", "", invalidSort("unsupported artist sort")
				}
			}
		}
		refSort, err = itemFields.parseSort(order)
		return "", refSort, err
	}
}

func (rt *Router) facetItems(ctx context.Context, values []FacetValue, path string, inc includeSet) error {
	ids := slice.Map(values, func(v FacetValue) string { return v.Key })
	c := criteria.Criteria{Expression: criteria.Is{"id": ids}, HideUnknownArtist: true}
	items := make(map[string]*FacetValue_Item)
	if path == "release" {
		c.Expression = criteria.All{c.Expression, rt.releases.baseFilter}
		albums, err := rt.ds.Album().GetAllByCriteria(ctx, c)
		if err != nil {
			return err
		}
		mbids, err := rt.mbzArtistIDs(ctx, slice.Map(albums, func(al model.Album) model.Participants { return al.Participants }), inc)
		if err != nil {
			return err
		}
		for _, album := range albums {
			item := new(FacetValue_Item)
			if err := item.FromRelease(toRelease(album, inc, mbids)); err != nil {
				return err
			}
			items[album.ID] = item
		}
	} else {
		artists, err := rt.ds.Artist().GetAllByCriteria(ctx, c, inc.artistFields())
		if err != nil {
			return err
		}
		for _, artist := range artists {
			item := new(FacetValue_Item)
			if err := item.FromArtist(toArtist(artist, inc)); err != nil {
				return err
			}
			items[artist.ID] = item
		}
	}
	for i := range values {
		if values[i].Item = items[values[i].Key]; values[i].Item == nil {
			values[i].Item = &FacetValue_Item{} // an empty union sends null
		}
	}
	return nil
}

// onListFilter reports a base list filter error on listFilter, the param that carries the filter here.
func onListFilter(err error) error {
	if fe, ok := errors.AsType[*fieldErrors](err); ok {
		for i := range fe.fields {
			fe.fields[i].Field = "listFilter"
		}
	}
	return err
}
