package model

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/utils/slice"
)

type Library struct {
	ID                 int       `db:"id,omitempty" json:"id"`
	Name               string    `db:"name" json:"name"`
	Path               string    `db:"path" json:"path"`
	RemotePath         string    `db:"remote_path" json:"remotePath"`
	LastScanAt         time.Time `db:"last_scan_at" json:"lastScanAt"`
	LastScanStartedAt  time.Time `db:"last_scan_started_at" json:"lastScanStartedAt"`
	FullScanInProgress bool      `db:"full_scan_in_progress" json:"fullScanInProgress"`
	UpdatedAt          time.Time `db:"updated_at" json:"updatedAt"`
	CreatedAt          time.Time `db:"created_at" json:"createdAt"`
	TotalSongs         int       `db:"total_songs" json:"totalSongs"`
	TotalAlbums        int       `db:"total_albums" json:"totalAlbums"`
	TotalArtists       int       `db:"total_artists" json:"totalArtists"`
	TotalFolders       int       `db:"total_folders" json:"totalFolders"`
	TotalFiles         int       `db:"total_files" json:"totalFiles"`
	TotalMissingFiles  int       `db:"total_missing_files" json:"totalMissingFiles"`
	TotalSize          int64     `db:"total_size" json:"totalSize"`
	TotalDuration      float64   `db:"total_duration" json:"totalDuration"`
	DefaultNewUsers    bool      `db:"default_new_users" json:"defaultNewUsers"`
	PIDAlbum           string    `db:"pid_album" json:"pidAlbum"`
	PIDTrack           string    `db:"pid_track" json:"pidTrack"`
	ScannedPIDAlbum    string    `db:"scanned_pid_album" json:"-"`
	ScannedPIDTrack    string    `db:"scanned_pid_track" json:"-"`
}

// PIDConfig holds the persistent ID specs used to compute track and album IDs.
type PIDConfig struct {
	Track string
	Album string
}

// EffectivePID returns the PID specs in effect for this library: its own overrides, falling back to
// the global config.
func (l Library) EffectivePID() PIDConfig {
	return PIDConfig{
		Track: cmp.Or(l.PIDTrack, conf.Server().PID.Track),
		Album: cmp.Or(l.PIDAlbum, conf.Server().PID.Album),
	}
}

// PIDChanged reports whether the effective PID specs differ from the ones used by the last finished
// scan of this library. A library that was never scanned counts as changed.
func (l Library) PIDChanged() bool {
	pid := l.EffectivePID()
	return !strings.EqualFold(l.ScannedPIDAlbum, pid.Album) || !strings.EqualFold(l.ScannedPIDTrack, pid.Track)
}

// NeedsPIDRescan reports whether the library has content imported with an old PID config, so it must be
// rescanned in full. A library that never finished a scan has nothing to regroup.
func (l Library) NeedsPIDRescan() bool {
	return !l.LastScanAt.IsZero() && l.PIDChanged()
}

const (
	DefaultLibraryID   = 1
	DefaultLibraryName = "Music Library"
)

type Libraries []Library

func (l Libraries) IDs() []int {
	return slice.Map(l, func(lib Library) int { return lib.ID })
}

type LibraryRepository interface {
	rest.Repository[Library]
	Get(ctx context.Context, id int) (*Library, error)
	// GetPath returns the path of the library with the given ID.
	// Its implementation must be optimized to avoid unnecessary queries.
	GetPath(ctx context.Context, id int) (string, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Libraries, error)
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Put(ctx context.Context, l *Library, colsToUpdate ...string) error
	Delete(ctx context.Context, id int) error
	StoreMusicFolder(ctx context.Context) error
	AddArtist(ctx context.Context, id int, artistID string) error

	// User-library association methods
	GetUsersWithLibraryAccess(ctx context.Context, libraryID int) (Users, error)

	// TODO These methods should be moved to a core service
	ScanBegin(ctx context.Context, id int, fullScan bool) error
	ScanEnd(ctx context.Context, id int) error
	// SetScannedPID records the PID specs used by the last finished scan of the library
	SetScannedPID(ctx context.Context, id int, pid PIDConfig) error
	ScanInProgress(ctx context.Context) (bool, error)
	RefreshStats(ctx context.Context, id int) error
}
