package apiv1

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

type groupRepository interface {
	GroupsByCriteria(context.Context, criteria.Criteria, criteria.Grouping) (criteria.GroupCursor, error)
	CountByCriteria(context.Context, criteria.Criteria) (int64, error)
}

type listPage struct {
	criteria.Criteria
	total      *int
	sections   *[]Section
	index      *BucketIndex
	expandedBy *string
	facets     *map[string]Facet
	stats      *map[string]FieldStats
}

func readList[S ~[]T, T any](ctx context.Context, f entityFields, p listParams, repo groupRepository, load func(context.Context, criteria.Criteria) (S, error), id func(T) string) (S, listPage, error) {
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

// canSQLIndex reports whether the field's jump index can be aggregated in SQL in list order.
func (b bucketField) canSQLIndex() bool {
	return !b.column.Multi && (b.gran != GranularityValue || b.path == "year")
}

// canFastDeepSection reports whether deep-offset sections can look up boundary counts via an index.
func (b bucketField) canFastDeepSection() bool {
	return !b.column.Multi && b.gran == GranularityValue && (b.column.Name == "album_id" || b.column.Name == "year" || b.column.Name == "library_id")
}

func (f entityFields) planPositions(c criteria.Criteria, levels []bucketField, sort, param string) (criteria.Criteria, criteria.Grouping, error) {
	var g criteria.Grouping
	if sort == "random" {
		return c, g, groupError(param, "random order has no groups")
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
			return c, g, groupError(param, "only one field can expand the list")
		}
		multi = multi || b.column.Multi
		if i > 0 && (levels[0].gran != GranularityValue || b.path == levels[0].path) {
			if b.path != levels[0].path || b.gran == levels[0].gran || b.column.Multi {
				return c, g, groupError(param, "incompatible section levels")
			}
			b.column.Order = g.Fields[0].Order
		} else {
			for len(keys) > 0 && b.matchesSort(keys[0]) {
				name, desc := strings.CutPrefix(keys[0], "-")
				_, field, _ := f.queryField(name)
				b.column.Order = append(b.column.Order, criteria.SortField{Field: field, Desc: desc})
				keys = keys[1:]
			}
			if slices.ContainsFunc(keys, b.matchesSort) || len(b.column.Order) == 0 && param != "sections" && !b.column.Multi {
				return c, g, groupError(param, "the bucket field must lead the sort")
			}
			if len(b.column.Order) == 0 && b.path == "release" {
				b.column.Order = []criteria.SortField{{Field: "album"}}
			}
			if b.column.Multi && len(b.column.Order) > 0 {
				// The first value of each item no longer determines order inside an expanded section.
				var err error
				c.Sort, err = f.parseSort(strings.Join(keys, ","))
				if err != nil {
					return c, g, err
				}
			}
		}
		g.Fields = append(g.Fields, b.column)
	}
	return c, g, nil
}

func (f entityFields) positionRows(ctx context.Context, repo groupRepository, c criteria.Criteria, levels []bucketField, sort, param string) (criteria.GroupCursor, error) {
	c, g, err := f.planPositions(c, levels, sort, param)
	if err != nil {
		return nil, err
	}
	return repo.GroupsByCriteria(ctx, c, g)
}

func (p *listPage) positions(ctx context.Context, f entityFields, args listParams, repo groupRepository) ([]string, bool, error) {
	levels, index, param, err := p.parsePositionFields(f, args)
	if err != nil {
		return nil, false, err
	}
	c, g, err := f.planPositions(p.Criteria, levels, gg.V(args.Sort), param)
	if err != nil {
		return nil, false, err
	}
	if args.Index != nil && p.expandedBy == nil && index.canSQLIndex() {
		index.column.Order = g.Fields[0].Order
		total, err := p.loadSQLIndex(ctx, repo, c, index)
		if err != nil {
			return nil, false, err
		}
		if args.wantTotal() {
			p.total = &total
		}
		if args.Sections == nil {
			return nil, true, nil
		}
		if p.sectionsFromIndex(levels, index) {
			return nil, true, nil
		}
		args.Index = nil
	}
	if args.Index == nil && p.expandedBy == nil {
		if p.Limit == 0 {
			p.sections = new([]Section{})
			return nil, false, nil
		}
		if p.Offset > 500 && len(levels) == 1 && levels[0].canFastDeepSection() {
			g.Limit, g.Offset = p.Limit, p.Offset
		}
	}
	for {
		rows, err := repo.GroupsByCriteria(ctx, c, g)
		if err != nil {
			return nil, false, err
		}
		ids, err := p.collectPositions(rows, levels, index, args, g.Offset)
		if err != nil || g.Offset == 0 || len(ids) == 0 {
			return ids, false, err
		}
		ok, err := p.completeBoundaries(ctx, repo, levels[0], len(ids) == p.Limit)
		if ok || err != nil {
			return ids, false, err
		}
		// A page entirely inside one section cannot tell us where that section started.
		g.Limit, g.Offset = 0, 0
	}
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

func (p *listPage) loadSQLIndex(ctx context.Context, repo groupRepository, c criteria.Criteria, index bucketField) (int, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Fields: []criteria.GroupField{index.column}, Mode: criteria.GroupIndex})
	if err != nil {
		return 0, err
	}
	pos, other := 0, 0
	for row, err := range rows {
		if err != nil {
			return 0, err
		}
		if len(p.index.Buckets) < 500 {
			var b Bucket
			if index.gran == GranularityLetter && (row.Key == "#0" || row.Key == "~#") {
				other++
				b = index.bucket("#", "")
				b.Key += strconv.Itoa(other)
			} else {
				b, _ = index.bucketFromAgg(row)
			}
			b.Offset = new(pos)
			b.Count = row.Count
			p.index.Buckets = append(p.index.Buckets, b)
		} else {
			p.index.HasMore = true
		}
		pos += row.Count
	}
	return pos, nil
}

// completeBoundaries counts only the sections that may extend beyond a SQL page.
func (p *listPage) completeBoundaries(ctx context.Context, repo groupRepository, level bucketField, fullPage bool) (bool, error) {
	sections := *p.sections
	first, last := &sections[0], &sections[len(sections)-1]
	if first.Key == "" || last.Key == "" || (fullPage && first == last) {
		return false, nil
	}
	keys := []string{first.Key}
	if fullPage && last.Key != first.Key {
		keys = append(keys, last.Key)
	}
	rows, err := repo.GroupsByCriteria(ctx, p.Criteria, criteria.Grouping{Fields: []criteria.GroupField{level.column}, Mode: criteria.GroupCounts, Keys: keys})
	if err != nil {
		return false, err
	}
	counts := make(map[string]int, len(keys))
	for row, err := range rows {
		if err != nil {
			return false, err
		}
		counts[row.Key] = row.Count
	}
	if counts[first.Key] == 0 || len(keys) == 2 && counts[last.Key] == 0 {
		return false, nil
	}
	first.Offset = new(p.Offset + first.Count - counts[first.Key])
	first.Count = counts[first.Key]
	if len(keys) == 2 {
		last.Count = counts[last.Key]
	}
	return true, nil
}

func (p *listPage) overlaps(b Bucket) bool {
	return b.Count > 0 && p.Limit > 0 && *b.Offset-p.Offset < p.Limit && *b.Offset+b.Count > p.Offset
}

func (p *listPage) collectPositions(rows criteria.GroupCursor, levels []bucketField, index bucketField, args listParams, start int) ([]string, error) {
	var ids []string
	var sections []Section
	var section, child, jump bucketRun
	pos := start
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
		if jump.bucket.Count == 0 {
			return
		}
		if len(p.index.Buckets) < 500 {
			p.index.Buckets = append(p.index.Buckets, jump.bucket)
		} else {
			p.index.HasMore = true
		}
	}
	complete := start == 0
	for row, err := range rows {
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

func (p *listPage) canStopPositions(gotIDs int, args listParams, top bucketField, section, jump *bucketRun, row criteria.GroupRow) bool {
	if gotIDs < p.Limit {
		return false
	}
	if args.Index != nil && !p.index.HasMore && (len(p.index.Buckets) < 500 || jump.bucket.Count == 0) {
		return false
	}
	return args.Sections == nil || p.Limit == 0 || (section.bucket.Count > 0 && top.key(row.Key, row.Label) != section.key)
}

func sectionOf(b Bucket) Section {
	return Section{Key: b.Key, Label: b.Label, Count: b.Count, Filter: b.Filter, Offset: b.Offset, Ref: b.Ref, Value: b.Value}
}
