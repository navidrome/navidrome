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
	ID                 int       `structs:"id" json:"id" db:"id"`
	Name               string    `structs:"name" json:"name" db:"name"`
	Path               string    `structs:"path" json:"path" db:"path"`
	RemotePath         string    `structs:"remote_path" json:"remotePath" db:"remote_path"`
	LastScanAt         time.Time `structs:"last_scan_at" json:"lastScanAt" db:"last_scan_at"`
	LastScanStartedAt  time.Time `structs:"last_scan_started_at" json:"lastScanStartedAt" db:"last_scan_started_at"`
	FullScanInProgress bool      `structs:"full_scan_in_progress" json:"fullScanInProgress" db:"full_scan_in_progress"`
	UpdatedAt          time.Time `structs:"updated_at" json:"updatedAt" db:"updated_at"`
	CreatedAt          time.Time `structs:"created_at" json:"createdAt" db:"created_at"`
	TotalSongs         int       `structs:"total_songs" json:"totalSongs" db:"total_songs"`
	TotalAlbums        int       `structs:"total_albums" json:"totalAlbums" db:"total_albums"`
	TotalArtists       int       `structs:"total_artists" json:"totalArtists" db:"total_artists"`
	TotalFolders       int       `structs:"total_folders" json:"totalFolders" db:"total_folders"`
	TotalFiles         int       `structs:"total_files" json:"totalFiles" db:"total_files"`
	TotalMissingFiles  int       `structs:"total_missing_files" json:"totalMissingFiles" db:"total_missing_files"`
	TotalSize          int64     `structs:"total_size" json:"totalSize" db:"total_size"`
	TotalDuration      float64   `structs:"total_duration" json:"totalDuration" db:"total_duration"`
	DefaultNewUsers    bool      `structs:"default_new_users" json:"defaultNewUsers" db:"default_new_users"`
	PIDAlbum           string    `structs:"pid_album" json:"pidAlbum" db:"pid_album"`
	PIDTrack           string    `structs:"pid_track" json:"pidTrack" db:"pid_track"`
	ScannedPIDAlbum    string    `structs:"scanned_pid_album" json:"-" db:"scanned_pid_album"`
	ScannedPIDTrack    string    `structs:"scanned_pid_track" json:"-" db:"scanned_pid_track"`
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
