package model

import (
	"context"
	"time"

	"github.com/deluan/rest"
)

type Player struct {
	Username string `db:",readonly" json:"userName"`

	ID              string    `db:"id" json:"id"`
	Name            string    `db:"name" json:"name"`
	UserAgent       string    `db:"user_agent" json:"userAgent"`
	UserId          string    `db:"user_id,noupdate" json:"userId"`
	Client          string    `db:"client" json:"client"`
	IP              string    `db:"ip" json:"ip"`
	LastSeen        time.Time `db:"last_seen" json:"lastSeen"`
	TranscodingId   string    `db:"transcoding_id" json:"transcodingId"`
	MaxBitRate      int       `db:"max_bit_rate" json:"maxBitRate"`
	ReportRealPath  bool      `db:"report_real_path" json:"reportRealPath"`
	ScrobbleEnabled bool      `db:"scrobble_enabled" json:"scrobbleEnabled"`
	HasAPIKey       bool      `db:"has_api_key,readonly" json:"hasApiKey"`
	APIKey          *string   `db:",readonly" json:"apiKey,omitempty"`
}

type Players []Player

type PlayerRepository interface {
	rest.Repository[Player]
	rest.Persistable[Player]
	Get(ctx context.Context, id string) (*Player, error)
	FindMatch(ctx context.Context, userId, client, userAgent string) (*Player, error)
	Put(ctx context.Context, p *Player) error
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	CountByClient(ctx context.Context, options ...QueryOptions) (map[string]int64, error)
	FindByAPIKey(ctx context.Context, key string) (*Player, error)
	SetAPIKey(ctx context.Context, playerID, key string) error
}
