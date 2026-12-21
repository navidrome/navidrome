package model

import (
	"context"
	"time"

	"github.com/deluan/rest"
)

type User struct {
	ID           string     `db:"id" json:"id"`
	UserName     string     `db:"user_name" json:"userName"`
	Name         string     `db:"name" json:"name"`
	Email        string     `db:"email" json:"email"`
	IsAdmin      bool       `db:"is_admin" json:"isAdmin"`
	LastLoginAt  *time.Time `db:"last_login_at" json:"lastLoginAt"`
	LastAccessAt *time.Time `db:"last_access_at" json:"lastAccessAt"`
	CreatedAt    time.Time  `db:"created_at,noupdate" json:"createdAt"`
	UpdatedAt    time.Time  `db:"updated_at" json:"updatedAt"`
	// Smart-playlist criteria JSON; matching songs are not sent to external scrobblers
	ScrobbleFilter string `db:"scrobble_filter" json:"scrobbleFilter"`

	// Library associations (many-to-many relationship)
	Libraries Libraries `db:",readonly" json:"libraries,omitempty"`

	// This is only available on the backend, and it is never sent over the wire
	Password string `db:",readonly" json:"-"`
	// Bumped on password change to invalidate every issued token for this user.
	TokenEpoch int `db:",readonly" json:"-"`
	// This is used to set or change a password when calling Put. If it is empty, the password is not changed.
	// It is received from the UI with the name "password"
	NewPassword string `db:"password,omitempty,writeonly" json:"password,omitempty"`
	// Required when users change their own password, unless the current one was auto-generated
	CurrentPassword string `db:"-" json:"currentPassword,omitempty"`
	// Whether the current password was auto-generated. Only set by Read
	AutogenPassword bool `db:"-" json:"autogenPassword,omitempty"`
}

func (u User) HasLibraryAccess(libraryID int) bool {
	if u.IsAdmin {
		return true // Admin users have access to all libraries
	}
	for _, lib := range u.Libraries {
		if lib.ID == libraryID {
			return true
		}
	}
	return false
}

type Users []User

type UserRepository interface {
	rest.Repository[User]
	rest.Persistable[User]
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Get(ctx context.Context, id string) (*User, error)
	// GetWithPassword is the same as above, but also returns the decrypted password
	GetWithPassword(ctx context.Context, id string) (*User, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Users, error)
	Put(ctx context.Context, u *User) error
	UpdateLastLoginAt(ctx context.Context, id string) error
	UpdateLastAccessAt(ctx context.Context, id string) error
	FindFirstAdmin(ctx context.Context) (*User, error)
	// FindByUsername must be case-insensitive
	FindByUsername(ctx context.Context, username string) (*User, error)
	// FindByUsernameWithPassword is the same as above, but also returns the decrypted password
	FindByUsernameWithPassword(ctx context.Context, username string) (*User, error)

	// Library association methods
	GetUserLibraries(ctx context.Context, userID string) (Libraries, error)
	SetUserLibraries(ctx context.Context, userID string, libraryIDs []int) error
}
