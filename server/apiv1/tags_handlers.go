package apiv1

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

// BrowsableCustomTags excludes genre, which already has its own index.
func (rt *Router) BrowsableCustomTags() []string {
	var names []string
	for _, f := range rt.fields[ListFieldsParamsEntityTrack] {
		if f.Browsable && f.Name != "tags.genre" {
			names = append(names, strings.TrimPrefix(f.Name, "tags."))
		}
	}
	return names
}

func (rt *Router) ListTagValues(ctx context.Context, req ListTagValuesRequestObject) (ListTagValuesResponseObject, error) {
	name := model.TagName(req.Name)
	if name != model.TagGenre && !slices.ContainsFunc(rt.fields[ListFieldsParamsEntityTrack], func(f Field) bool {
		return f.Browsable && f.Name == "tags."+req.Name
	}) {
		return nil, validationFailed(ValidationError{Field: "name", Message: "unsupported tag name"})
	}

	p := req.Params
	opts := model.TagValueOptions{
		IDs: gg.V(p.Ids), Offset: gg.V(p.OffsetParam), Limit: cmp.Or(gg.V(p.LimitParam), defaultPageSize),
		Descending: gg.V(p.Sort) == ListTagValuesParamsSortMinusName,
	}
	tags, total, err := rt.ds.Tag().ListValues(ctx, name, opts)
	if err != nil {
		return nil, err
	}
	items := slice.Map(tags, func(t model.Tag) EntityRef { return EntityRef{Id: t.ID, Name: t.TagValue} })
	return ListTagValues200JSONResponse{Items: items, Total: int(total), Offset: opts.Offset, Limit: opts.Limit}, nil
}
