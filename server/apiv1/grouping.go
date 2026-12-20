package apiv1

import (
	"slices"
	"strings"

	"github.com/navidrome/navidrome/core/browse"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

func (f entityFields) planGrouping(plan *listPlan, p listParams) error {
	for _, raw := range gg.V(p.Sections) {
		b, err := f.bucket(raw, "sections")
		if err != nil {
			return err
		}
		plan.sections = append(plan.sections, b)
	}
	levels, param := plan.sections, "sections"
	if p.Index != nil {
		index, err := f.bucket(*p.Index, "index")
		if err != nil {
			return err
		}
		if len(levels) == 0 {
			if index.column.Multi {
				return groupError("index", "multi-valued fields need sections")
			}
			levels, param = []bucketField{index}, "index"
		} else if levels[0].path != index.path {
			return groupError("index", "index must use the first section field")
		}
		plan.index = &index
	}
	if len(levels) == 0 {
		return groupError(param, "missing section field")
	}
	var err error
	plan.query.Criteria, err = f.planPositions(plan.query.Criteria, levels, gg.V(p.Sort), param)
	if err != nil {
		return err
	}
	plan.query.Sections = slice.Map(plan.sections, bucketField.field)
	if plan.index != nil {
		plan.index.column.Order = levels[0].column.Order
		plan.query.Index = new(plan.index.field())
	}
	return nil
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

func (f entityFields) planPositions(c criteria.Criteria, levels []bucketField, sort, param string) (criteria.Criteria, error) {
	if sort == "random" {
		return c, groupError(param, "random order has no groups")
	}
	var keys []string
	if sort != "" {
		keys = strings.Split(sort, ",")
	} else if param != "sections" {
		keys = []string{f.defaultSort}
	}
	for i, b := range levels {
		if i > 0 {
			if err := levels[0].checkChild(b, param); err != nil {
				return c, err
			}
			if b.path == levels[0].path {
				levels[i].column.Order = levels[0].column.Order
				continue
			}
		}
		var err error
		b.column.Order, keys, err = f.groupOrder(b, keys, param)
		if err != nil {
			return c, err
		}
		if b.column.Multi && len(b.column.Order) > 0 {
			// The first value of each item no longer determines order inside an expanded section.
			c.Sort, err = f.parseSort(strings.Join(keys, ","))
			if err != nil {
				return c, err
			}
		}
		levels[i].column.Order = b.column.Order
	}
	return c, nil
}

func (parent bucketField) checkChild(child bucketField, param string) error {
	if parent.column.Multi && child.column.Multi {
		return groupError(param, "only one field can expand the list")
	}
	if parent.path == child.path {
		if parent.gran != child.gran && !child.column.Multi {
			return nil
		}
	} else if parent.gran == GranularityValue {
		return nil
	}
	return groupError(param, "incompatible section levels")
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

func (plan listPlan) section(v browse.Section) Section {
	b := plan.sections[0].bucket(v.Bucket)
	section := Section{Key: b.Key, Label: b.Label, Count: b.Count, Filter: b.Filter, Offset: b.Offset, Ref: b.Ref, Value: b.Value}
	if len(plan.sections) == 2 {
		section.Sections = new(slice.Map(v.Children, plan.sections[1].bucket))
	}
	return section
}
