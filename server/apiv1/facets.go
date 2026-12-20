package apiv1

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/deluan/sanitize"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/str"
)

func (f entityFields) listFacets(ctx context.Context, repo groupRepository, p listParams) (*map[string]Facet, error) {
	out := make(map[string]Facet)
	for _, raw := range *p.Facets {
		field, err := f.bucket(raw, "facets")
		if err != nil {
			return nil, err
		}
		values, err := f.facetBuckets(ctx, repo, p, field, true)
		if err != nil {
			return nil, err
		}
		sortBuckets(values, "-count")
		limit := cmp.Or(gg.V(p.FacetLimit), 10)
		var facet Facet
		for i, b := range values {
			if b.Count > 0 {
				facet.TotalValues++
			}
			if i < limit || gg.V(b.Selected) {
				facet.Buckets = append(facet.Buckets, b)
			} else {
				facet.HasMore = true
			}
		}
		out[raw] = facet
	}
	return &out, nil
}

func (f entityFields) ownsFilter(b bucketField, path string) bool {
	if b.path == path || b.path+".name" == path || b.path+".id" == path {
		return true
	}
	// A tag or participant can also have a dedicated path, such as genres or releaseArtists.
	_, name, _ := f.queryField(path)
	return b.column.Multi && (name == b.column.Name || name == b.column.Name+"_id")
}

// facetBuckets separates filters on the facet itself from filters on other dimensions.
func (f entityFields) facetBuckets(ctx context.Context, repo groupRepository, p listParams, field bucketField, pin bool) ([]Bucket, error) {
	var own, rest []string
	for _, raw := range gg.V(p.Filter) {
		path, _, _ := strings.Cut(raw, ":")
		if f.ownsFilter(field, path) {
			own = append(own, raw)
		} else {
			rest = append(rest, raw)
		}
	}
	if gg.V(p.FacetMode) != FacetModeConjunctive {
		p.Filter = &rest
	}
	c, err := f.listCriteria(p)
	if err != nil {
		return nil, err
	}
	values, err := countBuckets(ctx, repo, c, field)
	if err != nil {
		return nil, err
	}
	// Resolve zero-count selections through the caller's libraries, never from the supplied ids alone.
	if pin && len(own) > 0 && (len(rest) > 0 || p.Q != nil || p.Ids != nil) {
		visible, err := f.listCriteria(listParams{Filter: &own})
		if err != nil {
			return nil, err
		}
		candidates, err := countBuckets(ctx, repo, visible, field)
		if err != nil {
			return nil, err
		}
		for key, b := range candidates {
			if _, exists := values[key]; !exists && field.selected(b, own) {
				b.Count = 0
				values[key] = b
			}
		}
	}
	out := make([]Bucket, 0, len(values))
	for _, b := range values {
		b.Selected = new(field.selected(b, own))
		out = append(out, b)
	}
	return out, nil
}

func countBuckets(ctx context.Context, repo groupRepository, c criteria.Criteria, field bucketField) (map[string]Bucket, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Fields: []criteria.GroupField{field.column}, Counts: true})
	if err != nil {
		return nil, err
	}
	values := make(map[string]Bucket)
	for row, err := range rows {
		if err != nil {
			return nil, err
		}
		key := field.key(row.Key, row.Label)
		if key == "" {
			continue
		}
		b, ok := values[key]
		if !ok {
			b = field.bucket(key, row.Label)
		}
		if row.Variants && field.kind == FieldTypeString {
			b.Filter = nil
		}
		b.Count += row.Count
		values[key] = b
	}
	return values, nil
}

func (f bucketField) selected(b Bucket, filters []string) bool {
	for _, raw := range filters {
		path, value, _ := strings.Cut(raw, ":")
		op, arg, found := strings.Cut(value, ":")
		var picks []string
		switch {
		case !found || !FilterOperator(op).Valid():
			picks = []string{value}
		case op == "eq":
			picks = []string{arg}
		case op == "in":
			picks, _ = splitList(arg)
		case op == "between" && gg.V(b.Filter) == raw:
			return true
		}
		for _, pick := range picks {
			if f.matchesPick(b, path, pick) {
				return true
			}
		}
	}
	return false
}

func (f bucketField) matchesPick(b Bucket, path, pick string) bool {
	if strings.HasSuffix(path, ".id") {
		return pick == b.Key
	}
	label := gg.V(b.Label)
	switch {
	case f.path == "audio.codec":
		return strings.ToLower(pick) == label
	case f.kind == FieldTypeUuid || f.column.Multi && hasTagIDs(f.column.Name):
		return strings.EqualFold(pick, label)
	default:
		return pick == label || f.gran != GranularityValue && f.key(pick, pick) == b.Key
	}
}

func sortBuckets(values []Bucket, order string) {
	slices.SortFunc(values, func(a, b Bucket) int {
		if a.Count != b.Count {
			switch order {
			case "-count":
				return cmp.Compare(b.Count, a.Count)
			case "count":
				return cmp.Compare(a.Count, b.Count)
			}
		}
		n := cmp.Compare(strings.ToLower(gg.V(a.Label)), strings.ToLower(gg.V(b.Label)))
		if order == "-label" {
			n = -n
		}
		return cmp.Or(n, cmp.Compare(a.Key, b.Key))
	})
}

func labelMatches(label, query string) bool {
	words := func(text string) []string {
		return strings.Fields(str.FTSPunctStrip.ReplaceAllString(strings.ToLower(sanitize.Accents(text)), " "))
	}
	names := words(label)
	for _, q := range words(query) {
		if !slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(name, q) }) {
			return false
		}
	}
	return true
}

func (b bucketField) listValues(ctx context.Context, f entityFields, repo groupRepository, p listParams, page *FacetValueList, total bool) error {
	c, err := f.listCriteria(p)
	if err != nil {
		return err
	}
	rows, err := f.positionRows(ctx, repo, c, []bucketField{b}, gg.V(p.Sort), "listSort")
	if err != nil {
		return err
	}
	var run bucketRun
	n, position := 0, 0
	add := func() {
		if run.bucket.Key == "" {
			return
		}
		if n >= page.Offset && len(page.Items) < page.Limit {
			page.Items = append(page.Items, facetValue(run.bucket))
		}
		n++
	}
	for row, err := range rows {
		if err != nil {
			return err
		}
		run.add(b, row.Key, row.Label, position, add)
		if !total && len(page.Items) == page.Limit {
			return nil
		}
		position++
	}
	add()
	if total {
		page.Total = &n
	}
	return nil
}
