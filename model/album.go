package model

import (
	"context"
	"iter"
	"math"
	"sync"
	"time"

	"github.com/deluan/rest"
	"github.com/gohugoio/hashstructure"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model/criteria"
)

type Album struct {
	Annotations `db:",readonly" hash:"ignore"`
	ItemImage   `db:",readonly" hash:"ignore"`

	ID            string `db:"id" json:"id"`
	LibraryID     int    `db:"library_id" json:"libraryId"`
	LibraryPath   string `db:",readonly" json:"libraryPath,omitempty" hash:"ignore"`
	LibraryName   string `db:",readonly" json:"libraryName" hash:"ignore"`
	Name          string `db:"name" json:"name"`
	EmbedArtPath  string `db:"embed_art_path" json:"-"`
	AlbumArtistID string `db:"album_artist_id" json:"albumArtistId"` // Deprecated, use Participants
	// AlbumArtist is the display name used for the album artist.
	AlbumArtist          string   `db:"album_artist" json:"albumArtist"`
	MaxYear              int      `db:"max_year" json:"maxYear"`
	MinYear              int      `db:"min_year" json:"minYear"`
	Date                 string   `db:"date" json:"date,omitempty"`
	MaxOriginalYear      int      `db:"max_original_year" json:"maxOriginalYear"`
	MinOriginalYear      int      `db:"min_original_year" json:"minOriginalYear"`
	OriginalDate         string   `db:"original_date" json:"originalDate,omitempty"`
	ReleaseDate          string   `db:"release_date" json:"releaseDate,omitempty"`
	Compilation          bool     `db:"compilation" json:"compilation"`
	Comment              string   `db:"comment" json:"comment,omitempty"`
	SongCount            int      `db:"song_count" json:"songCount"`
	Duration             float32  `db:"duration" json:"duration"`
	Size                 int64    `db:"size" json:"size"`
	Discs                Discs    `db:"discs" json:"discs,omitempty"`
	SortAlbumName        string   `db:"sort_album_name" json:"sortAlbumName,omitempty"`
	SortAlbumArtistName  string   `db:"sort_album_artist_name" json:"sortAlbumArtistName,omitempty"`
	OrderAlbumName       string   `db:"order_album_name" json:"orderAlbumName"`
	OrderAlbumArtistName string   `db:"order_album_artist_name" json:"orderAlbumArtistName"`
	CatalogNum           string   `db:"catalog_num" json:"catalogNum,omitempty"`
	MbzAlbumID           string   `db:"mbz_album_id" json:"mbzAlbumId,omitempty"`
	MbzAlbumArtistID     string   `db:"mbz_album_artist_id" json:"mbzAlbumArtistId,omitempty"`
	MbzAlbumType         string   `db:"mbz_album_type" json:"mbzAlbumType,omitempty"`
	MbzAlbumComment      string   `db:"mbz_album_comment" json:"mbzAlbumComment,omitempty"`
	MbzReleaseGroupID    string   `db:"mbz_release_group_id" json:"mbzReleaseGroupId,omitempty"`
	FolderIDs            []string `db:"folder_ids" json:"-" hash:"set"` // All folders that contain media_files for this album
	ExplicitStatus       string   `db:"explicit_status" json:"explicitStatus"`
	RGAlbumGain          *float64 `db:"rg_album_gain" json:"rgAlbumGain"`
	RGAlbumPeak          *float64 `db:"rg_album_peak" json:"rgAlbumPeak"`

	// External metadata fields
	Description           string     `db:"description" json:"description,omitempty" hash:"ignore"`
	SmallImageUrl         string     `db:"small_image_url" json:"smallImageUrl,omitempty" hash:"ignore"`
	MediumImageUrl        string     `db:"medium_image_url" json:"mediumImageUrl,omitempty" hash:"ignore"`
	LargeImageUrl         string     `db:"large_image_url" json:"largeImageUrl,omitempty" hash:"ignore"`
	ExternalUrl           string     `db:"external_url" json:"externalUrl,omitempty" hash:"ignore"`
	ExternalInfoUpdatedAt *time.Time `db:"external_info_updated_at" json:"externalInfoUpdatedAt" hash:"ignore"`

	Genre        string       `db:"genre" json:"genre" hash:"ignore"`               // Easy access to the most common genre
	Genres       Genres       `db:",readonly" json:"genres" hash:"ignore"`          // Easy access to all genres for this album
	Tags         Tags         `db:"tags" json:"tags,omitempty" hash:"ignore"`       // Only the tags in AlbumLevelTags
	Participants Participants `db:"participants" json:"participants" hash:"ignore"` // All artists that participated in this album

	Missing    bool      `db:"missing" json:"missing"`                             // If all file of the album ar missing
	ImportedAt time.Time `db:"imported_at" json:"importedAt" hash:"ignore"`        // When this album was imported/updated
	CreatedAt  time.Time `db:"created_at,noupdate" json:"createdAt" hash:"ignore"` // Oldest CreatedAt for all songs in this album
	BirthTime  time.Time `db:"birth_time,noupdate" json:"birthTime" hash:"ignore"` // Oldest BirthTime for all songs in this album
	UpdatedAt  time.Time `db:"updated_at" json:"updatedAt"`                        // Newest UpdatedAt for all songs in this album
}

// RecentlyAddedAt is the timestamp the "recently added" sort uses, so API clients can reproduce
// that order. The other timestamps are fallbacks for legacy rows.
func (a Album) RecentlyAddedAt() time.Time {
	return recentlyAddedAt(a.BirthTime, a.CreatedAt, a.UpdatedAt, a.ImportedAt)
}

func (a Album) CoverArtID() ArtworkID {
	return artworkIDFromAlbum(a)
}

func (a Album) FullName() string {
	if v := a.Tags.First(TagAlbumVersion); conf.Server().Subsonic.AppendAlbumVersion && v != "" {
		return appendSuffix(a.Name, v)
	}
	return a.Name
}

// Equals compares two Album structs, ignoring calculated fields
func (a Album) Equals(other Album) bool {
	// Normalize float32 values to avoid false negatives
	a.Duration = float32(math.Floor(float64(a.Duration)))
	other.Duration = float32(math.Floor(float64(other.Duration)))

	opts := &hashstructure.HashOptions{
		IgnoreZeroValue: true,
		ZeroNil:         true,
	}
	hash1, _ := hashstructure.Hash(a, opts)
	hash2, _ := hashstructure.Hash(other, opts)

	return hash1 == hash2
}

// AlbumLevelTags contains all Tags marked as `album: true` in the mappings.yaml file. They are not
// "first-class citizens" in the Album struct, but are still stored in the album table, in the `tags` column.
var AlbumLevelTags = sync.OnceValue(func() map[TagName]struct{} {
	tags := make(map[TagName]struct{})
	m := TagMappings()
	for t, conf := range m {
		if conf.Album {
			tags[t] = struct{}{}
		}
	}
	return tags
})

func (a *Album) SetTags(tags TagList) {
	a.Tags = tags.GroupByFrequency()
	for k := range a.Tags {
		if _, ok := AlbumLevelTags()[k]; !ok {
			delete(a.Tags, k)
		}
	}
}

type Discs map[int]string

func (d Discs) Add(discNumber int, discSubtitle string) {
	d[discNumber] = discSubtitle
}

type DiscID struct {
	AlbumID     string `json:"albumId"`
	ReleaseDate string `json:"releaseDate"`
	DiscNumber  int    `json:"discNumber"`
}

type Albums []Album

type AlbumCursor = iter.Seq2[Album, error]

type AlbumRepository interface {
	rest.Repository[Album]
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Exists(ctx context.Context, id string) (bool, error)
	Put(ctx context.Context, m *Album) error
	UpdateExternalInfo(ctx context.Context, m *Album) error
	Get(ctx context.Context, id string) (*Album, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Albums, error)
	// GetAllByCriteria returns the albums matching c, sorted and paged by it. Missing albums are left out unless c names the missing field.
	GetAllByCriteria(ctx context.Context, c criteria.Criteria) (Albums, error)
	// CountByCriteria counts the albums GetAllByCriteria would return without c's limit and offset.
	CountByCriteria(ctx context.Context, c criteria.Criteria) (int64, error)
	// BucketsByCriteria groups the albums c matches, ignoring its Offset and Limit, by req.Field.
	BucketsByCriteria(ctx context.Context, c criteria.Criteria, req BucketRequest) (BucketPage, error)
	// SectionsByCriteria returns the buckets of levels that overlap the page of albums c matches, in list order.
	SectionsByCriteria(ctx context.Context, c criteria.Criteria, levels []BucketField) ([]Section, error)
	// StatsByCriteria aggregates fields over the distinct albums c matches, ignoring its Offset, Limit and Expand.
	StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []StatField) (map[string]FieldStats, error)
	// GetSoleAlbumArtistIDsInSubtrees returns the sole album artists of the albums with folders in
	// any of the given library-relative subtrees.
	GetSoleAlbumArtistIDsInSubtrees(ctx context.Context, lib Library, paths ...string) ([]string, error)
	GetCursor(ctx context.Context, options ...QueryOptions) (AlbumCursor, error)
	GetYears(ctx context.Context, libraryIDs ...int) ([]int, error)

	// The following methods are used by the scanner and core.Maintenance:
	Touch(ctx context.Context, ids ...string) error
	TouchByMissingFolder(ctx context.Context) (int64, error)
	GetTouchedAlbums(ctx context.Context, libID int) (AlbumCursor, error)
	RefreshPlayCounts(ctx context.Context) (int64, error)
	CopyAttributes(ctx context.Context, fromID, toID string, columns ...string) error

	AnnotatedRepository
	SearchableRepository[Albums]
}
