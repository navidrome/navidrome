package apiv1

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

func (rt *Router) ListTrackFacetValues(ctx context.Context, req ListTrackFacetValuesRequestObject) (ListTrackFacetValuesResponseObject, error) {
	page, err := rt.facetValues(ctx, rt.tracks, req.Field, req.Params, rt.ds.MediaFile())
	if err != nil {
		return nil, err
	}
	return ListTrackFacetValues200JSONResponse(page), nil
}

func (rt *Router) ListReleaseFacetValues(ctx context.Context, req ListReleaseFacetValuesRequestObject) (ListReleaseFacetValuesResponseObject, error) {
	page, err := rt.facetValues(ctx, rt.releases, req.Field, facetParams(req.Params), rt.ds.Album(), knownAlbum)
	if err != nil {
		return nil, err
	}
	return ListReleaseFacetValues200JSONResponse(page), nil
}

func (rt *Router) ListArtistFacetValues(ctx context.Context, req ListArtistFacetValuesRequestObject) (ListArtistFacetValuesResponseObject, error) {
	page, err := rt.facetValues(ctx, rt.artists, req.Field, facetParams(req.Params), rt.ds.Artist())
	if err != nil {
		return nil, err
	}
	return ListArtistFacetValues200JSONResponse(page), nil
}

// facetParams are the query parameters of every facet endpoint, which share them all.
type facetParams = ListTrackFacetValuesParams

// facetOrders are the sort values a facet endpoint names itself; any other is a sort of the ref's entity.
var facetOrders = []model.BucketOrder{model.BucketOrderList, model.BucketOrderCountDesc, model.BucketOrderCount,
	model.BucketOrderLabel, model.BucketOrderLabelDesc}

// facetValues pages the values of field over the list that p's filter, ids and listQ describe.
func (rt *Router) facetValues(ctx context.Context, f entityFields, field string, p facetParams, repo bucketRepo,
	fixed ...criteria.Expression) (FacetValueList, error) {
	b, err := f.parseFacetField(field, p.Granularity)
	if err != nil {
		return FacetValueList{}, err
	}
	positional := gg.V(p.Sort) == "list"
	lp := listParams{q: p.ListQ, filter: p.Filter, ids: p.Ids, facetMode: p.FacetMode}
	switch {
	case positional && b.multi:
		return FacetValueList{}, groupingFailed("sort", "a multi-valued field has no list order")
	case positional && gg.V(p.Q) != "":
		return FacetValueList{}, groupingFailed("q", "list order takes every value")
	case positional:
		lp.sort, lp.index = p.ListSort, new(field+":"+string(b.granularity))
	case p.ListSort != nil:
		return FacetValueList{}, groupingFailed("listSort", "only sort=list takes a list sort")
	}
	q, err := f.listQuery(lp, fixed...)
	if err != nil {
		return FacetValueList{}, onParam(err, "listSort", "sort", "index")
	}
	req := model.BucketRequest{Field: b.model, Text: gg.V(p.Q), Offset: gg.V(p.OffsetParam),
		Limit: cmp.Or(gg.V(p.LimitParam), defaultPageSize), Total: p.Total == nil || *p.Total}
	c := q.Criteria
	req.Order = model.BucketOrder(cmp.Or(gg.V(p.Sort), string(model.BucketOrderCountDesc)))
	if !slices.Contains(facetOrders, req.Order) {
		if req.RefSort, err = rt.refSort(b, string(req.Order)); err != nil {
			return FacetValueList{}, err
		}
		req.Order = model.BucketOrderRef
	}
	if !positional {
		if !q.conjunctive {
			c = q.without(b.owns)
		}
		req.Selected, req.SelectedNames, req.SelectedValues = b.selection(q.groups)
		req.SelectedInPlace = true
	}
	inc, err := rt.itemIncludes(ctx, b, gg.V(p.Item), p.Include)
	if err != nil {
		return FacetValueList{}, err
	}
	page, err := repo.BucketsByCriteria(ctx, c, req)
	if err != nil {
		return FacetValueList{}, err
	}
	values := slice.Map(page.Buckets, func(m model.Bucket) FacetValue {
		o := b.toBucket(m, positional)
		v := FacetValue{Key: o.Key, Label: o.Label, Value: o.Value, Ref: o.Ref, Count: o.Count, Offset: o.Offset, Filter: o.Filter}
		if !positional {
			v.Selected = new(m.Selected)
		}
		return v
	})
	if gg.V(p.Item) {
		if err := rt.addItems(ctx, b, inc, values); err != nil {
			return FacetValueList{}, err
		}
	}
	res := FacetValueList{Items: values, Offset: req.Offset, Limit: req.Limit}
	if req.Total {
		res.Total = new(int(page.Total))
	}
	return res, nil
}

// parseFacetField parses the field and granularity of a facet endpoint, failing on the param at fault.
func (f entityFields) parseFacetField(field string, g *Granularity) (bucketField, error) {
	if key, _ := f.bucketKey(field); len(f.buckets[key]) == 0 {
		return bucketField{}, groupingFailed("field", "cannot group by "+field)
	}
	return f.parseBucketField(field+":"+string(cmp.Or(gg.V(g), GranularityValue)), "granularity")
}

// onParam moves the validation errors on any of from to param.
func onParam(err error, param string, from ...string) error {
	if fe, ok := errors.AsType[*fieldErrors](err); ok {
		for i := range fe.fields {
			if slices.Contains(from, fe.fields[i].Field) {
				fe.fields[i].Field = param
			}
		}
	}
	return err
}

// refFields returns the fields of the entity b's ids name, if any.
func (rt *Router) refFields(b bucketField) (entityFields, bool) {
	switch {
	case b.ref == nil:
	case b.ref.entity == ListFieldsParamsEntityRelease:
		return rt.releases, true
	case b.ref.entity == ListFieldsParamsEntityArtist:
		return rt.artists, true
	}
	return entityFields{}, false
}

// artistRefSorts are the artist sort keys a bucket query reads from the artist row; the others need its stats.
var artistRefSorts = []string{"name", "sortName", "addedAt", "updatedAt"}

// refSort parses raw as sort keys of b's ref entity, returning their criteria sort.
func (rt *Router) refSort(b bucketField, raw string) (string, error) {
	rf, ok := rt.refFields(b)
	if !ok {
		return "", invalidSort("unknown sort")
	}
	keys, err := rf.parseSortKeys(raw)
	if err != nil {
		return "", err
	}
	for _, k := range keys {
		if k.path == "random" || (b.ref.entity == ListFieldsParamsEntityArtist && !slices.Contains(artistRefSorts, k.path)) {
			return "", invalidSort(k.path + " cannot order " + b.path + " values")
		}
	}
	return rf.sortString(keys), nil
}

// itemIncludes parses include for the items of b's values, which only item=true adds.
func (rt *Router) itemIncludes(ctx context.Context, b bucketField, item bool, include *[]string) (includeSet, error) {
	rf, ok := rt.refFields(b)
	switch {
	case !item && include != nil:
		return nil, validationFailed(ValidationError{Field: "include", Message: "needs item=true"})
	case !item:
		return nil, nil
	case !ok:
		return nil, validationFailed(ValidationError{Field: "item", Message: b.path + " values have no item"})
	}
	return rt.includes(ctx, rf, include)
}

// addItems sets the item of each value to the release or artist it names, when the caller can see it.
func (rt *Router) addItems(ctx context.Context, b bucketField, inc includeSet, values []FacetValue) error {
	ids := slice.Map(values, func(v FacetValue) string { return v.Key })
	if len(ids) == 0 {
		return nil
	}
	items := make(map[string]*FacetValue_Item, len(ids))
	if b.ref.entity == ListFieldsParamsEntityRelease {
		albums, err := rt.ds.Album().GetAllByCriteria(ctx, criteria.Criteria{Expression: criteria.All{criteria.Is{"id": ids}, knownAlbum}})
		if err != nil {
			return err
		}
		mbids, err := rt.mbzArtistIDs(ctx, slice.Map(albums, func(al model.Album) model.Participants { return al.Participants }), inc)
		if err != nil {
			return err
		}
		for _, al := range albums {
			items[al.ID] = &FacetValue_Item{}
			if err := items[al.ID].FromRelease(toRelease(al, inc, mbids)); err != nil {
				return err
			}
		}
	} else {
		c := criteria.Criteria{Expression: criteria.Is{"id": ids}, HideUnknownArtist: true}
		artists, err := rt.ds.Artist().GetAllByCriteria(ctx, c, inc.artistFields())
		if err != nil {
			return err
		}
		for _, a := range artists {
			items[a.ID] = &FacetValue_Item{}
			if err := items[a.ID].FromArtist(toArtist(a, inc)); err != nil {
				return err
			}
		}
	}
	for i := range values {
		values[i].Item = items[values[i].Key]
	}
	return nil
}
