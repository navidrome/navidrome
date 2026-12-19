package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

// ErrNotAllowed is always wrapped with the reason, which is for the log and not for the browser.
var ErrNotAllowed = errors.New("login not allowed")

var errNotOnAllowList = fmt.Errorf("%w: the user is not on the allow list of this login", ErrNotAllowed)

// ExternalIdentity is who a login method outside Navidrome says the user is.
type ExternalIdentity struct {
	// Subject is the permanent ID of the user at the login method. Without one, the username is the only key.
	Subject  string
	Username string
	Name     string
	Email    string
}

// AccountPolicy is what the admin lets a login method do with the users of this server.
type AccountPolicy struct {
	AllowsUser func(userID string) bool
	// LinkByUsername lets an unknown identity take over the user with the same username.
	LinkByUsername bool
	// CreateUsers lets an unknown identity get a new user.
	CreateUsers bool
	// FirstUserIsAdmin lets the method set up an empty server. Without it, that is left to the first-time setup.
	FirstUserIsAdmin bool
}

// ExternalMethod has no PluginID and LoginID when the method is built in, as ExtAuth is.
type ExternalMethod struct {
	PluginID string
	LoginID  string
	AccountPolicy
}

// ResolveExternalUser finds, links or creates the user for identity, as far as the method's policy allows.
func ResolveExternalUser(ctx context.Context, ds model.DataStore, method ExternalMethod, identity ExternalIdentity) (*model.User, error) {
	resolve := resolveLinkedUser
	if identity.Subject == "" {
		// With no link to store, only creating a user needs the write lock, which a scan can hold for long
		user, err := findExternalUser(ctx, ds, method, identity.Username)
		if errors.Is(err, model.ErrNotFound) {
			err = method.checkCreateUsers()
		}
		if user != nil || err != nil {
			return user, err
		}
		resolve = findOrCreateExternalUser
	}

	var user *model.User
	err := ds.WithTxImmediate(func(tx model.DataStore) error {
		var err error
		user, err = resolve(ctx, tx, method, identity)
		return err
	}, "externalLogin")
	if err != nil {
		return nil, err
	}
	return user, nil
}

// resolveLinkedUser looks at the username only when the subject has no link yet, as usernames can change.
func resolveLinkedUser(ctx context.Context, tx model.DataStore, method ExternalMethod, identity ExternalIdentity) (*model.User, error) {
	link, err := tx.UserIdentity().Get(ctx, method.PluginID, method.LoginID, identity.Subject)
	if errors.Is(err, model.ErrNotFound) {
		user, err := findOrCreateExternalUser(ctx, tx, method, identity)
		if err != nil {
			return nil, err
		}
		log.Info(ctx, "Linking external login to user", "plugin", method.PluginID, "login", method.LoginID, "username", user.UserName)
		return user, tx.UserIdentity().Put(ctx, &model.UserIdentity{
			PluginID: method.PluginID, LoginID: method.LoginID, Subject: identity.Subject, UserID: user.ID, LastLoginAt: new(time.Now()),
		})
	}
	if err != nil {
		return nil, err
	}
	if !method.AllowsUser(link.UserID) {
		return nil, errNotOnAllowList
	}
	user, err := tx.User().Get(ctx, link.UserID)
	if err != nil {
		return nil, err
	}
	return user, tx.UserIdentity().TouchLogin(ctx, method.PluginID, method.LoginID, identity.Subject)
}

func findOrCreateExternalUser(ctx context.Context, tx model.DataStore, method ExternalMethod, identity ExternalIdentity) (*model.User, error) {
	user, err := findExternalUser(ctx, tx, method, identity.Username)
	if errors.Is(err, model.ErrNotFound) {
		return createExternalUser(ctx, tx, method, identity)
	}
	return user, err
}

func findExternalUser(ctx context.Context, ds model.DataStore, method ExternalMethod, username string) (*model.User, error) {
	user, err := ds.User().FindByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if !method.LinkByUsername {
		return nil, fmt.Errorf("%w: the username is taken, and linking by username is off", ErrNotAllowed)
	}
	if !method.AllowsUser(user.ID) {
		return nil, errNotOnAllowList
	}
	return user, nil
}

func (p AccountPolicy) checkCreateUsers() error {
	if !p.CreateUsers {
		return fmt.Errorf("%w: user not found, and this login may not create users", ErrNotAllowed)
	}
	if !conf.Server().AutoCreateUsers {
		return fmt.Errorf("%w: user not found, and AutoCreateUsers is off", ErrNotAllowed)
	}
	return nil
}

// createExternalUser must run in a locked transaction, so that only one user can be the first.
func createExternalUser(ctx context.Context, tx model.DataStore, method ExternalMethod, identity ExternalIdentity) (*model.User, error) {
	if err := method.checkCreateUsers(); err != nil {
		return nil, err
	}
	count, err := tx.User().CountAll(ctx)
	if err != nil {
		return nil, err
	}
	isFirstUser := count == 0
	if isFirstUser && !method.FirstUserIsAdmin {
		return nil, fmt.Errorf("%w: the first user must come from the first-time setup", ErrNotAllowed)
	}
	user := &model.User{
		ID:          id.NewRandom(),
		UserName:    identity.Username,
		Name:        cmp.Or(identity.Name, identity.Username),
		Email:       identity.Email,
		NewPassword: consts.PasswordAutogenPrefix + id.NewRandom(),
		IsAdmin:     isFirstUser,
	}
	if err := tx.User().Put(ctx, user); err != nil {
		return nil, err
	}
	log.Info(ctx, "Created user from external login", "plugin", method.PluginID, "login", method.LoginID,
		"username", user.UserName, "isAdmin", user.IsAdmin)
	return user, nil
}

// ExternalLoginUser returns the user of a successful external login, with the password, and records the login.
func ExternalLoginUser(ctx context.Context, ds model.DataStore, userID string) (*model.User, error) {
	user, err := ds.User().GetWithPassword(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := ds.User().UpdateLastLoginAt(ctx, user.ID); err != nil {
		log.Error(ctx, "Could not update LastLoginAt", "user", user.UserName, err)
	}
	return user, nil
}
