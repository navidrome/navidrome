package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
)

// IsAPIKey tells a player API key from the other credentials a client can send in the same field.
func IsAPIKey(credential string) bool {
	return strings.HasPrefix(credential, consts.APIKeyPrefix)
}

// UserFromAPIKey returns the user and the player that own key, or ErrNotFound.
func UserFromAPIKey(ctx context.Context, ds model.DataStore, key string) (*model.User, *model.Player, error) {
	plr, err := ds.Player().FindByAPIKey(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	usr, err := ds.User().Get(ctx, plr.UserId)
	if err != nil {
		return nil, nil, err
	}
	return usr, plr, nil
}

// PlayerFromPassword lets clients that only have a password field log in with an API key.
// It returns ErrInvalidAuth when password is not a key of usr, so callers can tell it from a server error.
func PlayerFromPassword(ctx context.Context, ds model.DataStore, usr *model.User, password string) (*model.Player, error) {
	if !IsAPIKey(password) {
		return nil, model.ErrInvalidAuth
	}
	plr, err := ds.Player().FindByAPIKey(ctx, password)
	if errors.Is(err, model.ErrNotFound) || (err == nil && plr.UserId != usr.ID) {
		return nil, model.ErrInvalidAuth
	}
	return plr, err
}
