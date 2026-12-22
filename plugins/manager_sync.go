package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/navidrome/navidrome/core/scrobbler"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/server/events"
)

// PluginMetadata holds the extracted information from a plugin file
// without fully initializing the plugin.
type PluginMetadata struct {
	Manifest *Manifest
	SHA256   string
}

// adminContext returns a context with admin privileges for DB operations.
func adminContext(ctx context.Context) context.Context {
	return request.WithUser(ctx, model.User{IsAdmin: true})
}

func marshalManifest(m *Manifest) (string, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("marshalling manifest: %w", err)
	}
	return string(b), nil
}

// ComputeFileSHA256 computes the SHA-256 hash of a file without loading it into memory.
// This is used for quick change detection before the manifest is read again.
func ComputeFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// addPluginToDB adds a new plugin to the database as disabled.
func (m *Manager) addPluginToDB(ctx context.Context, repo model.PluginRepository, name, path string, metadata *PluginMetadata) error {
	manifest, err := marshalManifest(metadata.Manifest)
	if err != nil {
		return err
	}
	now := time.Now()
	newPlugin := &model.Plugin{
		ID:        name,
		Path:      path,
		Manifest:  manifest,
		SHA256:    metadata.SHA256,
		Enabled:   false,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := repo.Put(ctx, newPlugin); err != nil {
		return fmt.Errorf("adding plugin to DB: %w", err)
	}
	slog.InfoContext(ctx, "Discovered new plugin", "plugin", name)
	m.sendPluginRefreshEvent(ctx, events.Any)
	return nil
}

// updatePluginInDB updates an existing plugin in the database after a file change.
// If the plugin was enabled, it will be unloaded and disabled.
func (m *Manager) updatePluginInDB(ctx context.Context, repo model.PluginRepository, dbPlugin *model.Plugin, path string, metadata *PluginMetadata) error {
	manifest, err := marshalManifest(metadata.Manifest)
	if err != nil {
		return err
	}
	wasEnabled := dbPlugin.Enabled
	if wasEnabled {
		if err := m.unloadPlugin(ctx, dbPlugin.ID); err != nil {
			slog.DebugContext(ctx, "Plugin not loaded during change", "plugin", dbPlugin.ID, "error", err)
		}
	}
	dbPlugin.Path = path
	dbPlugin.Manifest = manifest
	dbPlugin.SHA256 = metadata.SHA256
	dbPlugin.Enabled = false
	dbPlugin.LastError = ""
	dbPlugin.UpdatedAt = time.Now()
	if err := repo.Put(ctx, dbPlugin); err != nil {
		return fmt.Errorf("updating plugin in DB: %w", err)
	}
	slog.InfoContext(ctx, "Plugin file changed", "plugin", dbPlugin.ID, "wasEnabled", wasEnabled)
	m.sendPluginRefreshEvent(ctx, dbPlugin.ID)
	return nil
}

// removePluginFromDB removes a plugin from the database.
// If the plugin was enabled, it will be unloaded first.
func (m *Manager) removePluginFromDB(ctx context.Context, repo model.PluginRepository, dbPlugin *model.Plugin) error {
	pluginID := dbPlugin.ID
	if dbPlugin.Enabled {
		if err := m.unloadPlugin(ctx, pluginID); err != nil {
			slog.DebugContext(ctx, "Plugin not loaded during removal", "plugin", pluginID, "error", err)
		}
	}
	if err := repo.Delete(ctx, pluginID); err != nil {
		return fmt.Errorf("deleting plugin from DB: %w", err)
	}
	// Discard any scrobbles still buffered for the removed plugin, so they are
	// not delivered to an unrelated plugin that reuses the same name later.
	// Skip names owned by builtin scrobblers: buffer entries are keyed by
	// service name, so removing a plugin file named e.g. "lastfm.ndp" must not
	// wipe the builtin Last.fm retry queue.
	if scrobbler.IsBuiltinScrobbler(pluginID) {
		slog.DebugContext(ctx, "Keeping buffered scrobbles: name is owned by a builtin scrobbler", "plugin", pluginID)
	} else if err := m.ds.ScrobbleBuffer().Discard(ctx, pluginID); err != nil {
		slog.ErrorContext(ctx, "Error discarding buffered scrobbles for removed plugin", "plugin", pluginID, "error", err)
	}
	slog.InfoContext(ctx, "Plugin removed", "plugin", pluginID)
	m.sendPluginRefreshEvent(ctx, events.Any)
	return nil
}

// syncPlugins scans the plugins folder and synchronizes with the database.
// It handles new, changed, and removed plugins by comparing SHA-256 hashes.
// - New plugins are added to DB as disabled
// - Changed plugins are updated in DB and disabled if they were enabled
// - Removed plugins are deleted from DB (after unloading if enabled)
func (m *Manager) syncPlugins(ctx context.Context, folder string) error {
	if m.ds == nil {
		return errors.New("datastore not configured")
	}

	adminCtx := adminContext(ctx)

	// Read current plugins from folder
	entries, err := os.ReadDir(folder)
	if err != nil {
		if os.IsNotExist(err) {
			slog.DebugContext(ctx, "Plugins folder does not exist", "folder", folder)
			return nil
		}
		return fmt.Errorf("reading plugins folder: %w", err)
	}

	// Build map of files in folder
	filesOnDisk := make(map[string]string) // name -> path
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), PackageExtension) {
			log.TraceContext(ctx, "Skipping non-plugin entry", "name", entry.Name(), "isDir", entry.IsDir())
			continue
		}
		name, ok := pluginIDFromPath(entry.Name())
		if !ok {
			slog.WarnContext(ctx, "Skipping plugin with unusable name", "name", entry.Name())
			continue
		}
		filesOnDisk[name] = filepath.Join(folder, entry.Name())
	}
	slog.DebugContext(ctx, "Plugin sync: scanned folder", "folder", folder, "entriesTotal", len(entries), "pluginsFound", len(filesOnDisk))

	// Get all plugins from DB
	repo := m.ds.Plugin()
	dbPlugins, err := repo.GetAll(adminCtx)
	if err != nil {
		return fmt.Errorf("reading plugins from DB: %w", err)
	}
	pluginsInDB := make(map[string]*model.Plugin)
	for i := range dbPlugins {
		pluginsInDB[dbPlugins[i].ID] = &dbPlugins[i]
	}
	slog.DebugContext(ctx, "Plugin sync: current DB state", "pluginsInDB", len(pluginsInDB))

	now := time.Now()

	// Process files on disk
	for name, path := range filesOnDisk {
		dbPlugin, exists := pluginsInDB[name]

		// Compute SHA256 first (lightweight operation) to check if plugin changed
		sha256Hash, err := ComputeFileSHA256(path)
		if err != nil {
			slog.ErrorContext(ctx, "Failed to compute SHA256 for plugin", "plugin", name, "path", path, "error", err)
			continue
		}

		// If plugin exists in DB with same hash, skip full manifest extraction
		if exists && dbPlugin.SHA256 == sha256Hash {
			// Plugin unchanged - just update path in case folder moved
			if dbPlugin.Path != path {
				dbPlugin.Path = path
				dbPlugin.UpdatedAt = now
				if err := repo.Put(adminCtx, dbPlugin); err != nil {
					slog.ErrorContext(ctx, "Failed to update plugin path in DB", "plugin", name, "error", err)
				}
			}
			delete(pluginsInDB, name)
			continue
		}

		// Plugin is new or changed - need full manifest extraction
		metadata, err := m.extractManifest(path)
		if err != nil {
			slog.ErrorContext(ctx, "Failed to extract manifest from plugin", "plugin", name, "path", path, "error", err)
			// Store error in DB if plugin exists
			if exists {
				dbPlugin.LastError = err.Error()
				dbPlugin.UpdatedAt = now
				if dbPlugin.Enabled {
					// Unload broken plugin
					if unloadErr := m.unloadPlugin(ctx, name); unloadErr != nil {
						slog.DebugContext(ctx, "Plugin not loaded", "plugin", name)
					}
					dbPlugin.Enabled = false
				}
				if putErr := repo.Put(adminCtx, dbPlugin); putErr != nil {
					slog.ErrorContext(ctx, "Failed to update plugin in DB", "plugin", name, "error", err)
				}
			}
			delete(pluginsInDB, name)
			continue
		}

		if !exists {
			// New plugin - add to DB as disabled
			if err := m.addPluginToDB(adminCtx, repo, name, path, metadata); err != nil {
				slog.ErrorContext(ctx, "Failed to add plugin to DB", "plugin", name, "error", err)
			}
		} else {
			// Plugin changed - update DB
			if err := m.updatePluginInDB(adminCtx, repo, dbPlugin, path, metadata); err != nil {
				slog.ErrorContext(ctx, "Failed to update plugin in DB", "plugin", name, "error", err)
			}
		}
		// Mark as processed
		delete(pluginsInDB, name)
	}

	// Remove plugins no longer on disk
	for _, dbPlugin := range pluginsInDB {
		if err := m.removePluginFromDB(adminCtx, repo, dbPlugin); err != nil {
			slog.ErrorContext(ctx, "Failed to delete plugin from DB", "plugin", dbPlugin.ID, "error", err)
		}
	}

	return nil
}
