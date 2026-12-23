package nativeapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/deluan/rest"
	"github.com/go-chi/chi/v5"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/server"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/number"
)

func (api *Router) addPluginRoute(r chi.Router) {
	repo := api.ds.Plugin()

	r.Route("/plugin", func(r chi.Router) {
		r.Use(pluginsEnabledMiddleware)
		r.Get("/", rest.GetAll(repo))
		r.Post("/rescan", api.rescanPlugins)
		r.Route("/{id}", func(r chi.Router) {
			r.Use(server.URLParamsMiddleware)
			r.Get("/", rest.Get(repo))
			r.Put("/", api.updatePlugin)
		})
	})
}

func (api *Router) rescanPlugins(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if err := api.pluginManager.RescanPlugins(ctx); err != nil {
		slog.ErrorContext(ctx, "Error rescanning plugins", "error", err)
		http.Error(w, "Error rescanning plugins: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

// pluginsEnabledMiddleware checks if the plugins feature is enabled
func pluginsEnabledMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !conf.Server().Plugins.Enabled {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// PluginUpdateRequest represents the fields that can be updated via the API
type PluginUpdateRequest struct {
	Enabled          *bool   `json:"enabled,omitempty"`
	Config           *string `json:"config,omitempty"`
	Users            *string `json:"users,omitempty"`
	AllUsers         *bool   `json:"allUsers,omitempty"`
	Libraries        *string `json:"libraries,omitempty"`
	AllLibraries     *bool   `json:"allLibraries,omitempty"`
	AllowWriteAccess *bool   `json:"allowWriteAccess,omitempty"`
	LinkByUsername   *bool   `json:"linkByUsername,omitempty"`
	CreateUsers      *bool   `json:"createUsers,omitempty"`
	RestrictHosts    *bool   `json:"restrictHosts,omitempty"`
	AllowedHosts     *string `json:"allowedHosts,omitempty"`
	SQLiteMaxSize    *string `json:"sqliteMaxSize,omitempty"`
}

// maxPluginUpdateBody leaves room for large plugin configs.
const maxPluginUpdateBody = 1 << 20

func (api *Router) updatePlugin(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx := r.Context()
	repo := api.ds.Plugin()

	// Get existing plugin to verify it exists
	if _, err := repo.Get(ctx, id); err != nil {
		if errors.Is(err, rest.ErrPermissionDenied) {
			http.Error(w, "Access denied: admin privileges required", http.StatusForbidden)
			return
		}
		if errors.Is(err, model.ErrNotFound) {
			http.Error(w, "Plugin not found", http.StatusNotFound)
			return
		}
		slog.ErrorContext(ctx, "Error getting plugin", "id", id, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Parse update request
	var req PluginUpdateRequest
	if !server.DecodeJSONBody(w, r, maxPluginUpdateBody, &req) {
		return
	}

	// Handle the settings that can fail validation first, so an invalid value saves nothing from the request
	if err := updateValidatedSettings(ctx, api.pluginManager, repo, id, req, w); err != nil {
		slog.ErrorContext(ctx, "Error updating plugin settings", "error", err)
		return
	}

	// Handle config update (if provided)
	if req.Config != nil {
		if err := validateAndUpdateConfig(ctx, api.pluginManager, id, *req.Config, w); err != nil {
			slog.ErrorContext(ctx, "Error updating plugin config", "error", err)
			return
		}
	}

	// Handle users permission update (if provided)
	if req.Users != nil || req.AllUsers != nil {
		if err := validateAndUpdateUsers(ctx, api.pluginManager, repo, id, req, w); err != nil {
			slog.ErrorContext(ctx, "Error updating plugin users", "error", err)
			return
		}
	}

	// Handle libraries permission update (if provided)
	if req.Libraries != nil || req.AllLibraries != nil || req.AllowWriteAccess != nil {
		if err := validateAndUpdateLibraries(ctx, api.pluginManager, repo, id, req, w); err != nil {
			slog.ErrorContext(ctx, "Error updating plugin libraries", "error", err)
			return
		}
	}

	// Handle login settings update (if provided)
	if req.LinkByUsername != nil || req.CreateUsers != nil {
		if err := updateAuth(ctx, api.pluginManager, repo, id, req, w); err != nil {
			slog.ErrorContext(ctx, "Error updating plugin login settings", "error", err)
			return
		}
	}

	// Handle enable/disable
	if req.Enabled != nil {
		if *req.Enabled {
			if enableErr := api.pluginManager.EnablePlugin(ctx, id); enableErr != nil {
				slog.ErrorContext(ctx, "Error enabling plugin", "id", id, "error", enableErr)
				// Refresh plugin from DB to get the error
				plugin, err := repo.Get(ctx, id)
				if err != nil {
					slog.ErrorContext(ctx, "Error getting updated plugin after enable failure", "id", id, "error", err)
					http.Error(w, "Internal server error", http.StatusInternalServerError)
					return
				}
				// Return error response with message field for React-Admin compatibility
				// and include the plugin data so UI can update its state
				errorResponse := struct {
					Message string        `json:"message"`
					Plugin  *model.Plugin `json:"plugin"`
				}{
					Message: enableErr.Error(),
					Plugin:  plugin,
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnprocessableEntity)
				if err := json.NewEncoder(w).Encode(errorResponse); err != nil {
					slog.ErrorContext(ctx, "Error encoding enable plugin error response", "id", id, "error", err)
				}
				return
			}
		} else {
			if err := api.pluginManager.DisablePlugin(ctx, id); err != nil {
				slog.ErrorContext(ctx, "Error disabling plugin", "id", id, "error", err)
				http.Error(w, "Error disabling plugin: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
	}

	// Refresh and return updated plugin
	plugin, err := repo.Get(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "Error getting updated plugin", "id", id, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(plugin); err != nil {
		slog.ErrorContext(ctx, "Error encoding plugin response", "error", err)
	}
}

// isValidJSON checks if a string is valid JSON
func isValidJSON(s string) bool {
	var js json.RawMessage
	return json.Unmarshal([]byte(s), &js) == nil
}

// writeValidationError answers 400 with the message field that the web UI shows.
func writeValidationError(ctx context.Context, w http.ResponseWriter, id string, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	if encErr := json.NewEncoder(w).Encode(map[string]any{"message": err.Error()}); encErr != nil {
		slog.ErrorContext(ctx, "Error encoding plugin validation response", "id", id, "error", encErr)
	}
}

// validateAndUpdateConfig validates the config JSON against the plugin's schema and updates the plugin.
// Returns an error if validation or update fails (error response already written).
func validateAndUpdateConfig(ctx context.Context, pm PluginManager, id, configJSON string, w http.ResponseWriter) error {
	// Basic JSON syntax check
	if configJSON != "" && !isValidJSON(configJSON) {
		http.Error(w, "Invalid JSON in config field", http.StatusBadRequest)
		return errors.New("invalid JSON")
	}

	// Validate against plugin's config schema
	if err := pm.ValidatePluginConfig(ctx, id, configJSON); err != nil {
		slog.WarnContext(ctx, "Config validation failed", "id", id, "error", err)
		writeValidationError(ctx, w, id, err)
		return err
	}

	if err := pm.UpdatePluginConfig(ctx, id, configJSON); err != nil {
		slog.ErrorContext(ctx, "Error updating plugin config", "id", id, "error", err)
		http.Error(w, "Error updating plugin configuration: "+err.Error(), http.StatusInternalServerError)
		return err
	}
	return nil
}

// validateAndUpdateUsers validates the users JSON and updates the plugin.
// Returns an error if validation or update fails (error response already written).
func validateAndUpdateUsers(ctx context.Context, pm PluginManager, repo model.PluginRepository, id string, req PluginUpdateRequest, w http.ResponseWriter) error {
	// Get current values if not provided in request
	plugin, err := repo.Get(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "Error getting plugin for users update", "id", id, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return err
	}

	usersJSON := plugin.Users
	allUsers := plugin.AllUsers

	if req.Users != nil {
		if *req.Users != "" && !isValidJSON(*req.Users) {
			http.Error(w, "Invalid JSON in users field", http.StatusBadRequest)
			return errors.New("invalid JSON")
		}
		usersJSON = *req.Users
	}
	if req.AllUsers != nil {
		allUsers = *req.AllUsers
	}

	if err := pm.UpdatePluginUsers(ctx, id, usersJSON, allUsers); err != nil {
		slog.ErrorContext(ctx, "Error updating plugin users", "id", id, "error", err)
		http.Error(w, "Error updating plugin users: "+err.Error(), http.StatusInternalServerError)
		return err
	}
	return nil
}

// validateAndUpdateLibraries validates the libraries JSON and updates the plugin.
// Returns an error if validation or update fails (error response already written).
func validateAndUpdateLibraries(ctx context.Context, pm PluginManager, repo model.PluginRepository, id string, req PluginUpdateRequest, w http.ResponseWriter) error {
	// Get current values if not provided in request
	plugin, err := repo.Get(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "Error getting plugin for libraries update", "id", id, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return err
	}

	librariesJSON := plugin.Libraries
	allLibraries := plugin.AllLibraries
	allowWriteAccess := plugin.AllowWriteAccess

	if req.Libraries != nil {
		if *req.Libraries != "" && !isValidJSON(*req.Libraries) {
			http.Error(w, "Invalid JSON in libraries field", http.StatusBadRequest)
			return errors.New("invalid JSON")
		}
		librariesJSON = *req.Libraries
	}
	if req.AllLibraries != nil {
		allLibraries = *req.AllLibraries
	}
	if req.AllowWriteAccess != nil {
		allowWriteAccess = *req.AllowWriteAccess
	}

	if err := pm.UpdatePluginLibraries(ctx, id, librariesJSON, allLibraries, allowWriteAccess); err != nil {
		slog.ErrorContext(ctx, "Error updating plugin libraries", "id", id, "error", err)
		http.Error(w, "Error updating plugin libraries: "+err.Error(), http.StatusInternalServerError)
		return err
	}
	return nil
}

// updateAuth updates the plugin's login settings, keeping the stored value of an omitted one.
// Returns an error if the update fails (error response already written).
func updateAuth(ctx context.Context, pm PluginManager, repo model.PluginRepository, id string, req PluginUpdateRequest, w http.ResponseWriter) error {
	plugin, err := repo.Get(ctx, id)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return err
	}
	err = pm.UpdatePluginAuth(ctx, id, gg.Or(req.LinkByUsername, plugin.LinkByUsername), gg.Or(req.CreateUsers, plugin.CreateUsers))
	if err != nil {
		http.Error(w, "Error updating plugin login settings: "+err.Error(), http.StatusInternalServerError)
		return err
	}
	return nil
}

// updateValidatedSettings checks the SQLite max size, then updates it and the allowed hosts.
// Returns an error if the update fails (error response already written).
func updateValidatedSettings(ctx context.Context, pm PluginManager, repo model.PluginRepository, id string, req PluginUpdateRequest, w http.ResponseWriter) error {
	var sqliteMaxSize int64
	if req.SQLiteMaxSize != nil {
		size, err := number.ParseSize(*req.SQLiteMaxSize)
		if err != nil {
			err = fmt.Errorf("%w: SQLite max size: %w", model.ErrValidation, err)
			writeValidationError(ctx, w, id, err)
			return err
		}
		sqliteMaxSize = size
	}
	if req.AllowedHosts != nil || req.RestrictHosts != nil {
		if err := updateHosts(ctx, pm, repo, id, req, w); err != nil {
			return err
		}
	}
	if req.SQLiteMaxSize != nil {
		if err := pm.UpdatePluginSQLiteMaxSize(ctx, id, sqliteMaxSize); err != nil {
			http.Error(w, "Error updating plugin SQLite max size: "+err.Error(), http.StatusInternalServerError)
			return err
		}
	}
	return nil
}

// updateHosts updates the plugin's allowed hosts, keeping the stored value of an omitted field.
// Returns an error if the update fails (error response already written).
func updateHosts(ctx context.Context, pm PluginManager, repo model.PluginRepository, id string, req PluginUpdateRequest, w http.ResponseWriter) error {
	plugin, err := repo.Get(ctx, id)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return err
	}
	err = pm.UpdatePluginHosts(ctx, id, gg.Or(req.AllowedHosts, plugin.AllowedHosts), gg.Or(req.RestrictHosts, plugin.RestrictHosts))
	if errors.Is(err, model.ErrValidation) {
		writeValidationError(ctx, w, id, err)
		return err
	}
	if err != nil {
		http.Error(w, "Error updating plugin allowed hosts: "+err.Error(), http.StatusInternalServerError)
		return err
	}
	return nil
}
