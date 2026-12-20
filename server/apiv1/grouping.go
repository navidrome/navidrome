package apiv1

import (
	"context"
	"slices"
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
	if p.Sections != nil || p.Index != nil {
		ids, err := page.positions(ctx, f, p, repo)
		if err != nil {
			return nil, page, err
		}
		if len(ids) > 0 {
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
	if p.Stats != nil {
		page.stats, err = f.listStats(ctx, repo, page.Criteria, *p.Stats)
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
		column: criteria.GroupField{Name: name, Multi: f.multi[key], NullZero: f.nullable[key] && kind == FieldTypeInteger}}, nil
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

func (f entityFields) positionRows(ctx context.Context, repo groupRepository, c criteria.Criteria, levels []bucketField, sort, param string) (criteria.GroupCursor, error) {
	var g criteria.Grouping
	if sort == "random" {
		return nil, groupError(param, "random order has no groups")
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
			return nil, groupError(param, "only one field can expand the list")
		}
		multi = multi || b.column.Multi
		if i > 0 && (levels[0].gran != GranularityValue || b.path == levels[0].path) {
			if b.path != levels[0].path || b.gran == levels[0].gran || b.column.Multi {
				return nil, groupError(param, "incompatible section levels")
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
				return nil, groupError(param, "the bucket field must lead the sort")
			}
			if len(b.column.Order) == 0 && b.path == "release" {
				b.column.Order = []criteria.SortField{{Field: "album"}}
			}
			if b.column.Multi && len(b.column.Order) > 0 {
				// The first value of each item no longer determines order inside an expanded section.
				var err error
				c.Sort, err = f.parseSort(strings.Join(keys, ","))
				if err != nil {
					return nil, err
				}
			}
		}
		g.Fields = append(g.Fields, b.column)
	}
	return repo.GroupsByCriteria(ctx, c, g)
}

func (p *listPage) positions(ctx context.Context, f entityFields, args listParams, repo groupRepository) ([]string, error) {
	var levels []bucketField
	for _, raw := range gg.V(args.Sections) {
		b, err := f.bucket(raw, "sections")
		if err != nil {
			return nil, err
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
			return nil, err
		}
		if len(levels) == 0 {
			if b.column.Multi {
				return nil, groupError("index", "multi-valued fields need sections")
			}
			param, levels = "index", []bucketField{b}
		} else if levels[0].path != b.path {
			return nil, groupError("index", "index must use the first section field")
		}
		index = b
		p.index = &BucketIndex{Field: b.path, Granularity: b.gran}
	}
	if len(levels) == 0 {
		return nil, groupError(param, "missing section field")
	}
	rows, err := f.positionRows(ctx, repo, p.Criteria, levels, gg.V(args.Sort), param)
	if err != nil {
		return nil, err
	}
	return p.collectPositions(rows, levels, index, args)
}

func (p *listPage) collectPositions(rows criteria.GroupCursor, levels []bucketField, index bucketField, args listParams) ([]string, error) {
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
	for row, err := range rows {
		if err != nil {
			return nil, err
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
		if p.index != nil && !p.index.HasMore {
			jump.add(index, row.Key, row.Label, pos, addJump)
		}
		pos++
	}
	if args.Sections != nil {
		finish()
		p.sections = &sections
	}
	if p.index != nil {
		addJump()
	}
	if args.Total == nil || *args.Total {
		p.total = &pos
	}
	return ids, nil
}

func sectionOf(b Bucket) Section {
	return Section{Key: b.Key, Label: b.Label, Count: b.Count, Filter: b.Filter, Offset: b.Offset, Ref: b.Ref, Value: b.Value}
}
