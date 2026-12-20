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

type listPage struct {
	criteria.Criteria
	total      *int
	sections   *[]Section
	index      *BucketIndex
	expandedBy *string
	facets     *map[string]Facet
	stats      *map[string]FieldStats
}

func readList[S ~[]T, T any](ctx context.Context, f entityFields, p listParams, repo model.CriteriaRepository, load func(context.Context, criteria.Criteria) (S, error), id func(T) string) (S, listPage, error) {
	c, err := f.listCriteria(p)
	page := listPage{Criteria: c}
	if err != nil {
		return nil, page, err
	}
	var ids []string
	direct := true
	if p.Sections != nil || p.Index != nil {
		ids, direct, err = page.positions(ctx, f, p, repo)
		if err != nil {
			return nil, page, err
		}
	}
	var items S
	switch {
	case direct && c.Limit > 0:
		items, err = load(ctx, page.Criteria)
	case len(ids) > 0:
		// Load each item once within the original role and library scope, then replay expanded positions.
		c.Expression = append(c.Expression.(criteria.All), criteria.Is{"id": ids})
		c.Limit, c.Offset, c.Sort = 0, 0, ""
		rows, err := load(ctx, c)
		if err != nil {
			return nil, page, err
		}
		byID := make(map[string]int, len(rows))
		for i, row := range rows {
			byID[id(row)] = i
		}
		for _, key := range ids {
			if i, ok := byID[key]; ok {
				items = append(items, rows[i])
			}
		}
	}
	if err != nil {
		return nil, page, err
	}
	if p.Stats != nil {
		var total int
		page.stats, total, err = f.listStats(ctx, repo, page.Criteria, *p.Stats)
		if err != nil {
			return nil, page, err
		}
		// Statistics count items, while multi-valued sections count positions.
		if page.expandedBy == nil && p.wantTotal() && len(*p.Stats) > 0 {
			page.total = &total
		}
	}
	if page.total == nil {
		page.total, err = p.pageTotal(ctx, page.Criteria, len(items), repo.CountByCriteria)
		if err != nil {
			return nil, page, err
		}
	}
	if p.Facets != nil {
		page.facets, err = f.listFacets(ctx, repo, p)
	}
	return items, page, err
}

func groupError(field, message string) error {
	return validationFailed(ValidationError{Field: field, Message: message})
}

type bucketField struct {
	path   string
	gran   Granularity
	kind   FieldType
	column criteria.GroupField
	filter string
}

func (f entityFields) bucket(raw, param string) (bucketField, error) {
	path, gran, specified := strings.Cut(raw, ":")
	if !specified {
		gran = string(GranularityValue)
	}
	key, name, kind := f.queryField(path)
	if role, ok := strings.CutPrefix(path, "participants."); ok {
		if r, found := apiRoles()[role]; found {
			key, name, kind = "participants.*", r.String(), FieldTypeRef
		}
	}
	if len(f.buckets[key]) == 0 {
		if param == "granularity" {
			param = "field"
		}
		return bucketField{}, groupError(param, "unsupported bucket field: "+path)
	}
	if !slices.Contains(f.buckets[key], Granularity(gran)) {
		return bucketField{}, groupError(param, "unsupported granularity for "+path)
	}
	filter := path
	if kind == FieldTypeRef {
		filter = path + ".id"
		if key != "participants.*" {
			name = f.criteria[filter]
			if f.multi[key] {
				name = f.criteria[path+".name"]
			}
		}
	} else if _, ok := f.filterable[key]; !ok {
		filter = ""
	}
	return bucketField{path: path, gran: Granularity(gran), kind: kind, filter: filter,
		column: criteria.GroupField{
			Name: name, Granularity: gran, Multi: f.multi[key],
			NullZero: f.nullable[key] && kind == FieldTypeInteger, Timestamp: kind == FieldTypeDateTime,
		}}, nil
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
	multi := false
	for i, b := range levels {
		if b.column.Multi && multi {
			return c, fields, groupError(param, "only one field can expand the list")
		}
		multi = multi || b.column.Multi
		if i > 0 && (levels[0].gran != GranularityValue || b.path == levels[0].path) {
			if b.path != levels[0].path || b.gran == levels[0].gran || b.column.Multi {
				return c, fields, groupError(param, "incompatible section levels")
			}
			b.column.Order = fields[0].Order
		} else {
			for len(keys) > 0 && b.matchesSort(keys[0]) {
				name, desc := strings.CutPrefix(keys[0], "-")
				_, field, _ := f.queryField(name)
				b.column.Order = append(b.column.Order, criteria.SortField{Field: field, Desc: desc})
				keys = keys[1:]
			}
			if slices.ContainsFunc(keys, b.matchesSort) || len(b.column.Order) == 0 && param != "sections" && !b.column.Multi {
				return c, fields, groupError(param, "the bucket field must lead the sort")
			}
			if len(b.column.Order) == 0 && b.path == "release" {
				b.column.Order = []criteria.SortField{{Field: "album"}}
			}
			if b.column.Multi && len(b.column.Order) > 0 {
				// The first value of each item no longer determines order inside an expanded section.
				var err error
				c.Sort, err = f.parseSort(strings.Join(keys, ","))
				if err != nil {
					return c, fields, err
				}
			}
		}
		fields = append(fields, b.column)
	}
	return c, fields, nil
}

func (p *listPage) positions(ctx context.Context, f entityFields, args listParams, repo model.CriteriaRepository) ([]string, bool, error) {
	levels, index, param, err := p.parsePositionFields(f, args)
	if err != nil {
		return nil, false, err
	}
	c, fields, err := f.planPositions(p.Criteria, levels, gg.V(args.Sort), param)
	if err != nil {
		return nil, false, err
	}
	if args.Index != nil && p.expandedBy == nil {
		index.column.Order = fields[0].Order
		total, err := p.loadIndex(ctx, repo, c, index)
		if err != nil {
			return nil, false, err
		}
		if total != nil {
			if args.wantTotal() {
				p.total = total
			}
			if args.Sections == nil || p.sectionsFromIndex(levels, index) {
				return nil, true, nil
			}
			args.Index = nil
		}
	}
	if args.Index != nil || p.expandedBy != nil {
		// Jump offsets and expanded totals refer to the entire ordered list.
		c.Limit, c.Offset = 0, 0
	} else if p.Limit == 0 {
		p.sections = new([]Section{})
		return nil, false, nil
	}
	positions, err := repo.PositionsByCriteria(ctx, c, fields)
	if err != nil {
		return nil, false, err
	}
	ids, err := p.collectPositions(positions, levels, index, args)
	return ids, false, err
}

func (p *listPage) parsePositionFields(f entityFields, args listParams) ([]bucketField, bucketField, string, error) {
	var levels []bucketField
	for _, raw := range gg.V(args.Sections) {
		b, err := f.bucket(raw, "sections")
		if err != nil {
			return nil, bucketField{}, "", err
		}
		levels = append(levels, b)
		if b.column.Multi {
			p.expandedBy = new(b.path)
		}
	}
	var index bucketField
	param := "sections"
	if args.Index != nil {
		b, err := f.bucket(*args.Index, "index")
		if err != nil {
			return nil, bucketField{}, "", err
		}
		if len(levels) == 0 {
			if b.column.Multi {
				return nil, bucketField{}, "", groupError("index", "multi-valued fields need sections")
			}
			param, levels = "index", []bucketField{b}
		} else if levels[0].path != b.path {
			return nil, bucketField{}, "", groupError("index", "index must use the first section field")
		}
		index = b
		p.index = &BucketIndex{Field: b.path, Granularity: b.gran}
	}
	if len(levels) == 0 {
		return nil, bucketField{}, "", groupError(param, "missing section field")
	}
	return levels, index, param, nil
}

// sectionsFromIndex skips the position query when the index contains all section boundaries.
func (p *listPage) sectionsFromIndex(levels []bucketField, index bucketField) bool {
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

func (p *listPage) loadIndex(ctx context.Context, repo model.CriteriaRepository, c criteria.Criteria, index bucketField) (*int, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Field: index.column, Mode: criteria.GroupIndex})
	if err != nil || rows == nil {
		return nil, err
	}
	var run bucketRun
	finish := func() { p.addIndexBucket(run.bucket) }
	pos := 0
	for row, err := range rows {
		if err != nil {
			return nil, err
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
	return &pos, nil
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

func (p *listPage) collectPositions(positions criteria.Positions, levels []bucketField, index bucketField, args listParams) ([]string, error) {
	var ids []string
	var sections []Section
	var section, child, jump bucketRun
	pos := positions.Offset
	var children []Bucket
	finishChild := func() {
		if p.overlaps(child.bucket) {
			children = append(children, child.bucket)
		}
	}
	finish := func() {
		finishChild()
		child = bucketRun{}
		if p.overlaps(section.bucket) {
			s := sectionOf(section.bucket)
			if len(levels) == 2 {
				s.Sections = new(children)
			}
			sections = append(sections, s)
		}
		children = nil
	}
	addJump := func() {
		if jump.bucket.Count > 0 {
			p.addIndexBucket(jump.bucket)
		}
	}
	complete := positions.Offset == 0
	for row, err := range positions.Rows {
		if err != nil {
			return nil, err
		}
		if p.expandedBy == nil && p.canStopPositions(len(ids), args, levels[0], &section, &jump, row) {
			complete = false
			break
		}
		if pos >= p.Offset && len(ids) < p.Limit {
			ids = append(ids, row.ID)
		}
		if args.Sections != nil {
			section.add(levels[0], row.Key, row.Label, pos, finish)
			if len(levels) == 2 {
				child.add(levels[1], row.SubKey, row.SubLabel, pos, finishChild)
			}
		}
		if args.Index != nil && !p.index.HasMore {
			jump.add(index, row.Key, row.Label, pos, addJump)
		}
		pos++
	}
	if args.Sections != nil {
		finish()
		if len(sections) > 0 {
			*sections[0].Offset -= positions.Before
			sections[0].Count += positions.Before
			sections[len(sections)-1].Count += positions.After
		}
		p.sections = &sections
	}
	if args.Index != nil {
		addJump()
	}
	if complete && args.wantTotal() {
		p.total = &pos
	}
	return ids, nil
}

func (p *listPage) canStopPositions(gotIDs int, args listParams, top bucketField, section, jump *bucketRun, row criteria.Position) bool {
	if gotIDs < p.Limit {
		return false
	}
	if args.Index != nil && !p.index.HasMore && (len(p.index.Buckets) < maxIndexBuckets || jump.bucket.Count == 0) {
		return false
	}
	return args.Sections == nil || p.Limit == 0 || (section.bucket.Count > 0 && top.key(row.Key, row.Label) != section.key)
}

func sectionOf(b Bucket) Section {
	return Section{Key: b.Key, Label: b.Label, Count: b.Count, Filter: b.Filter, Offset: b.Offset, Ref: b.Ref, Value: b.Value}
}
