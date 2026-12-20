package browse

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/deluan/sanitize"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/str"
)

type FacetRequest struct {
	Criteria       criteria.Criteria
	Field          Field
	Order, RefSort string
	Limit, Offset  int
	Search         *string
	// NumericLabel returns int64 or float64 for numeric values, leaving malformed labels as text.
	NumericLabel func(string) any
	WantTotal    bool
	Selected     func(Bucket) bool
	PinSelected  bool
	// Selection resolves selected initials and zero-count candidates within the caller's libraries.
	Selection *criteria.Criteria
}

type Facet struct {
	Buckets     []Bucket
	TotalValues int
	HasMore     bool
}

// grouping leaves paging to the caller when it needs every label for selection, search or sorting.
func (req FacetRequest) grouping() criteria.Grouping {
	g := criteria.Grouping{Field: req.Field.Column, RefSort: req.RefSort}
	typed := req.Field.Labels != nil || req.NumericLabel != nil && g.Field.Multi
	if req.Search == nil && req.Selected == nil && req.Selection == nil && !typed {
		g.Order, g.Limit, g.Offset = req.Order, req.Limit, req.Offset
	}
	return g
}

func FacetValues(ctx context.Context, repo model.CriteriaGrouper, req FacetRequest) (Facet, error) {
	if req.Order == "list" {
		return req.listValues(ctx, repo)
	}
	g := req.grouping()
	facet, err := req.Field.readFacet(ctx, repo, req.Criteria, g)
	if err != nil {
		return Facet{}, err
	}
	if g.Limit > 0 {
		// Past the end there is no row to carry the total.
		if g.Offset > 0 && len(facet.Buckets) == 0 && req.WantTotal {
			facet.TotalValues, err = req.Field.distinctCount(ctx, repo, req.Criteria)
		}
		return facet, err
	}
	values := facet.Buckets
	if req.Selection != nil {
		values, err = req.applySelection(ctx, repo, values)
		if err != nil {
			return Facet{}, err
		}
	}
	if req.Search != nil {
		values = slices.DeleteFunc(values, func(b Bucket) bool { return !labelMatches(b.Label, *req.Search) })
	}
	if req.RefSort == "" {
		req.sortBuckets(values)
	}
	return req.page(values), nil
}

func (req FacetRequest) page(values []Bucket) Facet {
	var page Facet
	for _, b := range values {
		pos := page.TotalValues
		if b.Count > 0 {
			page.TotalValues++
		}
		if pos < req.Offset {
			continue
		}
		b.Selected = new(req.Selected != nil && req.Selected(b))
		if len(page.Buckets) < req.Limit || req.PinSelected && *b.Selected {
			page.Buckets = append(page.Buckets, b)
		} else {
			page.HasMore = true
		}
	}
	return page
}

func (field Field) readFacet(ctx context.Context, repo model.CriteriaGrouper, c criteria.Criteria, g criteria.Grouping) (Facet, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, g)
	if err != nil {
		return Facet{}, err
	}
	var facet Facet
	for row, err := range rows {
		if err != nil {
			return Facet{}, err
		}
		key := row.Key
		if field.Labels != nil {
			key = field.Labels[key]
		}
		b := field.bucket(key, row.Label)
		b.Count, b.Variants = row.Count, row.Variants
		if b.Key == "" {
			continue
		}
		if g.Limit > 0 {
			b.Selected = new(false)
			facet.TotalValues = row.Total
		}
		facet.Buckets = append(facet.Buckets, b)
	}
	facet.HasMore = facet.TotalValues > g.Offset+len(facet.Buckets)
	return facet, nil
}

func (req *FacetRequest) applySelection(ctx context.Context, repo model.CriteriaGrouper, values []Bucket) ([]Bucket, error) {
	candidates, err := req.Field.readFacet(ctx, repo, *req.Selection, criteria.Grouping{Field: req.Field.Column})
	if err != nil {
		return nil, err
	}
	if req.Field.Column.Granularity == "letter" {
		// Only the stored sort key knows the initial of a title with a custom sort tag.
		req.Selected = func(b Bucket) bool {
			return slices.ContainsFunc(candidates.Buckets, func(c Bucket) bool { return c.Key == b.Key })
		}
	}
	if !req.PinSelected || req.Selected == nil {
		return values, nil
	}
	present := make(map[string]bool, len(values))
	for _, b := range values {
		present[b.Key] = true
	}
	for _, b := range candidates.Buckets {
		if !present[b.Key] && req.Selected(b) {
			b.Count = 0
			values = append(values, b)
		}
	}
	return values, nil
}

func (req FacetRequest) sortBuckets(values []Bucket) {
	if req.NumericLabel != nil {
		for i := range values {
			values[i].number = req.NumericLabel(values[i].Label)
		}
	}

	slices.SortFunc(values, func(a, b Bucket) int {
		if a.Count != b.Count {
			switch req.Order {
			case "-count":
				return cmp.Compare(b.Count, a.Count)
			case "count":
				return cmp.Compare(a.Count, b.Count)
			}
		}
		n := compareBucketLabels(a, b)
		if req.Order == "-label" {
			n = -n
		}
		return cmp.Or(n, cmp.Compare(a.Key, b.Key))
	})
}

func compareBucketLabels(a, b Bucket) int {
	// A tag type change can leave old text values alongside numbers until the next scan.
	_, aText := a.number.(string)
	_, bText := b.number.(string)
	if aText != bText {
		if aText {
			return 1
		}
		return -1
	}
	switch x := a.number.(type) {
	case int64:
		if y, ok := b.number.(int64); ok {
			return cmp.Compare(x, y)
		}
	case float64:
		if y, ok := b.number.(float64); ok {
			return cmp.Compare(x, y)
		}
	}
	return compareLabels(a.Label, b.Label)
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

// canCountDistinct excludes expanded positions and labels that combine or split stored keys.
func (f Field) canCountDistinct() bool {
	return !f.Column.Multi && f.Column.Granularity != "letter" && f.Labels == nil
}

func (req FacetRequest) listValues(ctx context.Context, repo model.CriteriaGrouper) (Facet, error) {
	var page Facet
	c := req.Criteria
	c.Limit, c.Offset = 0, 0
	positions, err := repo.PositionsByCriteria(ctx, c, []criteria.GroupField{req.Field.Column})
	if err != nil {
		return page, err
	}
	b := req.Field
	var run bucketRun
	n, position := 0, 0
	add := func() {
		if run.bucket.Key == "" {
			return
		}
		if n >= req.Offset && len(page.Buckets) < req.Limit {
			page.Buckets = append(page.Buckets, run.bucket)
		}
		n++
	}
	stopAtLimit := !req.WantTotal || b.canCountDistinct()
	for row, err := range positions.Rows {
		if err != nil {
			return Facet{}, err
		}
		run.add(b, row.Key, row.Label, position, add)
		if stopAtLimit && len(page.Buckets) == req.Limit {
			break
		}
		position++
	}
	if !stopAtLimit || len(page.Buckets) < req.Limit {
		add()
	} else if req.WantTotal {
		n, err = b.distinctCount(ctx, repo, req.Criteria)
	}
	if req.WantTotal {
		page.TotalValues = n
	}
	return page, err
}

func (b Field) distinctCount(ctx context.Context, repo model.CriteriaGrouper, c criteria.Criteria) (int, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Field: b.Column, Mode: criteria.GroupDistinctCount})
	if err != nil {
		return 0, err
	}
	for row, err := range rows {
		return row.Count, err
	}
	return 0, nil
}
