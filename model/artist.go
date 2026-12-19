package model

import (
	"context"
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model/criteria"
)

type Artist struct {
	Annotations `db:",readonly"`
	ItemImage   `db:",readonly"`

	ID string `db:"id" json:"id"`

	// Data based on tags
	Name            string `db:"name" json:"name"`
	SortArtistName  string `db:"sort_artist_name,omitempty" json:"sortArtistName,omitempty"`
	OrderArtistName string `db:"order_artist_name" json:"orderArtistName,omitempty"`
	MbzArtistID     string `db:"mbz_artist_id,omitempty" json:"mbzArtistId,omitempty"`

	// Data calculated from files
	Stats      map[Role]ArtistStats `db:",readonly" json:"stats,omitempty"`
	Libraries  []Library            `db:",readonly" json:"-"`
	Size       int64                `db:",readonly" json:"size,omitempty"`
	AlbumCount int                  `db:",readonly" json:"albumCount,omitempty"`
	SongCount  int                  `db:",readonly" json:"songCount,omitempty"`

	// Data imported from external sources
	Biography             string     `db:"biography" json:"biography,omitempty"`
	SmallImageUrl         string     `db:"small_image_url" json:"smallImageUrl,omitempty"`
	MediumImageUrl        string     `db:"medium_image_url" json:"mediumImageUrl,omitempty"`
	LargeImageUrl         string     `db:"large_image_url" json:"largeImageUrl,omitempty"`
	ExternalUrl           string     `db:"external_url" json:"externalUrl,omitempty"`
	SimilarArtists        Artists    `db:"similar_artists" json:"-"`
	ExternalInfoUpdatedAt *time.Time `db:"external_info_updated_at" json:"externalInfoUpdatedAt,omitempty"`

	Missing bool `db:"missing" json:"missing"`

	UploadedImage string `db:"uploaded_image" json:"uploadedImage,omitempty"`

	CreatedAt *time.Time `db:"created_at,noupdate" json:"createdAt,omitempty"`
	UpdatedAt *time.Time `db:"updated_at" json:"updatedAt,omitempty"`
}

type ArtistStats struct {
	SongCount  int   `json:"songCount"`
	AlbumCount int   `json:"albumCount"`
	Size       int64 `json:"size"`
}

func (a Artist) ArtistImageUrl() string {
	if a.LargeImageUrl != "" {
		return a.LargeImageUrl
	}
	if a.MediumImageUrl != "" {
		return a.MediumImageUrl
	}
	return a.SmallImageUrl
}

func (a Artist) CoverArtID() ArtworkID {
	return artworkIDFromArtist(a)
}

func (a Artist) UploadedImagePath() string {
	return UploadedImagePath(consts.EntityArtist, a.UploadedImage)
}

// Roles returns the roles this artist has participated in., based on the Stats field
func (a Artist) Roles() []Role {
	return slices.Collect(maps.Keys(a.Stats))
}

type Artists []Artist

type ArtistIndex struct {
	ID      string
	Artists Artists
}
type ArtistIndexes []ArtistIndex

type ArtistCursor = iter.Seq2[Artist, error]

// ArtistFields selects which library data to load for each result.
type ArtistFields struct {
	SongCount  bool
	AlbumCount bool
	Roles      bool
	Libraries  bool
}

type ArtistRepository interface {
	rest.Repository[Artist]
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Exists(ctx context.Context, id string) (bool, error)
	Put(ctx context.Context, m *Artist, colsToUpdate ...string) error
	UpdateExternalInfo(ctx context.Context, a *Artist) error
	Get(ctx context.Context, id string) (*Artist, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Artists, error)
	// GetAllByCriteria filters and sorts across the caller's libraries independently of the fields requested.
	GetAllByCriteria(ctx context.Context, c criteria.Criteria, fields ArtistFields) (Artists, error)
	// CountByCriteria counts matching artists without the limit and offset.
	CountByCriteria(ctx context.Context, c criteria.Criteria) (int64, error)
	// BucketsByCriteria groups the artists c matches, ignoring its Offset and Limit, by req.Field.
	BucketsByCriteria(ctx context.Context, c criteria.Criteria, req BucketRequest) (BucketPage, error)
	// SectionsByCriteria returns the buckets of levels that overlap the page of artists c matches, in list order.
	SectionsByCriteria(ctx context.Context, c criteria.Criteria, levels []BucketField) ([]Section, error)
	// StatsByCriteria aggregates fields over the distinct artists c matches, ignoring its Offset, Limit and Expand.
	StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []StatField) (map[string]FieldStats, error)
	GetCursor(ctx context.Context, options ...QueryOptions) (ArtistCursor, error)
	GetIndex(ctx context.Context, includeMissing bool, libraryIds []int, roles ...Role) (ArtistIndexes, error)

	// The following methods are used by the scanner and core.Maintenance:
	RefreshPlayCounts(ctx context.Context) (int64, error)
	RefreshStats(ctx context.Context, allArtists bool) (int64, error)

	AnnotatedRepository
	SearchableRepository[Artists]
}
