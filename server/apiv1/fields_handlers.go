package apiv1

import (
	"context"
)

// ListFields serves only tracks, the one entity the spec's enum allows.
func (rt *Router) ListFields(context.Context, ListFieldsRequestObject) (ListFieldsResponseObject, error) {
	return ListFields200JSONResponse{Items: rt.fields}, nil
}
