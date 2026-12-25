package model

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/utils/random"
)

type Share struct {
	ID            string     `db:"id" json:"id,omitempty"`
	UserID        string     `db:"user_id,noupdate" json:"userId,omitempty"`
	Username      string     `db:",readonly" json:"username,omitempty"`
	Description   string     `db:"description" json:"description,omitempty"`
	Downloadable  bool       `db:"downloadable" json:"downloadable"`
	ExpiresAt     *time.Time `db:"expires_at" json:"expiresAt,omitempty"`
	LastVisitedAt *time.Time `db:"last_visited_at" json:"lastVisitedAt,omitempty"`
	ResourceIDs   string     `db:"resource_ids" json:"resourceIds,omitempty"`
	ResourceType  string     `db:"resource_type" json:"resourceType,omitempty"`
	Contents      string     `db:"contents" json:"contents,omitempty"`
	Format        string     `db:"format" json:"format,omitempty"`
	MaxBitRate    int        `db:"max_bit_rate" json:"maxBitRate,omitempty"`
	VisitCount    int        `db:"visit_count" json:"visitCount,omitempty"`
	CreatedAt     time.Time  `db:"created_at,noupdate" json:"createdAt"`
	UpdatedAt     time.Time  `db:"updated_at" json:"updatedAt"`
	Tracks        MediaFiles `db:",readonly" json:"tracks,omitempty"`
	Albums        Albums     `db:",readonly" json:"albums,omitempty"`
	URL           string     `db:",readonly" json:"-"`
	ImageURL      string     `db:",readonly" json:"-"`
}

func (s Share) CoverArtID() ArtworkID {
	ids := strings.SplitN(s.ResourceIDs, ",", 2)
	// Albums holds only what the owner can still see, so a revoked album must not lend its cover.
	if (s.ResourceType == "album" || s.ResourceType == "artist") && len(s.Albums) == 0 {
		return ArtworkID{}
	}
	switch s.ResourceType {
	case "album":
		id := s.Albums[0].ID
		if slices.ContainsFunc(s.Albums, func(al Album) bool { return al.ID == ids[0] }) {
			id = ids[0]
		}
		// No image hash: a hashed public image is cached as immutable and would outlive a revocation.
		return Album{ID: id}.CoverArtID()
	case "playlist":
		return Playlist{ID: ids[0]}.CoverArtID()
	case "artist":
		return Artist{ID: ids[0]}.CoverArtID()
	}
	// Tracks can be empty when they went missing or the owner lost access to their library.
	if len(s.Tracks) == 0 {
		return ArtworkID{}
	}
	rnd := random.Int64N(len(s.Tracks))
	return s.Tracks[rnd].CoverArtID()
}

type Shares []Share

// ToM3U8 exports the share to the Extended M3U8 format.
func (s Share) ToM3U8() string {
	return s.Tracks.ToM3U8(cmp.Or(s.Description, s.ID), false)
}

type ShareRepository interface {
	rest.Repository[Share]
	rest.Persistable[Share]
	Exists(ctx context.Context, id string) (bool, error)
	Get(ctx context.Context, id string) (*Share, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Shares, error)
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
}
