package apiv1

import (
	"cmp"
	"context"
	"slices"
	"strings"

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

func (rt *Router) facetValues(ctx context.Context, f entityFields, repo groupRepository, path string, p ListTrackFacetValuesParams) (FacetValueList, error) {
	page := FacetValueList{Limit: cmp.Or(gg.V(p.LimitParam), defaultPageSize), Offset: gg.V(p.OffsetParam)}
	if strings.Contains(path, ":") {
		return page, groupError("field", "use the granularity parameter")
	}
	gran := cmp.Or(gg.V(p.Granularity), GranularityValue)
	b, err := f.bucket(path+":"+string(gran), "granularity")
	if err != nil {
		return page, err
	}
	order := cmp.Or(gg.V(p.Sort), "-count")
	itemFields := rt.artists
	var itemRepo groupRepository
	if path == "release" {
		itemFields, itemRepo = rt.releases, rt.ds.Album()
	} else if b.kind == FieldTypeRef && b.column.Multi && path != "genres" {
		itemRepo = rt.ds.Artist()
	}
	if gg.V(p.Item) && itemRepo == nil {
		return page, groupError("item", "only releases and artists have items")
	}
	if p.Include != nil && !gg.V(p.Item) {
		return page, groupError("include", "include requires item=true")
	}
	inc, err := rt.includes(ctx, itemFields, p.Include)
	if err != nil {
		return page, err
	}
	lp := listParams{Filter: p.Filter, Ids: p.Ids, Q: p.ListQ, Sort: p.ListSort, FacetMode: p.FacetMode}
	if p.ListSort != nil && order != "list" {
		return page, groupError("listSort", "listSort requires sort=list")
	}
	if order == "list" && p.Q != nil {
		return page, groupError("q", "sort=list does not support q")
	}
	if _, err := f.parseSort(gg.V(p.ListSort)); err != nil {
		return page, groupError("listSort", "invalid list order")
	}
	if _, err := f.parseFilters(gg.V(lp.Filter)); err != nil {
		return page, err
	}
	needTotal := p.Total == nil || *p.Total
	if err := loadFacetValues(ctx, f, repo, itemFields, itemRepo, path, b, order, lp, p.Q, &page, needTotal); err != nil {
		return page, err
	}
	if gg.V(p.Item) && len(page.Items) > 0 {
		err = rt.facetItems(ctx, page.Items, path, inc)
	}
	return page, err
}

func loadFacetValues(ctx context.Context, f entityFields, repo groupRepository, itemFields entityFields, itemRepo groupRepository, path string, b bucketField, order string, lp listParams, q *string, page *FacetValueList, needTotal bool) error {
	if order == "list" {
		return b.listValues(ctx, f, repo, lp, page, needTotal)
	}
	own, rest := f.splitFacetFilters(b, gg.V(lp.Filter))
	sqlOrder, refSort, err := parseFacetOrder(itemFields, itemRepo, path, order)
	if err != nil {
		return err
	}
	if q == nil && len(own) == 0 && b.canSQLFacet() && (sqlOrder != "ref" || itemRepo != nil) {
		return f.sqlFacetPage(ctx, repo, lp, b, sqlOrder, refSort, page, needTotal)
	}
	buckets, err := f.facetBuckets(ctx, repo, lp, b, own, rest, false)
	if err != nil {
		return err
	}
	if q != nil {
		buckets = slices.DeleteFunc(buckets, func(b Bucket) bool { return !labelMatches(gg.V(b.Label), *q) })
	}
	if sqlOrder == "ref" {
		if err := orderByRef(ctx, itemFields, itemRepo, buckets, order); err != nil {
			return err
		}
	} else {
		sortBuckets(buckets, sqlOrder)
	}
	if needTotal {
		page.Total = new(len(buckets))
	}
	buckets = buckets[min(page.Offset, len(buckets)):]
	for _, b := range buckets[:min(page.Limit, len(buckets))] {
		page.Items = append(page.Items, facetValue(b))
	}
	return nil
}

func (f entityFields) sqlFacetPage(ctx context.Context, repo groupRepository, lp listParams, b bucketField, sqlOrder, refSort string, page *FacetValueList, needTotal bool) error {
	c, err := f.listCriteria(lp)
	if err != nil {
		return err
	}
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{
		Fields: []criteria.GroupField{b.column}, Counts: true,
		Order: sqlOrder, RefSort: refSort, Limit: page.Limit, Offset: page.Offset,
	})
	if err != nil {
		return err
	}
	total := 0
	for row, err := range rows {
		if err != nil {
			return err
		}
		bucket, ok := b.bucketFromAgg(row)
		if !ok {
			continue
		}
		bucket.Selected = new(false)
		page.Items = append(page.Items, facetValue(bucket))
		total = row.Total
	}
	if needTotal {
		if len(page.Items) == 0 && page.Offset > 0 {
			counts, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Fields: []criteria.GroupField{b.column}, DistinctCount: true})
			if err != nil {
				return err
			}
			for row, err := range counts {
				if err != nil {
					return err
				}
				total = row.Count
			}
		}
		page.Total = new(total)
	}
	return nil
}

func facetValue(b Bucket) FacetValue {
	return FacetValue{Key: b.Key, Label: b.Label, Count: b.Count, Offset: b.Offset,
		Ref: b.Ref, Value: b.Value, Selected: b.Selected, Filter: b.Filter}
}

func parseFacetOrder(itemFields entityFields, itemRepo groupRepository, path, order string) (sqlOrder, refSort string, err error) {
	switch order {
	case "label", "-label", "count", "-count":
		return order, "", nil
	default:
		if itemRepo == nil || order == "random" {
			return "", "", invalidSort("unsupported facet sort")
		}
		if path != "release" {
			for key := range strings.SplitSeq(order, ",") {
				switch strings.TrimPrefix(key, "-") {
				case "name", "sortName", "addedAt", "updatedAt":
				default:
					return "", "", invalidSort("unsupported artist sort")
				}
			}
		}
		refSort, err = itemFields.parseSort(order)
		if err != nil {
			return "", "", err
		}
		return "ref", refSort, nil
	}
}

func orderByRef(ctx context.Context, f entityFields, repo groupRepository, buckets []Bucket, order string) error {
	c, err := f.listCriteria(listParams{Sort: &order})
	if err != nil {
		return err
	}
	if len(buckets) < 2 {
		return nil
	}
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{})
	if err != nil {
		return err
	}
	rank := make(map[string]int, len(buckets))
	for _, b := range buckets {
		rank[b.Key] = len(buckets)
	}
	next := 0
	for row, err := range rows {
		if err != nil {
			return err
		}
		if _, ok := rank[row.ID]; ok {
			rank[row.ID] = next
			next++
			if next == len(buckets) {
				break
			}
		}
	}
	slices.SortFunc(buckets, func(a, b Bucket) int {
		return cmp.Or(cmp.Compare(rank[a.Key], rank[b.Key]), cmp.Compare(a.Key, b.Key))
	})
	return nil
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
		values[i].Item = items[values[i].Key]
	}
	return nil
}
