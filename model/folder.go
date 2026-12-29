package model

import (
	"context"
	"fmt"
	"iter"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/navidrome/navidrome/model/id"
)

// Folder represents a folder in the library. Its path is relative to the library root.
// ALWAYS use NewFolder to create a new instance.
type Folder struct {
	ID              string                  `db:"id"`
	LibraryID       int                     `db:"library_id"`
	LibraryPath     string                  `db:",readonly" json:"-" hash:"ignore"`
	Path            string                  `db:"path"`
	Name            string                  `db:"name"`
	ParentID        string                  `db:"parent_id"`
	NumAudioFiles   int                     `db:"num_audio_files"`
	NumPlaylists    int                     `db:"num_playlists"`
	ImageFiles      []string                `db:"image_files"`
	ImagesUpdatedAt time.Time               `db:"images_updated_at"`
	LyricsFiles     map[string]LyricsTiming `db:"lyrics_files"` // By file name; nil if the folder was not scanned for lyrics files yet
	Hash            string                  `db:"hash"`
	Missing         bool                    `db:"missing"`
	UpdateAt        time.Time               `db:"updated_at"`
	CreatedAt       time.Time               `db:"created_at,noupdate"`
}

func (f Folder) AbsolutePath() string {
	return filepath.Join(f.LibraryPath, f.Path, f.Name)
}

func (f Folder) String() string {
	return f.AbsolutePath()
}

// FolderID generates a unique ID for a folder in a library.
// The ID is generated based on the library ID and the folder path relative to the library root.
// Any leading or trailing slashes are removed from the folder path.
func FolderID(lib Library, path string) string {
	path = strings.TrimPrefix(path, lib.Path)
	path = strings.TrimPrefix(path, string(os.PathSeparator))
	path = filepath.Clean(path)
	key := fmt.Sprintf("%d:%s", lib.ID, path)
	return id.NewHash(key)
}

func NewFolder(lib Library, folderPath string) *Folder {
	newID := FolderID(lib, folderPath)
	dir, name := path.Split(folderPath)
	dir = path.Clean(dir)
	var parentID string
	if dir == "." && name == "." {
		dir = ""
		parentID = ""
	} else {
		parentID = FolderID(lib, dir)
	}
	return &Folder{
		LibraryID:   lib.ID,
		ID:          newID,
		Path:        dir,
		Name:        name,
		ParentID:    parentID,
		ImageFiles:  []string{},
		LyricsFiles: map[string]LyricsTiming{},
		UpdateAt:    time.Now(),
		CreatedAt:   time.Now(),
	}
}

type FolderCursor = iter.Seq2[Folder, error]

type FolderUpdateInfo struct {
	UpdatedAt       time.Time
	Hash            string
	ImageFiles      []string
	ImagesUpdatedAt time.Time
}

type FolderRepository interface {
	Get(ctx context.Context, id string) (*Folder, error)
	GetByPath(ctx context.Context, lib Library, path string) (*Folder, error)
	GetAll(ctx context.Context, options ...QueryOptions) ([]Folder, error)
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	GetFolderUpdateInfo(ctx context.Context, lib Library, targetPaths ...string) (map[string]FolderUpdateInfo, error)
	// HasAudioOutsideFolders reports whether any folder in parent's subtree
	// (including parent itself) contains audio files and is not one of the
	// given folder IDs.
	HasAudioOutsideFolders(ctx context.Context, parent Folder, excludeFolderIDs []string) (bool, error)
	Put(ctx context.Context, f *Folder) error
	MarkMissing(ctx context.Context, missing bool, ids ...string) error
	GetTouchedWithPlaylists(ctx context.Context) (FolderCursor, error)
	// GetAllWithPlaylists returns all non-missing folders with playlists, ignoring
	// the scan-timestamp gate used by GetTouchedWithPlaylists.
	GetAllWithPlaylists(ctx context.Context) (FolderCursor, error)
}
