package apiv1

import (
	"context"
)

func (rt *Router) ListFields(_ context.Context, req ListFieldsRequestObject) (ListFieldsResponseObject, error) {
	return ListFields200JSONResponse{Items: rt.fields[req.Params.Entity]}, nil
}
