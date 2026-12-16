package apiv1

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

// maxIndexBuckets is the most buckets an index returns; past it, the index has more.
const maxIndexBuckets = 500

const defaultFacetLimit = 10

// bucketField is a parsed field[:granularity] of a grouping param.
type bucketField struct {
	path        string // as requested: "year", "release", "participants.composer", "tags.mood"
	granularity Granularity
	ref         *refConfig // nil for scalars
	multi       bool
	t           FieldType // FieldTypeRef for refs
	model       model.BucketField
	filterable  bool     // whether the list accepts the filter its buckets would send
	refPaths    []string // the ref paths whose ids are a ref's values: artists and participants.artist on tracks
}

// parseBucketField parses raw, failing with a validation problem on param.
func (f entityFields) parseBucketField(raw, param string) (bucketField, error) {
	path, g, _ := strings.Cut(raw, ":")
	b := bucketField{path: path, granularity: Granularity(cmp.Or(g, string(GranularityValue)))}
	key, field := f.bucketKey(path)
	if len(f.buckets[key]) == 0 {
		return b, groupingFailed(param, fmt.Sprintf("%q cannot group", path))
	}
	if !slices.Contains(f.buckets[key], b.granularity) {
		return b, groupingFailed(param, fmt.Sprintf("%q has no granularity %q", path, b.granularity))
	}
	b.multi, b.t = f.multi[key], f.types[key]
	if ref, isRef := f.refs[key]; isRef {
		b.ref, b.t, b.refPaths = &ref, FieldTypeRef, f.refPaths(field)
	}
	b.model = model.BucketField{Field: field, Granularity: model.Granularity(b.granularity), NullValues: f.nullValues(key)}
	b.filterable = f.allowsFilter(b.filterPath(), gg.If(b.granularity == GranularityValue, FilterOperatorEq, FilterOperatorBetween))
	return b, nil
}

// filterPath is the path the bucket's filter names: a ref's id, or the field itself.
func (b bucketField) filterPath() string {
	return b.path + gg.If(b.ref != nil, ".id", "")
}

// refPaths lists the ref paths whose ids are the values of field.
func (f entityFields) refPaths(field string) []string {
	var paths []string
	for path := range f.refs {
		if f.criteria[path+".id"] == field {
			paths = append(paths, path)
		}
	}
	for name, role := range apiRoles() {
		if role.String()+"_id" == field {
			paths = append(paths, "participants."+name)
		}
	}
	if tag, ok := strings.CutSuffix(field, "_id"); ok && f.queryableTagName(tag) {
		paths = append(paths, "tags."+tag)
	}
	return paths
}

// owns reports whether a filter on path narrows b's own values: its field, or a ref's id, name or subRole under
// any path naming the same refs.
func (b bucketField) owns(path string) bool {
	if b.ref == nil {
		return path == b.path
	}
	return slices.ContainsFunc(b.refPaths, func(ref string) bool {
		member, ok := strings.CutPrefix(path, ref)
		return ok && slices.Contains([]string{"", ".id", ".name", ".subRole"}, member)
	})
}

// selection returns what the filters on b pick: a ref's keys and names, a scalar's values, and the periods whose
// bucket filters a filter equals.
func (b bucketField) selection(groups []filterGroup) (keys, names []string, values []any) {
	for _, g := range groups {
		if !b.owns(g.path) {
			continue
		}
		for _, t := range g.terms {
			list, isList := t.value.([]any)
			if !isList {
				list = []any{t.value}
			}
			switch {
			case t.op == FilterOperatorBetween && b.granularity != GranularityValue:
				if key, ok := b.periodKey(list[0]); ok && gg.V(b.filter(model.Bucket{Key: key, Value: key})) == t.raw {
					keys = append(keys, key)
				}
			case t.op != FilterOperatorEq && t.op != FilterOperatorIn:
			case t.field == b.model.Field && b.ref != nil:
				keys = append(keys, slice.Map(list, valueText)...)
			case t.field == b.model.Field && b.granularity == GranularityValue:
				values = append(values, list...)
			case b.ref != nil && strings.HasSuffix(g.path, ".name"):
				names = append(names, slice.Map(list, valueText)...)
			}
		}
	}
	return keys, names, values
}

// periodKey returns the key of the period that starts at low, a filter value.
func (b bucketField) periodKey(low any) (string, bool) {
	if t, ok := low.(time.Time); ok {
		p, ok := periods[b.granularity]
		return t.Format(p.layout), ok
	}
	return valueText(low), true
}

func (f entityFields) allowsFilter(path string, op FilterOperator) bool {
	key, _, t := f.filterField(path)
	ops, _ := f.operators(key, t)
	return slices.Contains(ops, op)
}

// grouping parses the sections and index params, and returns the sort keys led by each section level in turn, so
// every section and index bucket is one run of the list.
func (f entityFields) grouping(p listParams, keys []sortKey) ([]bucketField, *bucketField, []sortKey, error) {
	var sections []bucketField
	for _, raw := range gg.V(p.sections) {
		b, err := f.parseBucketField(raw, "sections")
		if err != nil {
			return nil, nil, nil, err
		}
		sections = append(sections, b)
	}
	switch {
	case len(sections) > 0 && keys[0].path == "random":
		return nil, nil, nil, groupingFailed("sections", "a random order has no sections")
	case len(slice.Filter(sections, func(b bucketField) bool { return b.multi })) > 1:
		return nil, nil, nil, groupingFailed("sections", "only one level can be multi-valued")
	case len(sections) == 2 && sections[0].granularity != GranularityValue && sections[1].path != sections[0].path:
		// The rows sort by the field's own value, so another field's groups would split across those values.
		return nil, nil, nil, groupingFailed("sections", "only "+sections[0].path+" can come after "+
			sections[0].path+":"+string(sections[0].granularity))
	}
	var leading []sortKey
	for _, b := range sections {
		var lead []sortKey
		var err error
		if b.multi {
			lead, keys, err = expandWith(keys, b)
		} else {
			lead, keys, err = f.leadWith(keys, b)
		}
		if err != nil {
			return nil, nil, nil, err
		}
		// A field an earlier level sorts by is already in order, and a repeated term costs SQLite its index order.
		for _, k := range lead {
			if !slices.ContainsFunc(leading, func(l sortKey) bool { return l.field == k.field }) {
				leading = append(leading, k)
			}
		}
	}
	keys = append(leading, keys...)
	if p.index == nil {
		return sections, nil, keys, nil
	}
	index, err := f.parseBucketField(*p.index, "index")
	if err != nil {
		return nil, nil, nil, err
	}
	// A random key never leads, and a multi-valued field leads only the list it expands.
	leads := f.leads(keys[0], index)
	if index.multi {
		leads = len(sections) > 0 && sections[0].path == index.path
	}
	if !leads {
		return nil, nil, nil, groupingFailed("index", "must be the first sections field or the first sort key")
	}
	return sections, &index, keys, nil
}

// leadWith splits keys into the section field b's leading keys and the rest. A scalar leads in its key's direction,
// else ascending; a ref leads with the keys through it, else its name, and sortString adds its id.
func (f entityFields) leadWith(keys []sortKey, b bucketField) (lead, rest []sortKey, err error) {
	run := 0
	for run < len(keys) && f.leads(keys[run], b) {
		run++
	}
	switch {
	case run > 0:
		return keys[:run], keys[run:], nil
	case b.ref == nil && slices.ContainsFunc(keys, func(k sortKey) bool { return f.leads(k, b) }):
		return nil, nil, groupingFailed("sections", "the sort must start with "+b.path)
	case b.ref == nil:
		return []sortKey{{path: b.path, field: b.model.Field}}, keys, nil
	}
	first := sortKey{path: b.path, field: b.model.Field}
	if name := b.path + ".name"; f.sortable[name] {
		first = sortKey{path: name, field: f.criteria[name]}
	}
	return []sortKey{first}, keys, nil
}

// expandWith splits keys into the lead of the multi-valued section field b, sorted by its values' names, and the rest.
// A leading name key sets the direction, else ascending; a name key elsewhere would split a value's rows.
func expandWith(keys []sortKey, b bucketField) (lead, rest []sortKey, err error) {
	byName := func(k sortKey) bool { return k.path == b.path+".name" || k.path == b.path }
	first := sortKey{path: b.path + ".name", field: b.model.Field}
	if len(keys) > 0 && byName(keys[0]) {
		first.desc, keys = keys[0].desc, keys[1:]
	}
	if slices.ContainsFunc(keys, byName) {
		return nil, nil, groupingFailed("sections", "the sort must start with "+b.path+".name")
	}
	return []sortKey{first}, keys, nil
}

// leads reports whether sorting by k first keeps each bucket of b together.
func (f entityFields) leads(k sortKey, b bucketField) bool {
	if b.ref != nil {
		return k.path == b.path || f.singleRef(k.path) == b.path
	}
	return k.field == b.model.Field
}

// bucketKey resolves a bucket field path to its catalog key and its criteria field: a ref's id field.
func (f entityFields) bucketKey(path string) (key, field string) {
	if key, field, dynamic := f.expand(path + ".id"); dynamic {
		return strings.TrimSuffix(key, ".id"), field
	}
	if _, isRef := f.refs[path]; isRef {
		return path, f.criteria[path+".id"]
	}
	return path, f.criteria[path]
}

// nullValues lists the stored values the response sends as null, besides NULL and "".
func (f entityFields) nullValues(key string) []any {
	if key == "displayArtist" || key == "displayReleaseArtist" {
		return []any{consts.UnknownArtist}
	}
	if zero, ok := f.nullZero(key, f.types[key]); ok {
		return []any{zero}
	}
	return nil
}

func groupingFailed(param, msg string) error {
	return validationFailed(ValidationError{Field: param, Message: msg})
}

// toBucket converts a bucket of the field; positional buckets follow the list order and carry their offset, the
// others whether the filters select them.
func (b bucketField) toBucket(m model.Bucket, positional bool) Bucket {
	out := Bucket{Key: b.apiText(m.Key), Count: int(m.Count), Filter: b.filter(m)}
	if positional {
		out.Offset = new(int(m.Offset))
	} else {
		out.Selected = new(m.Selected)
	}
	switch {
	case m.Null:
	case b.ref != nil:
		out.Ref, out.Label = &EntityRef{Id: m.Key, Name: m.Name}, new(m.Name)
	case b.granularity == GranularityLetter:
		out.Label = new(gg.If(strings.HasPrefix(m.Key, "#"), "#", m.Key))
	default:
		out.Value = b.apiValue(m.Value)
		out.Label = new(valueText(out.Value) + gg.If(b.granularity == GranularityDecade, "s", ""))
	}
	return out
}

// toSection converts a section of the first of levels, with the second level's sections nested.
func toSection(levels []bucketField, m model.Section) Section {
	o := levels[0].toBucket(m.Bucket, true)
	s := Section{Key: o.Key, Label: o.Label, Value: o.Value, Ref: o.Ref, Count: o.Count, Offset: o.Offset, Filter: o.Filter}
	if len(levels) > 1 {
		s.Sections = new(slice.Map(m.Sections, func(in model.Section) Bucket { return levels[1].toBucket(in.Bucket, true) }))
	}
	return s
}

// expansion returns the multi-valued section field, which expands the list, or nil.
func expansion(sections []bucketField) *bucketField {
	i := slices.IndexFunc(sections, func(b bucketField) bool { return b.multi })
	if i < 0 {
		return nil
	}
	return &sections[i]
}

// apiValue maps a stored value to the one the response sends.
func (b bucketField) apiValue(v any) any {
	if s, ok := v.(string); ok {
		return b.apiText(s)
	}
	return v
}

func (b bucketField) apiText(s string) string {
	if sent, ok := explicitStatuses[s]; ok && b.path == "explicitStatus" {
		return sent
	}
	return s
}

func valueText(v any) string {
	switch v := v.(type) {
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		return v
	}
	return fmt.Sprint(v)
}

// filter returns the list filter that selects exactly the bucket's rows, or nil when none does.
func (b bucketField) filter(m model.Bucket) *string {
	if !b.filterable || m.Null || m.Mixed || b.granularity == GranularityLetter {
		return nil
	}
	if b.ref != nil {
		return new(b.filterPath() + ":" + m.Key)
	}
	v := valueText(b.apiValue(m.Value))
	if b.granularity == GranularityValue {
		return new(b.path + ":eq:" + v)
	}
	low, high, ok := b.period(v)
	if !ok {
		return nil
	}
	return new(b.path + ":between:" + low + "," + high)
}

// period returns the first and last values of the period v names, in the filter syntax of the field's type.
func (b bucketField) period(v string) (low, high string, ok bool) {
	if b.t == FieldTypeInteger {
		start, err := strconv.Atoi(v)
		return v, strconv.Itoa(start + 9), err == nil
	}
	p := periods[b.granularity]
	start, err := time.Parse(p.layout, v)
	if err != nil {
		return "", "", false
	}
	end := start.AddDate(p.years, p.months, p.days)
	if b.t == FieldTypeDate {
		// Partial dates compare as text, so the year alone is the lowest value of its period.
		return v, end.AddDate(0, 0, -1).Format(time.DateOnly), true
	}
	return start.Format(time.DateOnly), end.Add(-time.Millisecond).Format("2006-01-02T15:04:05.000Z"), true
}

// periods holds the layout of each date granularity's values, and the length of its periods.
var periods = map[Granularity]struct {
	layout              string
	years, months, days int
}{
	GranularityDecade: {"2006", 10, 0, 0},
	GranularityYear:   {"2006", 1, 0, 0},
	GranularityMonth:  {"2006-01", 0, 1, 0},
	GranularityDay:    {time.DateOnly, 0, 0, 1},
}

type bucketRepo interface {
	BucketsByCriteria(ctx context.Context, c criteria.Criteria, req model.BucketRequest) (model.BucketPage, error)
	SectionsByCriteria(ctx context.Context, c criteria.Criteria, levels []model.BucketField) ([]model.Section, error)
	StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []model.StatField) (map[string]model.FieldStats, error)
}

// listBlocks holds the grouping blocks of a list response.
type listBlocks struct {
	expandedBy *string
	sections   *[]Section
	index      *BucketIndex
	facets     *map[string]Facet
	stats      *map[string]FieldStats
}

// blocks computes the grouping blocks q asks for.
func (q listQuery) blocks(ctx context.Context, repo bucketRepo) (listBlocks, error) {
	var res listBlocks
	if q.index != nil {
		page, err := repo.BucketsByCriteria(ctx, q.Criteria,
			model.BucketRequest{Field: q.index.model, Order: model.BucketOrderList, Limit: maxIndexBuckets + 1})
		if err != nil {
			return res, err
		}
		buckets := page.Buckets[:min(len(page.Buckets), maxIndexBuckets)]
		res.index = &BucketIndex{
			Field: q.index.path, Granularity: q.index.granularity, HasMore: len(page.Buckets) > maxIndexBuckets,
			Buckets: slice.Map(buckets, func(m model.Bucket) Bucket { return q.index.toBucket(m, true) }),
		}
	}
	if len(q.facets) > 0 {
		facets := make(map[string]Facet, len(q.facets))
		for raw, b := range q.facets {
			facet, err := q.facet(ctx, repo, b)
			if err != nil {
				return res, err
			}
			facets[raw] = facet
		}
		res.facets = &facets
	}
	if len(q.stats) > 0 {
		all, err := repo.StatsByCriteria(ctx, q.Criteria, slice.Map(q.stats, func(s statField) model.StatField { return s.model }))
		if err != nil {
			return res, err
		}
		stats := make(map[string]FieldStats, len(q.stats))
		for _, s := range q.stats {
			stats[s.path] = s.toStats(all[s.model.Field])
		}
		res.stats = &stats
	}
	if len(q.sections) > 0 {
		if b := expansion(q.sections); b != nil {
			res.expandedBy = &b.path
		}
		res.sections = new([]Section{})
		// A Limit of 0 is the whole list to the criteria, but no items to the client.
		if q.Limit == 0 {
			return res, nil
		}
		levels := slice.Map(q.sections, func(b bucketField) model.BucketField { return b.model })
		sections, err := repo.SectionsByCriteria(ctx, q.Criteria, levels)
		if err != nil {
			return res, err
		}
		*res.sections = slice.Map(sections, func(m model.Section) Section { return toSection(q.sections, m) })
	}
	return res, nil
}

// facet counts the list's items per value of b, without the list's filters on b unless the mode is conjunctive.
func (q listQuery) facet(ctx context.Context, repo bucketRepo, b bucketField) (Facet, error) {
	c := q.Criteria
	if !q.conjunctive {
		c = q.without(b.owns)
	}
	keys, names, values := b.selection(q.groups)
	page, err := repo.BucketsByCriteria(ctx, c, model.BucketRequest{Field: b.model, Order: model.BucketOrderCountDesc,
		Limit: q.facetLimit, Selected: keys, SelectedNames: names, SelectedValues: values, Total: true})
	if err != nil {
		return Facet{}, err
	}
	res := Facet{Buckets: make([]Bucket, len(page.Buckets)), TotalValues: int(page.Total)}
	withItems := 0
	for i, m := range page.Buckets {
		res.Buckets[i] = b.toBucket(m, false)
		withItems += gg.If(m.Count > 0, 1, 0)
	}
	res.HasMore = res.TotalValues > withItems
	return res, nil
}

// statField is a parsed field of the stats param.
type statField struct {
	path       string
	t          FieldType
	float32    bool
	aggregates []Aggregate
	model      model.StatField
}

// parseStats parses the stats param, failing on a field with no aggregates.
func (f entityFields) parseStats(paths []string) ([]statField, error) {
	res := make([]statField, 0, len(paths))
	for _, path := range paths {
		if len(f.aggregates[path]) == 0 {
			return nil, groupingFailed("stats", fmt.Sprintf("%q has no stats", path))
		}
		res = append(res, statField{path: path, t: f.types[path], float32: f.float32[path], aggregates: f.aggregates[path],
			model: model.StatField{Field: f.criteria[path], NullValues: f.nullValues(path)}})
	}
	return res, nil
}

// toStats converts the field's aggregates, keeping only those the catalog lists.
func (s statField) toStats(m model.FieldStats) FieldStats {
	var out FieldStats
	for _, a := range s.aggregates {
		switch a {
		case AggregateSum:
			// Float32 values carry binary noise that their sum would show.
			out.Sum = new(gg.If(s.float32, math.Round(m.Sum*1000)/1000, m.Sum))
		case AggregateMin:
			out.Min = s.apiValue(m.Min)
		case AggregateMax:
			out.Max = s.apiValue(m.Max)
		}
	}
	return out
}

// apiValue maps a stored min or max to the field's type: unix milliseconds to a time, float32 storage to float32.
func (s statField) apiValue(v any) any {
	switch n := v.(type) {
	case int64:
		if s.t == FieldTypeDateTime {
			return time.UnixMilli(n)
		}
	case float64:
		if s.float32 {
			return float32(n)
		}
	}
	return v
}
