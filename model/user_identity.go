package model

import (
	"context"
	"time"
)

// UserIdentity links a user to the permanent subject a login plugin reported for them.
type UserIdentity struct {
	PluginID    string     `db:"plugin_id"`
	LoginID     string     `db:"login_id"`
	Subject     string     `db:"subject"`
	UserID      string     `db:"user_id"`
	CreatedAt   time.Time  `db:"created_at"`
	LastLoginAt *time.Time `db:"last_login_at"`
}

type UserIdentityRepository interface {
	Get(ctx context.Context, pluginID, loginID, subject string) (*UserIdentity, error)
	Put(ctx context.Context, ui *UserIdentity) error
	TouchLogin(ctx context.Context, pluginID, loginID, subject string) error
}
