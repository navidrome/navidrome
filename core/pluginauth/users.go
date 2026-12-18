package pluginauth

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

// resolveUser finds, links or creates the user for identity. No login flag lifts its limits: a new user is never an
// admin, creating needs AutoCreateUsers and a plugin allowed for all users, and every user must be on the allow list.
func (s *Service) resolveUser(ctx context.Context, provider Provider, pluginName string, login Login, identity Identity) (*model.User, error) {
	var user *model.User
	err := s.ds.WithTxImmediate(func(tx model.DataStore) error {
		link, err := tx.UserIdentity().Get(ctx, pluginName, login.ID, identity.Subject)
		if err == nil {
			if !provider.AllowsUser(link.UserID) {
				return ErrNotAllowed
			}
			user, err = tx.User().Get(ctx, link.UserID)
			if err != nil {
				return err
			}
			return tx.UserIdentity().TouchLogin(ctx, pluginName, login.ID, identity.Subject)
		}
		if !errors.Is(err, model.ErrNotFound) {
			return err
		}

		existing, err := tx.User().FindByUsername(ctx, identity.Username)
		switch {
		case err == nil && login.LinkByUsername && provider.AllowsUser(existing.ID):
			log.Info(ctx, "Linking plugin login to existing user", "plugin", pluginName, "login", login.ID, "username", existing.UserName)
			user = existing
		case errors.Is(err, model.ErrNotFound) && login.CreateUsers && provider.AllowsAllUsers() && conf.Server().AutoCreateUsers:
			// The first user must be the admin of the first-time setup, which refuses to run once any user exists
			count, err := tx.User().CountAll(ctx)
			if err != nil {
				return err
			}
			if count == 0 {
				return ErrNotAllowed
			}
			user = &model.User{
				ID:          id.NewRandom(),
				UserName:    identity.Username,
				Name:        cmp.Or(identity.Name, identity.Username),
				Email:       identity.Email,
				NewPassword: consts.PasswordAutogenPrefix + id.NewRandom(),
				IsAdmin:     false,
			}
			if err := tx.User().Put(ctx, user); err != nil {
				return err
			}
			log.Info(ctx, "Created user from plugin login", "plugin", pluginName, "login", login.ID, "username", user.UserName)
		case err == nil || errors.Is(err, model.ErrNotFound):
			return ErrNotAllowed
		default:
			return err
		}
		now := time.Now()
		return tx.UserIdentity().Put(ctx, &model.UserIdentity{
			PluginID: pluginName, LoginID: login.ID, Subject: identity.Subject, UserID: user.ID, LastLoginAt: &now,
		})
	}, "pluginauth")
	if err != nil {
		return nil, err
	}
	return user, nil
}
