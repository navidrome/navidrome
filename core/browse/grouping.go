package browse

import (
	"context"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/slice"
)

const maxIndexBuckets = 500

type Section struct {
	Bucket
	Children []Bucket
}

type Index struct {
	Buckets []Bucket
	HasMore bool
}

func (p *listPage) group(ctx context.Context, repo model.CriteriaGrouper) error {
	if p.req.Index != nil && !p.expanded {
		if err := p.loadIndex(ctx, repo); err != nil {
			return err
		}
		if p.Index != nil && (len(p.req.Sections) == 0 || p.sectionsFromIndex()) {
			return nil
		}
	}

	scanIndex := p.req.Index != nil && p.Index == nil
	c := p.req.Criteria
	if scanIndex || p.expanded {
		// Jump offsets and expanded totals refer to the entire ordered list.
		c.Limit, c.Offset = 0, 0
	} else if c.Limit == 0 {
		return nil
	}
	levels := p.req.Sections
	if len(levels) == 0 {
		levels = []Field{*p.req.Index}
	}
	fields := slice.Map(levels, func(f Field) criteria.GroupField { return f.Column })
	positions, err := repo.PositionsByCriteria(ctx, c, fields)
	if err != nil {
		return err
	}
	return p.collectPositions(positions, scanIndex)
}

// sectionsFromIndex skips the position query when the index contains all section boundaries.
func (p *listPage) sectionsFromIndex() bool {
	levels, index := p.req.Sections, p.req.Index
	if p.req.Criteria.Limit == 0 || len(levels) != 1 || levels[0].Column.Granularity != index.Column.Granularity || p.Index.HasMore {
		return false
	}
	// Direct loads bypass the grouping query that normally prepends the section order.
	if c := &p.req.Criteria; len(index.Column.Order) == 0 && index.Column.Name != c.Sort {
		c.Sort = index.Column.Name + "," + c.Sort
	}
	var sections []Section
	for _, b := range p.Index.Buckets {
		if p.overlaps(b) {
			sections = append(sections, Section{Bucket: b})
		}
	}
	p.Sections = sections
	return true
}

func (p *listPage) loadIndex(ctx context.Context, repo model.CriteriaGrouper) error {
	index := *p.req.Index
	rows, err := repo.GroupsByCriteria(ctx, p.req.Criteria, criteria.Grouping{Field: index.Column, Mode: criteria.GroupIndex})
	if err != nil || rows == nil {
		return err
	}
	p.Index = &Index{}
	var run bucketRun
	finish := func() { p.addIndexBucket(run.bucket) }
	pos := 0
	for row, err := range rows {
		if err != nil {
			return err
		}
		if !p.Index.HasMore {
			key := row.Key
			if index.Column.Granularity == "letter" {
				key = index.Key(key, row.Label)
			}
			run.addKey(index, key, row.Label, pos, row.Count, finish)
		}
		pos += row.Count
	}
	if run.bucket.Count > 0 {
		finish()
	}
	if p.req.WantTotal {
		p.Total = &pos
	}
	return nil
}

func (p *listPage) addIndexBucket(b Bucket) {
	if len(p.Index.Buckets) < maxIndexBuckets {
		p.Index.Buckets = append(p.Index.Buckets, b)
	} else {
		p.Index.HasMore = true
	}
}

func (p *listPage) overlaps(b Bucket) bool {
	c := p.req.Criteria
	return b.Count > 0 && c.Limit > 0 && *b.Offset-c.Offset < c.Limit && *b.Offset+b.Count > c.Offset
}

// pageComplete accounts for expanded totals and jump offsets beyond the requested page.
func (p *listPage) pageComplete(scanIndex bool) bool {
	if p.expanded || len(p.ids) < p.req.Criteria.Limit {
		return false
	}
	return !scanIndex || len(p.Index.Buckets) == maxIndexBuckets
}

// collectPositions streams until the page, its last section and the requested index are complete.
func (p *listPage) collectPositions(positions criteria.Positions, scanIndex bool) error {
	sections := sectionBuilder{page: p, levels: p.req.Sections}
	var jump bucketRun
	if scanIndex {
		p.Index = &Index{}
	}
	addJump := func() { p.addIndexBucket(jump.bucket) }
	c := p.req.Criteria
	p.ids = make([]string, 0, c.Limit)
	pos := positions.Offset
	complete := pos == 0
	for row, err := range positions.Rows {
		if err != nil {
			return err
		}
		if p.pageComplete(scanIndex) && sections.atBoundary(row) {
			complete = false
			break
		}
		if pos >= c.Offset && len(p.ids) < c.Limit {
			p.ids = append(p.ids, row.ID)
		}
		sections.add(row, pos)
		if scanIndex && !p.Index.HasMore {
			jump.add(*p.req.Index, row.Key, row.Label, pos, addJump)
		}
		pos++
	}
	p.Sections = sections.result(positions)
	if jump.bucket.Count > 0 {
		addJump()
	}
	if complete && p.req.WantTotal {
		p.Total = &pos
	}
	return nil
}

type sectionBuilder struct {
	page          *listPage
	levels        []Field
	parent, child bucketRun
	items         []Section
	children      []Bucket
}

func (s *sectionBuilder) atBoundary(row criteria.Position) bool {
	return len(s.levels) == 0 || s.page.req.Criteria.Limit == 0 || s.levels[0].Key(row.Key, row.Label) != s.parent.key
}

func (s *sectionBuilder) add(row criteria.Position, pos int) {
	if len(s.levels) == 0 {
		return
	}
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
		section := Section{Bucket: s.parent.bucket}
		if len(s.levels) == 2 {
			section.Children = s.children
		}
		s.items = append(s.items, section)
	}
	s.children = nil
}

func (s *sectionBuilder) result(positions criteria.Positions) []Section {
	if len(s.levels) == 0 {
		return nil
	}
	s.finish()
	if len(s.items) > 0 {
		*s.items[0].Offset -= positions.Before
		s.items[0].Count += positions.Before
		s.items[len(s.items)-1].Count += positions.After
	}
	return s.items
}
