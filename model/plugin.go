package model

import (
	"context"
	"time"

	"github.com/deluan/rest"
)

type Plugin struct {
	ID               string    `db:"id" json:"id"`
	Path             string    `db:"path" json:"path"`
	Manifest         string    `db:"manifest" json:"manifest"`
	Config           string    `db:"config" json:"config,omitempty"`
	Users            string    `db:"users" json:"users,omitempty"`
	AllUsers         bool      `db:"all_users" json:"allUsers,omitempty"`
	Libraries        string    `db:"libraries" json:"libraries,omitempty"`
	AllLibraries     bool      `db:"all_libraries" json:"allLibraries,omitempty"`
	AllowWriteAccess bool      `db:"allow_write_access" json:"allowWriteAccess,omitempty"`
	LinkByUsername   bool      `db:"link_by_username" json:"linkByUsername,omitempty"`
	CreateUsers      bool      `db:"create_users" json:"createUsers,omitempty"`
	RestrictHosts    bool      `db:"restrict_hosts" json:"restrictHosts,omitempty"`
	AllowedHosts     string    `db:"allowed_hosts" json:"allowedHosts,omitempty"`
	SQLiteMaxSize    int64     `db:"sqlite_max_size" json:"sqliteMaxSize,omitempty"`
	Enabled          bool      `db:"enabled" json:"enabled"`
	LastError        string    `db:"last_error" json:"lastError,omitempty"`
	SHA256           string    `db:"sha256" json:"sha256"`
	CreatedAt        time.Time `db:"created_at,noupdate" json:"createdAt"`
	UpdatedAt        time.Time `db:"updated_at" json:"updatedAt"`
}

type Plugins []Plugin

type PluginRepository interface {
	rest.Repository[Plugin]
	ClearErrors(ctx context.Context) error
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Delete(ctx context.Context, id string) error
	Get(ctx context.Context, id string) (*Plugin, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Plugins, error)
	Put(ctx context.Context, p *Plugin) error
}
