package apiv1

import (
	"context"
	"fmt"

	"github.com/navidrome/navidrome/api"
	"github.com/navidrome/navidrome/consts"
)

func (rt *Router) GetServerInfo(ctx context.Context, _ GetServerInfoRequestObject) (GetServerInfoResponseObject, error) {
	count, err := rt.ds.User().CountAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("counting users: %w", err)
	}
	return GetServerInfo200JSONResponse{
		Product:       "Navidrome",
		ServerVersion: consts.Version,
		SpecVersion:   api.SpecVersion(),
		SetupRequired: count == 0,
		LoginMethods:  LoginMethods{Password: &PasswordLoginMethod{}},
	}, nil
}

func (rt *Router) GetCapabilities(context.Context, GetCapabilitiesRequestObject) (GetCapabilitiesResponseObject, error) {
	return GetCapabilities200JSONResponse{
		Core:     &CoreCapability{Version: 1},
		Tags:     &TagsCapability{Version: 1},
		Grouping: &GroupingCapability{Version: 1},
		Password: &PasswordCapability{Version: 1},
		Grants:   &GrantsCapability{Version: 1},
		Artwork:  &ArtworkCapability{Version: 1},
	}, nil
}
