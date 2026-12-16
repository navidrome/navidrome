package apiv1

import (
	"cmp"
	"context"
	"slices"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

func (rt *Router) ListTagValues(ctx context.Context, req ListTagValuesRequestObject) (ListTagValuesResponseObject, error) {
	if !slices.ContainsFunc(rt.fields[ListFieldsParamsEntityTrack], func(f Field) bool {
		return f.Browsable && f.Name == "tags."+req.Name
	}) {
		return nil, validationFailed(ValidationError{Field: "name", Message: "unsupported tag name"})
	}
	p := req.Params
	page, err := rt.listTagValues(ctx, model.TagName(req.Name), model.TagValueOptions{
		IDs: gg.V(p.Ids), Contains: gg.V(p.Q), Offset: gg.V(p.OffsetParam), Limit: gg.V(p.LimitParam),
		Descending: gg.V(p.Sort) == ListTagValuesParamsSortMinusName,
	})
	if err != nil {
		return nil, err
	}
	return ListTagValues200JSONResponse(page), nil
}

func (rt *Router) listTagValues(ctx context.Context, name model.TagName, opts model.TagValueOptions) (TagValueList, error) {
	opts.Limit = cmp.Or(opts.Limit, defaultPageSize)
	tags, total, err := rt.ds.Tag().ListValues(ctx, name, opts)
	if err != nil {
		return TagValueList{}, err
	}
	items := slice.Map(tags, func(t model.Tag) EntityRef { return EntityRef{Id: t.ID, Name: t.TagValue} })
	return TagValueList{Items: items, Total: int(total), Offset: opts.Offset, Limit: opts.Limit}, nil
}
