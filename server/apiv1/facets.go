package apiv1

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/deluan/sanitize"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/str"
)

// needsTypedLabels identifies values whose API order differs from their stored order.
func (b bucketField) needsTypedLabels() bool {
	return b.path == "explicitStatus" || b.column.Multi && (b.kind == FieldTypeInteger || b.kind == FieldTypeNumber)
}

func (f entityFields) listFacets(ctx context.Context, repo model.CriteriaAggregator, p listParams) (*map[string]Facet, error) {
	out := make(map[string]Facet)
	limit := cmp.Or(gg.V(p.FacetLimit), 10)
	for _, raw := range *p.Facets {
		field, err := f.bucket(raw, "facets")
		if err != nil {
			return nil, err
		}
		out[raw], err = f.facet(ctx, repo, p, field, facetParams{order: "-count", limit: limit, pinSelected: true})
		if err != nil {
			return nil, err
		}
	}
	return &out, nil
}

type facetParams struct {
	order, refSort string
	limit, offset  int
	search         *string
	pinSelected    bool
}

// facet pages in SQL unless selection, label search or typed ordering needs the complete set.
func (f entityFields) facet(ctx context.Context, repo model.CriteriaAggregator, p listParams, field bucketField, opts facetParams) (Facet, error) {
	own, rest := f.splitFacetFilters(field, gg.V(p.Filter))
	if gg.V(p.FacetMode) != FacetModeConjunctive {
		p.Filter = &rest
	}
	c, err := f.listCriteria(p)
	if err != nil {
		return Facet{}, err
	}
	g := criteria.Grouping{Field: field.column, Mode: criteria.GroupCounts, Order: opts.order, RefSort: opts.refSort}
	if opts.search == nil && len(own) == 0 && !field.needsTypedLabels() {
		g.Limit, g.Offset = opts.limit, opts.offset
		page, err := field.orderedFacet(ctx, repo, c, g)
		if err == nil && g.Offset > 0 && len(page.Buckets) == 0 && p.wantTotal() {
			page.TotalValues, err = field.distinctCount(ctx, repo, c)
		}
		return page, err
	}

	var values []Bucket
	if g.RefSort != "" {
		// The join already provides reference order, even when filtering labels in Go.
		all, err := field.orderedFacet(ctx, repo, c, g)
		if err != nil {
			return Facet{}, err
		}
		values = all.Buckets
	} else {
		var pin []string
		if opts.pinSelected && (len(rest) > 0 || p.Q != nil || p.Ids != nil) {
			pin = own
		}
		values, err = f.facetBuckets(ctx, repo, c, field, pin)
		if err != nil {
			return Facet{}, err
		}
	}
	if opts.search != nil {
		values = slices.DeleteFunc(values, func(b Bucket) bool { return !labelMatches(gg.V(b.Label), *opts.search) })
	}
	// RefSort buckets are already in order.
	if g.RefSort == "" {
		sortBuckets(values, opts.order)
	}
	return opts.page(field, values, own), nil
}

func (opts facetParams) page(field bucketField, values []Bucket, own []string) Facet {
	var page Facet
	for _, b := range values {
		pos := page.TotalValues
		if b.Count > 0 {
			page.TotalValues++
		}
		if pos < opts.offset {
			continue
		}
		b.Selected = new(field.selected(b, own))
		if len(page.Buckets) < opts.limit || opts.pinSelected && *b.Selected {
			page.Buckets = append(page.Buckets, b)
		} else {
			page.HasMore = true
		}
	}
	return page
}

func (field bucketField) orderedFacet(ctx context.Context, repo model.CriteriaAggregator, c criteria.Criteria, g criteria.Grouping) (Facet, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, g)
	if err != nil {
		return Facet{}, err
	}
	var facet Facet
	for row, err := range rows {
		if err != nil {
			return Facet{}, err
		}
		if b := field.bucketFromAgg(row); b.Key != "" {
			b.Selected = new(false)
			facet.Buckets = append(facet.Buckets, b)
			facet.TotalValues = row.Total
		}
	}
	facet.HasMore = facet.TotalValues > g.Offset+len(facet.Buckets)
	return facet, nil
}

func (f entityFields) ownsFilter(b bucketField, path string) bool {
	if b.path == path || b.path+".name" == path || b.path+".id" == path {
		return true
	}
	// A tag or participant can also have a dedicated path, such as genres or releaseArtists.
	_, name, _ := f.queryField(path)
	return b.column.Multi && (name == b.column.Name || name == b.column.Name+"_id")
}

func (f entityFields) splitFacetFilters(field bucketField, filters []string) (own, rest []string) {
	for _, raw := range filters {
		path, _, _ := strings.Cut(raw, ":")
		if f.ownsFilter(field, path) {
			own = append(own, raw)
		} else {
			rest = append(rest, raw)
		}
	}
	return own, rest
}

func (f entityFields) facetBuckets(ctx context.Context, repo model.CriteriaAggregator, c criteria.Criteria, field bucketField, pin []string) ([]Bucket, error) {
	values, err := countBuckets(ctx, repo, c, field)
	if err != nil {
		return nil, err
	}
	// Resolve zero-count selections through the caller's libraries, never from the supplied ids alone.
	if len(pin) > 0 {
		visible, err := f.listCriteria(listParams{Filter: &pin})
		if err != nil {
			return nil, err
		}
		candidates, err := countBuckets(ctx, repo, visible, field)
		if err != nil {
			return nil, err
		}
		for key, b := range candidates {
			if _, exists := values[key]; !exists && field.selected(b, pin) {
				b.Count = 0
				values[key] = b
			}
		}
	}
	return slices.Collect(maps.Values(values)), nil
}

func countBuckets(ctx context.Context, repo model.CriteriaAggregator, c criteria.Criteria, field bucketField) (map[string]Bucket, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Field: field.column, Mode: criteria.GroupCounts})
	if err != nil {
		return nil, err
	}
	values := make(map[string]Bucket)
	for row, err := range rows {
		if err != nil {
			return nil, err
		}
		b := field.bucketFromAgg(row)
		if b.Key == "" {
			continue
		}
		if prev, exists := values[b.Key]; exists {
			if prev.Filter == nil || b.Filter == nil {
				b.Filter = nil
			}
			b.Count += prev.Count
		}
		values[b.Key] = b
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
		n := compareBucketLabels(a, b)
		if order == "-label" {
			n = -n
		}
		return cmp.Or(n, cmp.Compare(a.Key, b.Key))
	})
}

func compareBucketLabels(a, b Bucket) int {
	switch x := a.Value.(type) {
	case int64:
		if y, ok := b.Value.(int64); ok {
			return cmp.Compare(x, y)
		}
	case float64:
		if y, ok := b.Value.(float64); ok {
			return cmp.Compare(x, y)
		}
	}
	return compareLabels(gg.V(a.Label), gg.V(b.Label))
}

// compareLabels matches SQLite NOCASE when a selection or search moves sorting to Go.
func compareLabels(a, b string) int {
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			return c + ('a' - 'A')
		}
		return c
	}
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			if n := cmp.Compare(lower(a[i]), lower(b[i])); n != 0 {
				return n
			}
		}
	}
	return cmp.Compare(len(a), len(b))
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

func (b bucketField) listValues(ctx context.Context, f entityFields, repo model.CriteriaAggregator, p listParams, page *FacetValueList) error {
	c, err := f.listCriteria(p)
	if err != nil {
		return err
	}
	planned, fields, err := f.planPositions(c, []bucketField{b}, gg.V(p.Sort), "listSort")
	if err != nil {
		return err
	}
	planned.Limit, planned.Offset = 0, 0
	positions, err := repo.PositionsByCriteria(ctx, planned, fields)
	if err != nil {
		return err
	}
	total := p.wantTotal()
	canCountDistinct := !b.column.Multi && b.gran != GranularityLetter && !b.needsTypedLabels()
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
	stopAtLimit := !total || canCountDistinct
	for row, err := range positions.Rows {
		if err != nil {
			return err
		}
		run.add(b, row.Key, row.Label, position, add)
		if stopAtLimit && len(page.Items) == page.Limit {
			break
		}
		position++
	}
	if !stopAtLimit || len(page.Items) < page.Limit {
		add()
	} else if total {
		n, err = b.distinctCount(ctx, repo, c)
	}
	if total {
		page.Total = &n
	}
	return err
}

func (b bucketField) distinctCount(ctx context.Context, repo model.CriteriaAggregator, c criteria.Criteria) (int, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Field: b.column, Mode: criteria.GroupDistinctCount})
	if err != nil {
		return 0, err
	}
	for row, err := range rows {
		return row.Count, err
	}
	return 0, nil
}
