package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/log"
)

// ErrPluginEnabled is returned by ResetPluginData, as an enabled plugin has its data files open.
var ErrPluginEnabled = errors.New("plugin is enabled")

// pluginDataDir returns the folder that holds the plugin's KVStore, task queue and storage.
func pluginDataDir(id string) string {
	return filepath.Join(conf.Server().DataFolder.String(), "plugins", id)
}

// hasPluginData reports whether the plugin may have data. A folder that can't be read counts as data,
// because syncPlugins does not check again until the package changes.
func hasPluginData(id string) bool {
	dir := pluginDataDir(id)
	info, err := os.Stat(dir)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	if !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	return err != nil || len(entries) > 0
}

func removePluginData(id string) error {
	if !validPluginID(id) {
		return fmt.Errorf("invalid plugin ID %q", id)
	}
	dir := pluginDataDir(id)
	// Packages live here too by default, so the ID "foo.ndp" points at the package of plugin "foo"
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		return nil
	}
	return os.RemoveAll(dir)
}

// isSamePlugin compares the names in two versions of a manifest. An unreadable one never matches.
func isSamePlugin(oldManifest string, newManifest *Manifest) bool {
	var old struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(oldManifest), &old); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(old.Name), strings.TrimSpace(newManifest.Name))
}

// ResetPluginData deletes everything a disabled plugin stored, keeping its configuration and permissions.
func (m *Manager) ResetPluginData(ctx context.Context, id string) error {
	if m.ds == nil {
		return errors.New("datastore not configured")
	}

	adminCtx := adminContext(ctx)
	repo := m.ds.Plugin()

	plugin, err := repo.Get(adminCtx, id)
	if err != nil {
		return fmt.Errorf("getting plugin from DB: %w", err)
	}
	if plugin.Enabled {
		return ErrPluginEnabled
	}

	// A plugin auto-disabled in the DB may still be running, see UnloadDisabledPlugins
	if err := m.unloadPlugin(ctx, id); err != nil {
		log.Debug(ctx, "Plugin was not loaded", "plugin", id)
	}

	if err := removePluginData(id); err != nil {
		return fmt.Errorf("deleting plugin data: %w", err)
	}

	plugin.LeftoverData = false
	// The error may come from the deleted data, and the UI blocks enabling while it is set
	plugin.LastError = ""
	if err := repo.Put(adminCtx, plugin); err != nil {
		return fmt.Errorf("updating plugin in DB: %w", err)
	}

	log.Info(ctx, "Reset plugin data", "plugin", id)
	m.sendPluginRefreshEvent(ctx, id)
	return nil
}
