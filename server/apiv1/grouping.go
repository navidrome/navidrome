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
	var items S
	statsDone := false
	if p.Sections != nil || p.Index != nil {
		var ids []string
		var useDirectLoad bool
		ids, useDirectLoad, err = page.positions(ctx, f, p, repo)
		if err != nil {
			return nil, page, err
		}
		if useDirectLoad {
			if c.Limit > 0 {
				items, err = load(ctx, page.Criteria)
				if err != nil {
					return nil, page, err
				}
			}
		} else if len(ids) > 0 {
			// Fetch each page item once, retaining the artist role and library scope of the list.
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
	} else if c.Limit == 0 && p.Stats != nil {
		var total int
		page.stats, total, err = f.listStats(ctx, repo, page.Criteria, *p.Stats)
		if err != nil {
			return nil, page, err
		}
		statsDone = true
		if p.Total == nil || *p.Total {
			page.total = new(total)
		}
	} else {
		if c.Limit > 0 {
			items, err = load(ctx, c)
			if err != nil {
				return nil, page, err
			}
		}
		page.total, err = p.pageTotal(ctx, c, len(items), repo.CountByCriteria)
		if err != nil {
			return nil, page, err
		}
	}
	if p.Stats != nil && !statsDone {
		page.stats, _, err = f.listStats(ctx, repo, page.Criteria, *p.Stats)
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
	needTotal := args.Total == nil || *args.Total
	if p.expandedBy == nil {
		if ids, direct, handled, err := p.fastPositions(ctx, repo, c, g, levels, index, args, needTotal); handled || err != nil {
			return ids, direct, err
		}
	}
	rows, err := repo.GroupsByCriteria(ctx, c, g)
	if err != nil {
		return nil, false, err
	}
	ids, stoppedEarly, err := p.collectPositions(rows, levels, index, args, p.expandedBy == nil)
	if err != nil {
		return nil, false, err
	}
	if stoppedEarly && needTotal {
		count, err := repo.CountByCriteria(ctx, p.Criteria)
		if err != nil {
			return nil, false, err
		}
		p.total = new(int(count))
	}
	return ids, false, nil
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

func (p *listPage) fastPositions(ctx context.Context, repo groupRepository, c criteria.Criteria, g criteria.Grouping, levels []bucketField, index bucketField, args listParams, needTotal bool) ([]string, bool, bool, error) {
	if p.index != nil && index.canSQLIndex() {
		ids, direct, err := p.positionsWithSQLIndex(ctx, repo, c, g, levels, index, args, needTotal)
		return ids, direct, true, err
	}
	if args.Index == nil && p.Limit == 0 {
		p.sections = new([]Section{})
		if needTotal {
			count, err := repo.CountByCriteria(ctx, p.Criteria)
			if err != nil {
				return nil, false, true, err
			}
			p.total = new(int(count))
		}
		return nil, false, true, nil
	}
	if args.Index == nil && p.Limit > 0 && p.Offset > 500 && len(levels) == 1 && levels[0].canFastDeepSection() {
		ids, handled, err := p.deepSections(ctx, repo, c, g, levels[0], needTotal)
		return ids, false, handled, err
	}
	return nil, false, false, nil
}

func (p *listPage) positionsWithSQLIndex(ctx context.Context, repo groupRepository, c criteria.Criteria, g criteria.Grouping, levels []bucketField, index bucketField, args listParams, needTotal bool) ([]string, bool, error) {
	idxField := index.column
	idxField.Order = g.Fields[0].Order
	total, err := p.loadSQLIndex(ctx, repo, c, index, idxField)
	if err != nil {
		return nil, false, err
	}
	if needTotal {
		p.total = new(total)
	}
	if args.Sections == nil {
		return nil, true, nil
	}
	if p.Limit == 0 {
		p.sections = new([]Section{})
		return nil, false, nil
	}
	// When a single section level matches the complete index, reuse the index buckets directly.
	if len(levels) == 1 && levels[0].path == index.path && levels[0].gran == index.gran && !p.index.HasMore {
		// Direct loads bypass the grouping query that normally prepends the section order.
		if len(idxField.Order) == 0 && idxField.Name != c.Sort {
			p.Sort = idxField.Name + "," + c.Sort
		}
		var sections []Section
		for _, b := range p.index.Buckets {
			if b.Count > 0 && *b.Offset-p.Offset < p.Limit && *b.Offset+b.Count > p.Offset {
				sections = append(sections, sectionOf(b))
			}
		}
		p.sections = &sections
		return nil, true, nil
	}
	rows, err := repo.GroupsByCriteria(ctx, c, g)
	if err != nil {
		return nil, false, err
	}
	ids, _, err := p.collectPositions(rows, levels, bucketField{}, listParams{Sections: args.Sections, Total: new(false)}, true)
	return ids, false, err
}

func (p *listPage) loadSQLIndex(ctx context.Context, repo groupRepository, c criteria.Criteria, index bucketField, col criteria.GroupField) (int, error) {
	rows, err := repo.GroupsByCriteria(ctx, c, criteria.Grouping{Fields: []criteria.GroupField{col}, Index: true})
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
			} else if row.Key == "" {
				b = Bucket{}
			} else {
				b = index.bucket(row.Key, row.Label)
				if row.Variants && index.gran == GranularityValue && index.kind == FieldTypeString {
					b.Filter = nil
				}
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

// deepSections uses SQL LIMIT/OFFSET for deep pages and resolves only the boundary sections by index.
func (p *listPage) deepSections(ctx context.Context, repo groupRepository, c criteria.Criteria, g criteria.Grouping, level bucketField, needTotal bool) ([]string, bool, error) {
	paged := g
	paged.Limit, paged.Offset = p.Limit, p.Offset
	rows, err := repo.GroupsByCriteria(ctx, c, paged)
	if err != nil {
		return nil, false, err
	}
	var ids []string
	var sections []Section
	var run bucketRun
	pos := p.Offset
	finish := func() {
		if run.bucket.Count > 0 {
			sections = append(sections, sectionOf(run.bucket))
		}
	}
	for row, err := range rows {
		if err != nil {
			return nil, false, err
		}
		ids = append(ids, row.ID)
		run.add(level, row.Key, row.Label, pos, finish)
		pos++
	}
	finish()
	if len(ids) == 0 {
		p.sections = &sections
		if needTotal {
			count, err := repo.CountByCriteria(ctx, p.Criteria)
			if err != nil {
				return nil, false, err
			}
			p.total = new(int(count))
		}
		return ids, true, nil
	}
	first, last := &sections[0], &sections[len(sections)-1]
	// If one section spans the whole full page or a boundary is the null group, fall back to streaming.
	if (len(sections) == 1 && len(ids) == p.Limit) || first.Key == "" || last.Key == "" {
		return nil, false, nil
	}
	keys := []string{first.Key}
	if last.Key != first.Key && len(ids) == p.Limit {
		keys = append(keys, last.Key)
	}
	counts, err := repo.GroupsByCriteria(ctx, p.Criteria, criteria.Grouping{Fields: []criteria.GroupField{level.column}, Counts: true, Keys: keys})
	if err != nil {
		return nil, false, err
	}
	byKey := make(map[string]criteria.GroupRow, len(keys))
	for row, err := range counts {
		if err != nil {
			return nil, false, err
		}
		byKey[row.Key] = row
	}
	if full, ok := byKey[first.Key]; ok {
		first.Offset = new(p.Offset - (full.Count - first.Count))
		first.Count = full.Count
		if full.Variants && level.kind == FieldTypeString {
			first.Filter = nil
		}
	} else {
		return nil, false, nil
	}
	if last.Key != first.Key && len(ids) == p.Limit {
		if full, ok := byKey[last.Key]; ok {
			last.Count = full.Count
			if full.Variants && level.kind == FieldTypeString {
				last.Filter = nil
			}
		} else {
			return nil, false, nil
		}
	}
	p.sections = &sections
	if needTotal {
		count, err := repo.CountByCriteria(ctx, p.Criteria)
		if err != nil {
			return nil, false, err
		}
		p.total = new(int(count))
	}
	return ids, true, nil
}

func (p *listPage) collectPositions(rows criteria.GroupCursor, levels []bucketField, index bucketField, args listParams, canEarlyStop bool) ([]string, bool, error) {
	var ids []string
	var sections []Section
	var section, child, jump bucketRun
	pos := 0
	overlaps := func(b Bucket) bool {
		return b.Count > 0 && p.Limit > 0 && *b.Offset-p.Offset < p.Limit && *b.Offset+b.Count > p.Offset
	}
	var children []Bucket
	finishChild := func() {
		if overlaps(child.bucket) {
			children = append(children, child.bucket)
		}
	}
	finish := func() {
		finishChild()
		child = bucketRun{}
		if overlaps(section.bucket) {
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
	stoppedEarly := false
	for row, err := range rows {
		if err != nil {
			return nil, false, err
		}
		if canEarlyStop && p.canStopPositions(len(ids), args, levels[0], &section, &jump, row) {
			stoppedEarly = true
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
		if args.Index != nil && p.index != nil && !p.index.HasMore {
			jump.add(index, row.Key, row.Label, pos, addJump)
		}
		pos++
	}
	if args.Sections != nil {
		finish()
		p.sections = &sections
	}
	if args.Index != nil && p.index != nil {
		addJump()
	}
	if !stoppedEarly && (args.Total == nil || *args.Total) {
		p.total = &pos
	}
	return ids, stoppedEarly, nil
}

func (p *listPage) canStopPositions(gotIDs int, args listParams, top bucketField, section, jump *bucketRun, row criteria.GroupRow) bool {
	if gotIDs < p.Limit {
		return false
	}
	if args.Index != nil && p.index != nil && !p.index.HasMore && (len(p.index.Buckets) < 500 || jump.bucket.Count == 0) {
		return false
	}
	return args.Sections == nil || p.Limit == 0 || (section.bucket.Count > 0 && top.key(row.Key, row.Label) != section.key)
}

func sectionOf(b Bucket) Section {
	return Section{Key: b.Key, Label: b.Label, Count: b.Count, Filter: b.Filter, Offset: b.Offset, Ref: b.Ref, Value: b.Value}
}
