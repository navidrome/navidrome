package artwork

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
)

const (
	maxArtistFolderTraversalDepth = 3
)

func fromArtistFolder(ctx context.Context, libFS fs.FS, libPath, artistFolder, pattern string) sourceFunc {
	return func() (io.ReadCloser, string, error) {
		if libFS == nil {
			return nil, "", errors.New("artist folder lookup unavailable")
		}
		rel, err := filepath.Rel(libPath, artistFolder)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, "", fmt.Errorf(`artist folder '%s' is outside library '%s'`, artistFolder, libPath)
		}
		// fs.Glob needs forward slashes; filepath.Rel returns backslashes on Windows.
		rel = filepath.ToSlash(rel)
		current := artistFolder
		var unreadable error
		for range maxArtistFolderTraversalDepth {
			reader, hit, err := findImageInFolder(ctx, libFS, rel, current, pattern)
			if err == nil {
				return reader, hit, nil
			}
			if errors.Is(err, errSourceUnreadable) {
				unreadable = err
			}
			if rel == "." {
				break // reached library root
			}
			rel = path.Dir(rel)
			current = filepath.Dir(current)
		}
		if unreadable != nil {
			return nil, "", unreadable
		}
		return nil, "", fmt.Errorf(`no matches for '%s' in '%s' or its parent directories (within library)`, pattern, artistFolder)
	}
}

// findImageInFolder returns the first image matching pattern; absFolder is only used for
// the returned display path and log messages.
func findImageInFolder(ctx context.Context, libFS fs.FS, relFolder, absFolder, pattern string) (io.ReadCloser, string, error) {
	log.TraceContext(ctx, "Artwork: Looking for artist image", "pattern", pattern, "folder", absFolder)
	globPattern := pattern
	if relFolder != "." {
		globPattern = path.Join(escapeGlobLiteral(relFolder), pattern)
	}
	matches, err := fs.Glob(libFS, globPattern)
	if err != nil {
		slog.WarnContext(ctx, "Artwork: Error matching artist image pattern", "pattern", pattern, "folder", absFolder, "error", err)
		return nil, "", err
	}

	imagePaths := slice.Filter(matches, model.IsImageFile)

	// Prefer base filenames over numeric-suffixed ones (artist.jpg before artist.1.jpg)
	slices.SortFunc(imagePaths, compareImageFiles)

	var openErr error
	for _, p := range imagePaths {
		f, err := libFS.Open(p)
		if err != nil {
			slog.WarnContext(ctx, "Artwork: Could not open cover art file", "file", p, "error", err)
			openErr = fmt.Errorf("%w: %s: %w", errSourceUnreadable, p, err)
			continue
		}
		_, name := path.Split(p)
		return f, filepath.Join(absFolder, name), nil
	}
	if openErr != nil {
		return nil, "", openErr
	}

	return nil, "", fmt.Errorf(`no matches for '%s' in '%s'`, pattern, absFolder)
}

func escapeGlobLiteral(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\\', '*', '?', '[', ']':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// loadArtistAlbumRoots returns one path per album — the deepest folder holding
// all of that album's tracks — so an album split into disc subfolders can't
// pull the artist folder's common prefix below the artist level.
func loadArtistAlbumRoots(ctx context.Context, ds model.DataStore, albums model.Albums) ([]string, []string, *time.Time, error) {
	var folderIDs []string
	for _, album := range albums {
		folderIDs = append(folderIDs, album.FolderIDs...)
	}
	folders, err := loadFolders(ctx, ds, folderIDs)
	if err != nil {
		return nil, nil, nil, err
	}

	pathByID := slice.ToMap(folders, func(f model.Folder) (string, string) {
		return f.ID, f.AbsolutePath()
	})
	var roots []string
	for _, album := range albums {
		var albumPaths []string
		for _, fid := range album.FolderIDs {
			if p, ok := pathByID[fid]; ok {
				albumPaths = append(albumPaths, p)
			}
		}
		if len(albumPaths) > 0 {
			roots = append(roots, commonDir(albumPaths))
		}
	}

	imgFiles, updatedAt := folderImages(folders)
	return roots, imgFiles, &updatedAt, nil
}

// commonDir returns the deepest directory containing all paths. Trailing
// separators keep the comparison on segment boundaries, so a shared name
// fragment (".../Album" and ".../Album2") is never read as a shared directory.
func commonDir(paths []string) string {
	sep := string(filepath.Separator)
	common := str.LongestCommonPrefix(slice.Map(paths, func(p string) string { return p + sep }))
	if !strings.HasSuffix(common, sep) {
		common, _ = filepath.Split(common)
	}
	return filepath.Clean(common)
}

// artistLibrary holds where one library keeps an artist's albums. Each library is searched on its
// own: a folder shared by albums of two libraries is outside both of them.
type artistLibrary struct {
	lib      libraryView
	folder   string // "" when the artist folder is not a known folder of this library
	imgFiles []string
}

// loadArtistLibraries returns one artistLibrary per library holding albums, sorted by library ID.
// A library that cannot be opened is skipped and reported as unreadable, unless none can be opened.
func loadArtistLibraries(ctx context.Context, ds model.DataStore, albums model.Albums) (libs []artistLibrary, unreadable bool, err error) {
	byLib := slice.Group(albums, func(al model.Album) int { return al.LibraryID })
	var viewErr error
	for _, libID := range slices.Sorted(maps.Keys(byLib)) {
		lib, err := loadLibraryView(ctx, ds, libID)
		if err != nil {
			slog.WarnContext(ctx, "Artwork: Could not open library for artist image lookup", "libID", libID, "error", err)
			viewErr = err
			continue
		}
		roots, imgFiles, _, err := loadArtistAlbumRoots(ctx, ds, byLib[libID])
		if err != nil {
			return nil, false, err
		}
		folder, _, err := loadArtistFolder(ctx, ds, libID, roots)
		if err != nil {
			return nil, false, err
		}
		libs = append(libs, artistLibrary{lib: lib, folder: folder, imgFiles: imgFiles})
	}
	if len(libs) == 0 && viewErr != nil {
		return nil, false, viewErr
	}
	return libs, viewErr != nil, nil
}

func loadArtistFolder(ctx context.Context, ds model.DataStore, libID int, paths []string) (string, time.Time, error) {
	if len(paths) == 0 {
		return "", time.Time{}, nil
	}

	// paths holds one root per album: two or more distinct roots already meet at
	// the artist folder, while a single root is an album folder needing a climb.
	roots := slices.Compact(slices.Sorted(slices.Values(paths)))
	folderPath := commonDir(roots)
	if len(roots) < 2 {
		folderPath = filepath.Dir(folderPath)
	}

	// Cleaned like the album paths; Join keeps an empty path empty, Clean would return ".".
	libPath, _ := ds.Library().GetPath(ctx, libID)
	libPath = filepath.Join(libPath)
	folderID := model.FolderID(model.Library{ID: libID, Path: libPath}, folderPath)

	log.TraceContext(ctx, "Artwork: Calculating artist folder details", "folderPath", folderPath, "folderID", folderID,
		"libPath", libPath, "libID", libID, "albumPaths", paths)

	folders, err := ds.Folder().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"folder.id": folderID, "missing": false}})
	if err != nil || len(folders) == 0 {
		slog.WarnContext(ctx, "Artwork: Could not find folder for artist", "folderPath", folderPath, "id", folderID,
			"libPath", libPath, "libID", libID, "error", err)
		return "", time.Time{}, err
	}
	return folderPath, folders[0].ImagesUpdatedAt, nil
}

// findImageInArtistFolder matches an image by MBID or artist name (case-insensitive), "" if none.
func findImageInArtistFolder(folder, mbzArtistID, artistName string) string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	for _, candidate := range []string{mbzArtistID, artistName} {
		if candidate == "" {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			base := utils.BaseName(name)
			if strings.EqualFold(base, candidate) && model.IsImageFile(name) {
				return filepath.Join(folder, name)
			}
		}
	}
	return ""
}
