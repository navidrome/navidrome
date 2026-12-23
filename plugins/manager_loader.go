package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	extism "github.com/extism/go-sdk"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/plugins/host"
	"github.com/navidrome/navidrome/scheduler"
	"github.com/tetratelabs/wazero"
	"golang.org/x/sync/errgroup"
)

// serviceContext provides dependencies needed by host service factories.
type serviceContext struct {
	pluginName  string
	manager     *Manager
	permissions *Permissions
	config      map[string]string
	users       userAccess
	libraries   libraryAccess
	hostLimit   hostLimit
	// sqliteMaxSize is the admin cap on the SQLite database, 0 for none
	sqliteMaxSize int64
}

// hostServiceEntry defines a host service for table-driven registration.
type hostServiceEntry struct {
	name          string
	hasPermission func(*Permissions) bool
	create        func(*serviceContext) ([]extism.HostFunction, io.Closer, error)
}

// hostServices defines all available host services.
// Adding a new host service only requires adding an entry here.
var hostServices = []hostServiceEntry{
	{
		name:          "Config",
		hasPermission: func(p *Permissions) bool { return true }, // Always available, no permission required
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newConfigService(ctx.pluginName, ctx.config)
			return host.RegisterConfigHostFunctions(service), nil, nil
		},
	},
	{
		name:          "SubsonicAPI",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Subsonicapi != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newSubsonicAPIService(ctx.pluginName, ctx.manager.subsonicRouter, ctx.manager.ds, ctx.users)
			return host.RegisterSubsonicAPIHostFunctions(service), nil, nil
		},
	},
	{
		name:          "Scheduler",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Scheduler != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newSchedulerService(ctx.pluginName, ctx.manager, scheduler.GetInstance())
			return host.RegisterSchedulerHostFunctions(service), service, nil
		},
	},
	{
		name:          "WebSocket",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Websocket != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			perm := ctx.permissions.Websocket
			service := newWebSocketService(ctx.manager.lifecycleCtx(), ctx.pluginName, ctx.manager, perm, ctx.hostLimit)
			return host.RegisterWebSocketHostFunctions(service), service, nil
		},
	},
	{
		name:          "Artwork",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Artwork != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newArtworkService()
			return host.RegisterArtworkHostFunctions(service), nil, nil
		},
	},
	{
		name:          "Cache",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Cache != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newCacheService(ctx.pluginName)
			return host.RegisterCacheHostFunctions(service), service, nil
		},
	},
	{
		name:          "Library",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Library != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			perm := ctx.permissions.Library
			service := newLibraryService(ctx.manager.ds, perm, ctx.libraries)
			return host.RegisterLibraryHostFunctions(service), nil, nil
		},
	},
	{
		name:          "KVStore",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Kvstore != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			perm := ctx.permissions.Kvstore
			service, err := newKVStoreService(ctx.manager.lifecycleCtx(), ctx.pluginName, perm)
			if err != nil {
				return nil, nil, err
			}
			return host.RegisterKVStoreHostFunctions(service), service, nil
		},
	},
	{
		name:          "SQLite",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Sqlite != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service, err := newSQLiteService(ctx.manager.lifecycleCtx(), ctx.pluginName, ctx.permissions.Sqlite, ctx.sqliteMaxSize)
			if err != nil {
				return nil, nil, err
			}
			return host.RegisterSQLiteHostFunctions(service), service, nil
		},
	},
	{
		name:          "Users",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Users != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newUsersService(ctx.manager.ds, ctx.users)
			return host.RegisterUsersHostFunctions(service), nil, nil
		},
	},
	{
		name:          "Matcher",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Matcher != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			hasFilesystemPerm := ctx.permissions.Library != nil && ctx.permissions.Library.Filesystem
			service := newMatcherService(
				ctx.manager.ds, hasFilesystemPerm,
				ctx.users,
				ctx.libraries,
			)
			return host.RegisterMatcherHostFunctions(service), nil, nil
		},
	},
	{
		name:          "HTTP",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Http != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			perm := ctx.permissions.Http
			service := newHTTPService(ctx.pluginName, perm, ctx.hostLimit)
			return host.RegisterHTTPHostFunctions(service), service, nil
		},
	},
	{
		name:          "Task",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Taskqueue != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			perm := ctx.permissions.Taskqueue
			maxConcurrency := int32(1)
			if perm.MaxConcurrency > 0 {
				maxConcurrency = int32(perm.MaxConcurrency)
			}
			service, err := newTaskQueueService(ctx.manager.lifecycleCtx(), ctx.pluginName, ctx.manager, maxConcurrency)
			if err != nil {
				return nil, nil, err
			}
			return host.RegisterTaskHostFunctions(service), service, nil
		},
	},
	{
		name:          "Storage",
		hasPermission: func(p *Permissions) bool { return p != nil && p.Storage != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service, err := newStorageService(ctx.pluginName)
			if err != nil {
				return nil, nil, err
			}
			return host.RegisterStorageHostFunctions(service), service, nil
		},
	},
	{
		name:          "ScrobbleRetriever",
		hasPermission: func(p *Permissions) bool { return p != nil && p.ScrobbleRetriever != nil },
		create: func(ctx *serviceContext) ([]extism.HostFunction, io.Closer, error) {
			service := newScrobbleRetrieverService(ctx.manager.ds, ctx.users)
			return host.RegisterScrobbleRetrieverHostFunctions(service), nil, nil
		},
	},
}

// extractManifest reads manifest from an .ndp package and computes its SHA-256 hash.
// This is a lightweight operation used for plugin discovery and change detection.
// It does not compile the wasm.
func (m *Manager) extractManifest(ndpPath string) (*PluginMetadata, error) {
	if m.stopped.Load() {
		return nil, errors.New("manager is stopped")
	}

	manifest, err := ReadManifest(ndpPath)
	if err != nil {
		return nil, err
	}

	sha256Hash, err := ComputeFileSHA256(ndpPath)
	if err != nil {
		return nil, fmt.Errorf("computing hash: %w", err)
	}

	return &PluginMetadata{
		Manifest: manifest,
		SHA256:   sha256Hash,
	}, nil
}

// loadEnabledPlugins loads all enabled plugins from the database.
func (m *Manager) loadEnabledPlugins(ctx context.Context) error {
	if m.ds == nil {
		return errors.New("datastore not configured")
	}

	adminCtx := adminContext(ctx)
	repo := m.ds.Plugin()

	plugins, err := repo.GetAll(adminCtx)
	if err != nil {
		return fmt.Errorf("reading plugins from DB: %w", err)
	}

	g := errgroup.Group{}
	g.SetLimit(maxPluginLoadConcurrency)

	for _, p := range plugins {
		if !p.Enabled {
			continue
		}
		// Instantiating a plugin creates its host services, so a transient load takes only the
		// ones it may actually consult.
		if m.transient != nil && !slices.Contains(m.transient.only, p.ID) {
			continue
		}

		plugin := p // Capture for goroutine
		g.Go(func() error {
			start := time.Now()
			slog.DebugContext(ctx, "Loading enabled plugin", "plugin", plugin.ID, "path", plugin.Path)

			// Panic recovery
			defer func() {
				if r := recover(); r != nil {
					slog.ErrorContext(ctx, "Panic while loading plugin", "plugin", plugin.ID, "panic", r)
				}
			}()

			if err := m.loadPluginWithConfig(&plugin); err != nil {
				// A transient load must not disable the user's plugin just for looking at it.
				if m.transient == nil {
					plugin.LastError = err.Error()
					plugin.Enabled = false
					plugin.UpdatedAt = time.Now()
					if putErr := repo.Put(adminCtx, &plugin); putErr != nil {
						slog.ErrorContext(ctx, "Failed to update plugin error in DB", "plugin", plugin.ID, "error", putErr)
					}
				}
				slog.ErrorContext(ctx, "Failed to load plugin", "plugin", plugin.ID, "error", err)
				return nil
			}

			// Clear any previous error
			if plugin.LastError != "" && m.transient == nil {
				plugin.LastError = ""
				plugin.UpdatedAt = time.Now()
				if putErr := repo.Put(adminCtx, &plugin); putErr != nil {
					slog.ErrorContext(ctx, "Failed to clear plugin error in DB", "plugin", plugin.ID, "error", putErr)
				}
			}

			m.mu.RLock()
			loadedPlugin := m.plugins[plugin.ID]
			m.mu.RUnlock()
			if loadedPlugin != nil {
				slog.InfoContext(ctx, "Loaded plugin", "plugin", plugin.ID, "manifest", loadedPlugin.manifest.Name,
					"capabilities", loadedPlugin.capabilities, "duration", time.Since(start))
			}
			return nil
		})
	}

	return g.Wait()
}

// loadPluginWithConfig loads a plugin with configuration from DB.
// The p.Path should point to an .ndp package file.
func (m *Manager) loadPluginWithConfig(p *model.Plugin) error {
	ctx := log.NewContext(m.lifecycleCtx(), "plugin", p.ID)

	if m.stopped.Load() {
		return errors.New("manager is stopped")
	}

	if !validPluginID(p.ID) {
		return fmt.Errorf("invalid plugin ID %q", p.ID)
	}

	// Track this operation
	m.loadWg.Add(1)
	defer m.loadWg.Done()

	if m.stopped.Load() {
		return errors.New("manager is stopped")
	}

	// Parse config from JSON
	pluginConfig, err := parsePluginConfig(p.Config)
	if err != nil {
		return err
	}

	// Parse users from JSON
	var allowedUsers []string
	if p.Users != "" {
		if err := json.Unmarshal([]byte(p.Users), &allowedUsers); err != nil {
			return fmt.Errorf("parsing plugin users: %w", err)
		}
	}
	users := newUserAccess(allowedUsers, p.AllUsers)

	// Parse libraries from JSON
	var allowedLibraries []int
	if p.Libraries != "" {
		if err := json.Unmarshal([]byte(p.Libraries), &allowedLibraries); err != nil {
			return fmt.Errorf("parsing plugin libraries: %w", err)
		}
	}
	libraries := newLibraryAccess(allowedLibraries, p.AllLibraries)

	limit, err := newHostLimit(p.AllowedHosts, p.RestrictHosts)
	if err != nil {
		return err
	}

	// Open the .ndp package to get manifest and wasm bytes
	pkg, err := openPackage(p.Path)
	if err != nil {
		return fmt.Errorf("opening package: %w", err)
	}

	pluginManifest := buildExtismManifest(pkg, pluginConfig)

	// Filesystem access for the library and storage permissions, applied per instance
	var fsConfig wazero.FSConfig
	if pkg.Manifest.HasLibraryFilesystemPermission() || pkg.Manifest.HasStoragePermission() {
		mounts := []mount{}

		if pkg.Manifest.HasLibraryFilesystemPermission() {
			adminCtx := adminContext(ctx)
			allLibs, err := m.ds.Library().GetAll(adminCtx, model.QueryOptions{Sort: "id"})
			if err != nil {
				return fmt.Errorf("failed to get libraries for filesystem access: %w", err)
			}
			mounts = buildMounts(ctx, allLibs, libraries, p.AllowWriteAccess)
		}

		if pkg.Manifest.HasStoragePermission() {
			pluginStore := getHostStoragePath(p.ID)
			slog.InfoContext(ctx, "Granting read-write filesystem access to plugin storage", "path", pluginStore, "id", p.ID)

			mounts = append(mounts, mount{
				hostPath:  pluginStore,
				guestPath: storageMount,
			})
		}

		fsConfig = buildFSConfig(mounts)
	}

	// Stream functions are for every plugin; the rest depend on manifest permissions
	hostFunctions := streamHostFunctions()
	var closers []io.Closer
	loaded := false
	// On success the closers are owned by the registered plugin; on any
	// failure past this point, close them so partially-created services
	// don't leak goroutines or file handles.
	defer func() {
		if !loaded {
			closeAll(closers)
		}
	}()

	svcCtx := &serviceContext{
		pluginName:    p.ID,
		manager:       m,
		permissions:   pkg.Manifest.Permissions,
		config:        pluginConfig,
		users:         users,
		libraries:     libraries,
		hostLimit:     limit,
		sqliteMaxSize: p.SQLiteMaxSize,
	}
	for _, entry := range hostServices {
		if entry.hasPermission(pkg.Manifest.Permissions) {
			funcs, closer, err := entry.create(svcCtx)
			if err != nil {
				return fmt.Errorf("creating %s service: %w", entry.name, err)
			}
			hostFunctions = append(hostFunctions, funcs...)
			if closer != nil {
				closers = append(closers, closer)
			}
		}
	}

	// Compile the plugin with all host functions
	runtimeConfig := wazero.NewRuntimeConfig().
		WithCompilationCache(m.cache).
		WithCloseOnContextDone(true)

	extismConfig := extism.PluginConfig{
		EnableWasi:                true,
		RuntimeConfig:             runtimeConfig,
		EnableHttpResponseHeaders: true,
	}
	compiled, err := extism.NewCompiledPlugin(ctx, pluginManifest, extismConfig, hostFunctions)
	if err != nil {
		return fmt.Errorf("compiling plugin: %w", err)
	}

	// Create instance to detect capabilities
	instance, err := compiled.Instance(ctx, instanceConfig(fsConfig))
	if err != nil {
		compiled.Close(ctx)
		return fmt.Errorf("creating instance: %w", err)
	}
	instance.SetLogger(extismLogger(p.ID))
	capabilities := detectCapabilities(instance)
	instance.Close(ctx)

	// Validate manifest against detected capabilities
	if err := ValidateWithCapabilities(pkg.Manifest, capabilities); err != nil {
		compiled.Close(ctx)
		return fmt.Errorf("manifest validation: %w", err)
	}

	streams := newStreamTable()
	loadedPlugin := &plugin{
		name:           p.ID,
		path:           p.Path,
		manifest:       pkg.Manifest,
		compiled:       compiled,
		capabilities:   capabilities,
		closers:        append(closers, streams),
		metrics:        m.metrics,
		users:          users,
		libraries:      libraries,
		linkByUsername: p.LinkByUsername,
		createUsers:    p.CreateUsers,
		fsConfig:       fsConfig,
		lyricsSem:      make(chan struct{}, maxConcurrentLyricsCalls),
		streams:        streams,
	}
	m.mu.Lock()
	m.plugins[p.ID] = loadedPlugin
	m.mu.Unlock()
	loaded = true

	// Init is the plugin's first chance to run arbitrary code: open sockets, create task queues,
	// schedule work. Only a caller that already intends to reach the network asks for it.
	// Use the local: loads run concurrently, so reading the map back here would race the writes.
	if m.transient == nil || m.transient.runInit {
		callPluginInit(ctx, loadedPlugin)
	}

	return nil
}

// closeAll closes host service closers accumulated before a load failure,
// so partially-created services don't leak goroutines or file handles.
func closeAll(closers []io.Closer) {
	for _, c := range closers {
		_ = c.Close()
	}
}

// parsePluginConfig parses a JSON config string into a map of string values.
// For Extism, all config values must be strings, so non-string values are serialized as JSON.
func parsePluginConfig(configJSON string) (map[string]string, error) {
	if configJSON == "" {
		return nil, nil
	}
	var rawConfig map[string]any
	if err := json.Unmarshal([]byte(configJSON), &rawConfig); err != nil {
		return nil, fmt.Errorf("parsing plugin config: %w", err)
	}
	pluginConfig := make(map[string]string)
	for key, value := range rawConfig {
		switch v := value.(type) {
		case string:
			pluginConfig[key] = v
		default:
			// Serialize non-string values as JSON
			jsonBytes, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("serializing config value %q: %w", key, err)
			}
			pluginConfig[key] = string(jsonBytes)
		}
	}
	return pluginConfig, nil
}

// extismMaxMemoryPages caps each plugin memory in 64 KiB pages; 0 means no cap. Tests lower it.
var extismMaxMemoryPages uint32

// buildExtismManifest describes the plugin to extism. It must never set AllowedPaths (extism would replace our
// jailed FSConfig) nor AllowedHosts (extism's http_request has no SSRF guard; plugins must use the HTTP host service).
func buildExtismManifest(pkg *ndpPackage, pluginConfig map[string]string) extism.Manifest {
	m := extism.Manifest{
		Wasm:   []extism.Wasm{extism.WasmData{Data: pkg.WasmBytes, Name: "main"}},
		Config: pluginConfig,
	}
	if extismMaxMemoryPages > 0 {
		m.Memory = &extism.ManifestMemory{MaxPages: extismMaxMemoryPages}
	}
	return m
}
