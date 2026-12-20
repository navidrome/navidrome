package apiv1

import (
	"context"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

const maxIndexBuckets = 500

type groupingPlan struct {
	criteria.Criteria
	fields     []criteria.GroupField
	sections   []bucketField
	index      *bucketField
	expandedBy *string
	wantTotal  bool
}

func (f entityFields) planGrouping(c criteria.Criteria, p listParams) (groupingPlan, error) {
	plan := groupingPlan{wantTotal: p.wantTotal()}
	for _, raw := range gg.V(p.Sections) {
		b, err := f.bucket(raw, "sections")
		if err != nil {
			return plan, err
		}
		plan.sections = append(plan.sections, b)
		if b.column.Multi {
			plan.expandedBy = new(b.path)
		}
	}
	levels, param := plan.sections, "sections"
	if p.Index != nil {
		index, err := f.bucket(*p.Index, "index")
		if err != nil {
			return plan, err
		}
		if len(levels) == 0 {
			if index.column.Multi {
				return plan, groupError("index", "multi-valued fields need sections")
			}
			levels, param = []bucketField{index}, "index"
		} else if levels[0].path != index.path {
			return plan, groupError("index", "index must use the first section field")
		}
		plan.index = &index
	}
	if len(levels) == 0 {
		return plan, groupError(param, "missing section field")
	}
	var err error
	plan.Criteria, plan.fields, err = f.planPositions(c, levels, gg.V(p.Sort), param)
	if err == nil && plan.index != nil {
		plan.index.column.Order = plan.fields[0].Order
	}
	return plan, err
}

func (b bucketField) matchesSort(key string) bool {
	key = strings.TrimPrefix(key, "-")
	if b.path == "release" {
		return strings.HasPrefix(key, "release.")
	}
	if b.kind == FieldTypeRef {
		return key == b.path+".name"
	}
	return key == b.path
}

func (f entityFields) planPositions(c criteria.Criteria, levels []bucketField, sort, param string) (criteria.Criteria, []criteria.GroupField, error) {
	var fields []criteria.GroupField
	if sort == "random" {
		return c, fields, groupError(param, "random order has no groups")
	}
	var keys []string
	if sort != "" {
		keys = strings.Split(sort, ",")
	} else if param != "sections" {
		keys = []string{f.defaultSort}
	}
	for i, b := range levels {
		if i > 0 && b.column.Multi && levels[0].column.Multi {
			return c, nil, groupError(param, "only one field can expand the list")
		}
		if i > 0 && (levels[0].gran != GranularityValue || b.path == levels[0].path) {
			if b.path != levels[0].path || b.gran == levels[0].gran || b.column.Multi {
				return c, nil, groupError(param, "incompatible section levels")
			}
			b.column.Order = fields[0].Order
			fields = append(fields, b.column)
			continue
		}
		var err error
		b.column.Order, keys, err = f.groupOrder(b, keys, param)
		if err != nil {
			return c, nil, err
		}
		if b.column.Multi && len(b.column.Order) > 0 {
			// The first value of each item no longer determines order inside an expanded section.
			c.Sort, err = f.parseSort(strings.Join(keys, ","))
			if err != nil {
				return c, nil, err
			}
		}
		fields = append(fields, b.column)
	}
	return c, fields, nil
}

// groupOrder consumes only the leading keys belonging to this level, leaving the rest for the next one.
func (f entityFields) groupOrder(b bucketField, keys []string, param string) ([]criteria.SortField, []string, error) {
	var order []criteria.SortField
	for len(keys) > 0 && b.matchesSort(keys[0]) {
		name, desc := strings.CutPrefix(keys[0], "-")
		_, field, _ := f.queryField(name)
		order = append(order, criteria.SortField{Field: field, Desc: desc})
		keys = keys[1:]
	}
	requiresPrefix := param != "sections" && !b.column.Multi
	if slices.ContainsFunc(keys, b.matchesSort) || requiresPrefix && len(order) == 0 {
		return nil, nil, groupError(param, "the bucket field must lead the sort")
	}
	if len(order) == 0 && b.path == "release" {
		order = []criteria.SortField{{Field: "album"}}
	}
	return order, keys, nil
}

func (p *listPage) group(ctx context.Context, repo model.CriteriaAggregator, plan groupingPlan) error {
	p.expandedBy = plan.expandedBy
	if plan.index != nil && plan.expandedBy == nil {
		if err := p.loadIndex(ctx, repo, plan); err != nil {
			return err
		}
		if p.index != nil && (len(plan.sections) == 0 || p.sectionsFromIndex(plan)) {
			return nil
		}
	}

	scanIndex := plan.index != nil && p.index == nil
	c := plan.Criteria
	if scanIndex || plan.expandedBy != nil {
		// Jump offsets and expanded totals refer to the entire ordered list.
		c.Limit, c.Offset = 0, 0
	} else if p.Limit == 0 {
		p.sections = new([]Section{})
		return nil
	}
	positions, err := repo.PositionsByCriteria(ctx, c, plan.fields)
	if err != nil {
		return err
	}
	return p.collectPositions(positions, plan, scanIndex)
}

// sectionsFromIndex skips the position query when the index contains all section boundaries.
func (p *listPage) sectionsFromIndex(plan groupingPlan) bool {
	levels, index := plan.sections, plan.index
	if p.Limit == 0 || len(levels) != 1 || levels[0].gran != index.gran || p.index.HasMore {
		return false
	}
	// Direct loads bypass the grouping query that normally prepends the section order.
	if len(index.column.Order) == 0 && index.column.Name != p.Sort {
		p.Sort = index.column.Name + "," + p.Sort
	}
	var sections []Section
	for _, b := range p.index.Buckets {
		if p.overlaps(b) {
			sections = append(sections, sectionOf(b))
		}
	}
	p.sections = &sections
	return true
}

func (p *listPage) loadIndex(ctx context.Context, repo model.CriteriaAggregator, plan groupingPlan) error {
	index := *plan.index
	rows, err := repo.GroupsByCriteria(ctx, plan.Criteria, criteria.Grouping{Field: index.column, Mode: criteria.GroupIndex})
	if err != nil || rows == nil {
		return err
	}
	p.index = &BucketIndex{Field: index.path, Granularity: index.gran}
	var run bucketRun
	finish := func() { p.addIndexBucket(run.bucket) }
	pos := 0
	for row, err := range rows {
		if err != nil {
			return err
		}
		if !p.index.HasMore {
			key := row.Key
			if index.gran == GranularityLetter {
				key = index.key(key, row.Label)
			}
			run.addKey(index, key, row.Label, pos, row.Count, finish)
		}
		pos += row.Count
	}
	if run.bucket.Count > 0 {
		finish()
	}
	if plan.wantTotal {
		p.total = &pos
	}
	return nil
}

func (p *listPage) addIndexBucket(b Bucket) {
	if len(p.index.Buckets) < maxIndexBuckets {
		p.index.Buckets = append(p.index.Buckets, b)
	} else {
		p.index.HasMore = true
	}
}

func (p *listPage) overlaps(b Bucket) bool {
	return b.Count > 0 && p.Limit > 0 && *b.Offset-p.Offset < p.Limit && *b.Offset+b.Count > p.Offset
}

// collectPositions streams until the page, its last section and the requested index are complete.
func (p *listPage) collectPositions(positions criteria.Positions, plan groupingPlan, scanIndex bool) error {
	sections := sectionBuilder{page: p, levels: plan.sections}
	var jump bucketRun
	if scanIndex {
		p.index = &BucketIndex{Field: plan.index.path, Granularity: plan.index.gran}
	}
	addJump := func() { p.addIndexBucket(jump.bucket) }
	p.ids = make([]string, 0, p.Limit)
	pos := positions.Offset
	complete := pos == 0
	for row, err := range positions.Rows {
		if err != nil {
			return err
		}
		// Expanded totals count positions, so only an unexpanded page can stop early.
		pageFull := len(p.ids) == p.Limit
		indexFull := !scanIndex || p.index.HasMore || len(p.index.Buckets) == maxIndexBuckets
		if pageFull && indexFull && plan.expandedBy == nil && sections.atBoundary(row) {
			complete = false
			break
		}
		if pos >= p.Offset && !pageFull {
			p.ids = append(p.ids, row.ID)
		}
		if len(plan.sections) > 0 {
			sections.add(row, pos)
		}
		if scanIndex && !p.index.HasMore {
			jump.add(*plan.index, row.Key, row.Label, pos, addJump)
		}
		pos++
	}
	p.sections = sections.result(positions)
	if scanIndex && jump.bucket.Count > 0 {
		addJump()
	}
	if complete && plan.wantTotal {
		p.total = &pos
	}
	return nil
}

type sectionBuilder struct {
	page          *listPage
	levels        []bucketField
	parent, child bucketRun
	items         []Section
	children      []Bucket
}

func (s *sectionBuilder) atBoundary(row criteria.Position) bool {
	return len(s.levels) == 0 || s.page.Limit == 0 || s.levels[0].key(row.Key, row.Label) != s.parent.key
}

func (s *sectionBuilder) add(row criteria.Position, pos int) {
	s.parent.add(s.levels[0], row.Key, row.Label, pos, s.finish)
	if len(s.levels) == 2 {
		s.child.add(s.levels[1], row.SubKey, row.SubLabel, pos, s.finishChild)
	}
}

func (s *sectionBuilder) finishChild() {
	if s.page.overlaps(s.child.bucket) {
		s.children = append(s.children, s.child.bucket)
	}
}

func (s *sectionBuilder) finish() {
	s.finishChild()
	s.child = bucketRun{}
	if s.page.overlaps(s.parent.bucket) {
		section := sectionOf(s.parent.bucket)
		if len(s.levels) == 2 {
			section.Sections = new(s.children)
		}
		s.items = append(s.items, section)
	}
	s.children = nil
}

func (s *sectionBuilder) result(positions criteria.Positions) *[]Section {
	if len(s.levels) == 0 {
		return nil
	}
	s.finish()
	if len(s.items) > 0 {
		*s.items[0].Offset -= positions.Before
		s.items[0].Count += positions.Before
		s.items[len(s.items)-1].Count += positions.After
	}
	return &s.items
}

func sectionOf(b Bucket) Section {
	return Section{Key: b.Key, Label: b.Label, Count: b.Count, Filter: b.Filter, Offset: b.Offset, Ref: b.Ref, Value: b.Value}
}
