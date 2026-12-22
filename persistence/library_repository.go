package persistence

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/run"
)

type libraryRepository struct {
	sqlRepository
	artist *artistRepository
}

var (
	libCache = map[int]string{}
	libLock  sync.RWMutex
)

// ClearLibraryPathCache drops the cached library paths. Call it after rewriting the library table
// without the repository, as test suites do when they restore a database snapshot.
func ClearLibraryPathCache() {
	libLock.Lock()
	defer libLock.Unlock()
	clear(libCache)
}

// libraryNameOrder is the default order of every library listing, and what a sort by name maps to.
const libraryNameOrder SQL = "(library.name collate nocase)"

func newLibraryRepository(db DBTX, artist *artistRepository) model.LibraryRepository {
	cfg := tableConfig{sorts: map[string]SQL{"name": libraryNameOrder}}
	return &libraryRepository{newRepository[model.Library](db, "library", cfg), artist}
}

// lastScanOrNever is col, a library's last_scan_at, or the lowest time when it was never scanned, so
// "changed since the last scan" stays one comparison an index can serve.
func lastScanOrNever(col SQL) SQL {
	return "ifnull(" + col + ", -9223372036854775808)"
}

func (r *libraryRepository) Get(ctx context.Context, id int) (*model.Library, error) {
	sq := r.newSelect(ctx).Columns("*").Where(Eq{"id": id})
	res, err := r.queryOne[model.Library](ctx, sq)
	return &res, err
}

func (r *libraryRepository) GetPath(ctx context.Context, id int) (string, error) {
	l := func() string {
		libLock.RLock()
		defer libLock.RUnlock()
		if l, ok := libCache[id]; ok {
			return l
		}
		return ""
	}()
	if l != "" {
		return l, nil
	}

	libLock.Lock()
	defer libLock.Unlock()
	libs, err := r.GetAll(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "Error loading libraries from DB", "error", err)
		return "", err
	}
	for _, l := range libs {
		libCache[l.ID] = l.Path
	}
	if l, ok := libCache[id]; ok {
		return l, nil
	} else {
		return "", model.ErrNotFound
	}
}

// insert writes every column of l. A zero ID lets SQLite assign one, which is stored back in l.
func (r *libraryRepository) insert(ctx context.Context, l *model.Library) error {
	newID, err := r.queryValue[int](ctx, Insert(r.tableName).Model(l).Suffix("RETURNING id"))
	if err != nil {
		return err
	}
	l.ID = newID
	return nil
}

// libraryUpdateColumns are the columns Put may update. The others are set on insert or by the scanner.
var libraryUpdateColumns = []string{"name", "path", "remote_path", "default_new_users", "pid_album", "pid_track"}

func (r *libraryRepository) Put(ctx context.Context, l *model.Library, colsToUpdate ...string) error {
	if l.ID == model.DefaultLibraryID {
		currentLib, err := r.Get(ctx, 1)
		// if we are creating it, it's ok.
		if err == nil { // it exists, so we are updating it
			if currentLib.Path != l.Path {
				return fmt.Errorf("%w: path for library with ID 1 cannot be changed", model.ErrValidation)
			}
		}
	}

	var err error
	l.UpdatedAt = time.Now()
	if l.ID == 0 {
		// Insert with autoassigned ID
		l.CreatedAt = time.Now()
		err = r.insert(ctx, l)
	} else {
		// Try to update first
		cols := libraryUpdateColumns
		if len(colsToUpdate) > 0 {
			cols = nil
			for _, c := range colsToUpdate {
				if col := toSnakeCase(c); slices.Contains(libraryUpdateColumns, col) {
					cols = append(cols, col)
				}
			}
		}
		var oldPath string
		if slices.Contains(cols, "path") {
			current, getErr := r.Get(ctx, l.ID)
			if getErr != nil && !errors.Is(getErr, model.ErrNotFound) {
				return getErr
			}
			if current != nil {
				oldPath = current.Path
			}
		}
		sq := Update(r.tableName).Model(l, append(cols, "updated_at")...).Where(Eq{"id": l.ID})
		rowsAffected, updateErr := r.executeSQL(ctx, sq)
		if updateErr != nil {
			return updateErr
		}
		if oldPath != "" {
			r.moveArtworkSources(ctx, oldPath, l.Path)
		}

		// If no rows were affected, the record doesn't exist, so insert it
		if rowsAffected == 0 {
			l.CreatedAt = time.Now()
			l.UpdatedAt = time.Now()
			err = r.insert(ctx, l)
		}
	}
	if err != nil {
		return err
	}

	// Auto-assign all libraries to all admin users
	sql := Expr(`
INSERT INTO user_library (user_id, library_id)
SELECT u.id, l.id
FROM user u
CROSS JOIN library l
WHERE u.is_admin = true
ON CONFLICT (user_id, library_id) DO NOTHING;`,
	)
	if _, err = r.executeSQL(ctx, sql); err != nil {
		return fmt.Errorf("failed to assign library to admin users: %w", err)
	}

	libLock.Lock()
	defer libLock.Unlock()
	libCache[l.ID] = l.Path
	return nil
}

// StoreMusicFolder sets the path of library 1 to the configured MusicFolder. Put refuses to change that path.
func (r *libraryRepository) StoreMusicFolder(ctx context.Context) error {
	folder := conf.Server().MusicFolder
	changed := And{Eq{"id": model.DefaultLibraryID}, NotEq{"path": folder}}
	// An UPDATE takes the write lock even when nothing matches, and a startup scan may be holding it
	if needsUpdate, err := r.exists(ctx, changed); err != nil || !needsUpdate {
		return err
	}
	defaultLib, err := r.Get(ctx, model.DefaultLibraryID)
	if err != nil {
		return err
	}
	owner, err := r.queryOne[model.Library](ctx, r.newSelect(ctx).Columns("id", "name").Where(Eq{"path": folder}))
	switch {
	case err == nil:
		return fmt.Errorf("the configured MusicFolder %q is already used by library %q (id %d): set MusicFolder back to %q, or change or remove library %q",
			folder, owner.Name, owner.ID, defaultLib.Path, owner.Name)
	case !errors.Is(err, model.ErrNotFound):
		return err
	}
	sq := Update(r.tableName).Set("path", folder).
		Set("updated_at", time.Now()).
		Where(changed)
	rowsAffected, err := r.executeSQL(ctx, sq)
	if err != nil || rowsAffected == 0 {
		return err
	}
	libLock.Lock()
	libCache[model.DefaultLibraryID] = folder
	libLock.Unlock()
	r.moveArtworkSources(ctx, defaultLib.Path, folder)
	return nil
}

// moveArtworkSources repoints the item_artwork sources under a library's oldPath to its newPath.
// It is best-effort: a row it misses is re-resolved when it fails to open.
func (r *libraryRepository) moveArtworkSources(ctx context.Context, oldPath, newPath string) {
	// Sources are stored as OS paths, so a storage URL root has no matching prefix.
	if strings.Contains(oldPath, "://") || strings.Contains(newPath, "://") {
		return
	}
	oldPrefix, newPrefix := dirPrefix(oldPath), dirPrefix(newPath)
	// A root moved into or out of itself was re-pointed, not moved: its rows may still be valid.
	if strings.HasPrefix(oldPrefix, newPrefix) || strings.HasPrefix(newPrefix, oldPrefix) {
		return
	}
	sq := Update(itemArtworkTable).
		Set("source_path", Expr("? || substr(source_path, length(?) + 1)", newPrefix, oldPrefix)).
		Where(And{Expr("substr(source_path, 1, length(?)) = ?", oldPrefix, oldPrefix), NotEq{"source": "upload"}})
	if _, err := r.executeSQL(ctx, sq); err != nil {
		slog.WarnContext(ctx, "Could not move artwork sources to the new library path", "oldPath", oldPath, "newPath", newPath, "error", err)
	}
}

// dirPrefix matches the start of the paths filepath.Join builds under root, whatever separator root ends with.
func dirPrefix(root string) string {
	sep := string(filepath.Separator)
	return strings.TrimSuffix(filepath.Clean(root), sep) + sep
}

func (r *libraryRepository) AddArtist(ctx context.Context, id int, artistID string) error {
	sq := Insert("library_artist").Columns("library_id", "artist_id").Values(id, artistID).
		Suffix(`on conflict(library_id, artist_id) do nothing`)
	_, err := r.executeSQL(ctx, sq)
	if err != nil {
		return err
	}
	return nil
}

func (r *libraryRepository) ScanBegin(ctx context.Context, id int, fullScan bool) error {
	sq := Update(r.tableName).
		Set("last_scan_started_at", time.Now()).
		Set("full_scan_in_progress", fullScan).
		Where(Eq{"id": id})
	_, err := r.executeSQL(ctx, sq)
	return err
}

func (r *libraryRepository) ScanEnd(ctx context.Context, id int) error {
	sq := Update(r.tableName).
		Set("last_scan_at", time.Now()).
		Set("full_scan_in_progress", false).
		Set("last_scan_started_at", time.Time{}).
		Where(Eq{"id": id})
	_, err := r.executeSQL(ctx, sq)
	return err
}

func (r *libraryRepository) SetScannedPID(ctx context.Context, id int, pid model.PIDConfig) error {
	sq := Update(r.tableName).
		Set("scanned_pid_album", pid.Album).
		Set("scanned_pid_track", pid.Track).
		Where(Eq{"id": id})
	_, err := r.executeSQL(ctx, sq)
	return err
}

func (r *libraryRepository) ScanInProgress(ctx context.Context) (bool, error) {
	query := r.newSelect(ctx).Where(NotEq{"last_scan_started_at": time.Time{}})
	count, err := r.count(ctx, query)
	return count > 0, err
}

func (r *libraryRepository) RefreshStats(ctx context.Context, id int) error {
	var songs, albums, artists, folders, files, missing, size int64
	var duration float64

	err := run.Parallel(
		func() (err error) {
			songs, err = r.queryValue[int64](ctx, Select("count(*) as count").From("media_file").Where(Eq{"library_id": id, "missing": false}))
			return err
		},
		func() (err error) {
			albums, err = r.queryValue[int64](ctx, Select("count(*) as count").From("album").Where(Eq{"library_id": id, "missing": false}))
			return err
		},
		func() (err error) {
			artists, err = r.queryValue[int64](ctx, Select("count(*) as count").From("library_artist la").
				Join("artist a on la.artist_id = a.id").
				Where(Eq{"la.library_id": id, "a.missing": false}))
			return err
		},
		func() (err error) {
			folders, err = r.queryValue[int64](ctx, Select("count(*) as count").From("folder").
				Where(And{
					Eq{"library_id": id, "missing": false},
					Gt{"num_audio_files": 0},
				}))
			return err
		},
		func() (err error) {
			files, err = r.queryValue[int64](ctx, Select("ifnull(sum(num_audio_files + num_playlists + json_array_length(image_files)),0) as count").
				From("folder").Where(Eq{"library_id": id, "missing": false}))
			return err
		},
		func() (err error) {
			missing, err = r.queryValue[int64](ctx, Select("count(*) as count").From("media_file").Where(Eq{"library_id": id, "missing": true}))
			return err
		},
		func() (err error) {
			size, err = r.queryValue[int64](ctx, Select("ifnull(sum(size),0) as sum").From("album").Where(Eq{"library_id": id, "missing": false}))
			return err
		},
		func() (err error) {
			duration, err = r.queryValue[float64](ctx, Select("ifnull(sum(duration),0) as sum").From("album").Where(Eq{"library_id": id, "missing": false}))
			return err
		},
	)()
	if err != nil {
		return err
	}

	sq := Update(r.tableName).
		Set("total_songs", songs).
		Set("total_albums", albums).
		Set("total_artists", artists).
		Set("total_folders", folders).
		Set("total_files", files).
		Set("total_missing_files", missing).
		Set("total_size", size).
		Set("total_duration", duration).
		Set("updated_at", time.Now()).
		Where(Eq{"id": id})
	_, err = r.executeSQL(ctx, sq)
	return err
}

func (r *libraryRepository) Delete(ctx context.Context, id int) error {
	if !loggedUser(ctx).IsAdmin {
		return model.ErrNotAuthorized
	}
	if id == 1 {
		return fmt.Errorf("%w: library with ID 1 cannot be deleted", model.ErrValidation)
	}

	err := r.delete(ctx, Eq{"id": id})
	if err != nil {
		return err
	}

	// The cascade above can drop an artist's last library_artist row; reconcile any such orphans.
	if err := r.artist.markOrphansMissing(ctx); err != nil {
		return fmt.Errorf("marking orphaned artists missing after deleting library %d: %w", id, err)
	}

	// Clear cache entry for this library only if DB operation was successful
	libLock.Lock()
	defer libLock.Unlock()
	delete(libCache, id)

	// Clean up orphaned plugin references for the deleted library
	if err := cleanupPluginLibraryReferences(ctx, r.db, id); err != nil {
		slog.ErrorContext(ctx, "Failed to cleanup plugin library references", "libraryID", id, "error", err)
	}
	return nil
}

func (r *libraryRepository) GetAll(ctx context.Context, ops ...model.QueryOptions) (model.Libraries, error) {
	sq := r.newSelect(ctx, ops...).Columns("*")
	if len(ops) == 0 || ops[0].Sort == "" {
		sq = sq.OrderBy(libraryNameOrder)
	}
	return r.queryAll[model.Libraries](ctx, sq)
}

func (r *libraryRepository) CountAll(ctx context.Context, ops ...model.QueryOptions) (int64, error) {
	sq := r.newSelect(ctx, ops...)
	return r.count(ctx, sq)
}

// REST interface methods

func (r *libraryRepository) Count(ctx context.Context, options ...rest.QueryOptions) (int64, error) {
	return r.CountAll(ctx, r.parseRestOptions(ctx, options...))
}

func (r *libraryRepository) Read(ctx context.Context, id string) (*model.Library, error) {
	idInt, err := strconv.Atoi(id)
	if err != nil {
		log.TraceContext(ctx, "Invalid library id", "id", id, "error", err)
		return nil, rest.ErrNotFound
	}
	return r.Get(ctx, idInt)
}

func (r *libraryRepository) ReadAll(ctx context.Context, options ...rest.QueryOptions) ([]model.Library, error) {
	return r.GetAll(ctx, r.parseRestOptions(ctx, options...))
}

var _ model.LibraryRepository = (*libraryRepository)(nil)
var _ rest.Repository[model.Library] = (*libraryRepository)(nil)
