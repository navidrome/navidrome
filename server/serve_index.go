package server

import (
	"encoding/json"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/conf/mime"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/pluginauth"
	"github.com/navidrome/navidrome/core/quickconnect"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
)

// Index serves the web UI. logins may be nil, which turns plugin logins off.
func Index(ds model.DataStore, fs fs.FS, logins *pluginauth.Service) http.HandlerFunc {
	return serveIndex(ds, fs, nil, logins)
}

func IndexWithShare(ds model.DataStore, fs fs.FS, shareInfo *model.Share) http.HandlerFunc {
	return serveIndex(ds, fs, shareInfo, nil)
}

// serveIndex injects the config in the `index.html` template
func serveIndex(ds model.DataStore, fs fs.FS, shareInfo *model.Share, logins *pluginauth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := ds.User().CountAll(r.Context())
		firstTime := c == 0 && err == nil

		t, err := getIndexTemplate(r, fs)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		appConfig := map[string]any{
			"version":                   consts.Version,
			"firstTime":                 firstTime,
			"variousArtistsId":          consts.VariousArtistsID,
			"baseURL":                   str.SanitizeText(strings.TrimSuffix(conf.Server().BasePath, "/")),
			"loginBackgroundURL":        str.SanitizeText(conf.Server().UILoginBackgroundURL),
			"welcomeMessage":            str.SanitizeHTML(conf.Server().UIWelcomeMessage),
			"maxSidebarPlaylists":       conf.Server().MaxSidebarPlaylists,
			"enableTranscodingConfig":   conf.Server().EnableTranscodingConfig,
			"enableDownloads":           conf.Server().EnableDownloads,
			"enableFavourites":          conf.Server().EnableFavourites,
			"enableStarRating":          conf.Server().EnableStarRating,
			"defaultTheme":              conf.Server().DefaultTheme,
			"defaultLanguage":           conf.Server().DefaultLanguage,
			"defaultUIVolume":           conf.Server().DefaultUIVolume,
			"uiSearchDebounceMs":        conf.Server().UISearchDebounceMs,
			"uiCoverArtSize":            conf.Server().UICoverArtSize,
			"uiAppendRemixers":          conf.Server().UIAppendRemixers,
			"enableCoverAnimation":      conf.Server().EnableCoverAnimation,
			"pidAlbum":                  conf.Server().PID.Album,
			"pidTrack":                  conf.Server().PID.Track,
			"enableNowPlaying":          conf.Server().EnableNowPlaying,
			"playbackReportIntervalMs":  conf.Server().UIPlaybackReportInterval.Milliseconds(),
			"gaTrackingId":              conf.Server().GATrackingID,
			"losslessFormats":           strings.ToUpper(strings.Join(mime.LosslessFormats, ",")),
			"devActivityPanel":          conf.Server().DevActivityPanel,
			"enableUserEditing":         conf.Server().EnableUserEditing,
			"hidePasswordLogin":         conf.Server().HidePasswordLogin,
			"enableReportRealPaths":     conf.Server().EnableReportRealPaths,
			"enableArtworkUpload":       conf.Server().EnableArtworkUpload,
			"enableSharing":             conf.Server().EnableSharing,
			"shareURL":                  conf.Server().ShareURL,
			"defaultDownloadableShare":  conf.Server().DefaultDownloadableShare,
			"devSidebarPlaylists":       conf.Server().DevSidebarPlaylists,
			"lastFMEnabled":             conf.Server().LastFM.Enabled,
			"devShowArtistPage":         conf.Server().DevShowArtistPage,
			"devUIShowConfig":           conf.Server().DevUIShowConfig,
			"devNewEventStream":         conf.Server().DevNewEventStream,
			"listenBrainzEnabled":       conf.Server().ListenBrainz.Enabled,
			"enableExternalServices":    conf.Server().EnableExternalServices,
			"enableReplayGain":          conf.Server().EnableReplayGain,
			"enableQuickConnect":        quickconnect.Enabled(),
			"defaultDownsamplingFormat": conf.Server().DefaultDownsamplingFormat,
			"separator":                 string(os.PathSeparator),
			"enableInspect":             conf.Server().Inspect.Enabled,
			"pluginsEnabled":            conf.Server().Plugins.Enabled,
			"extAuthLogoutURL":          conf.Server().ExtAuth.LogoutURL,
		}
		if strings.HasPrefix(conf.Server().UILoginBackgroundURL, "/") {
			appConfig["loginBackgroundURL"] = path.Join(conf.Server().BasePath, conf.Server().UILoginBackgroundURL)
		}
		if auth := handleLoginFromHeaders(ds, r); auth != nil {
			appConfig["auth"] = auth
		} else if logins != nil {
			session, loginError := loginFromHandoff(ds, logins, w, r)
			if session != nil {
				appConfig["session"] = session
			}
			if loginError != "" {
				appConfig["loginError"] = loginError
			}
			// Also on a successful handoff: a logout returns to the login page without reloading this config
			appConfig["pluginLogins"] = pluginLoginButtons(r.Context(), logins)
		}
		appConfigJson, err := json.Marshal(appConfig)
		if err != nil {
			slog.ErrorContext(r.Context(), "Error converting config to JSON", "config", appConfig, "error", err)
		} else {
			log.TraceContext(r.Context(), "Injecting config in index.html", "config", string(appConfigJson))
		}

		slog.Debug("UI configuration", "appConfig", appConfig)
		version := consts.Version
		if version != "dev" {
			version = "v" + version
		}
		data := map[string]any{
			"AppConfig": string(appConfigJson),
			"Version":   version,
		}
		addShareData(r, data, shareInfo)

		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		err = t.Execute(w, data)
		if err != nil {
			slog.ErrorContext(r.Context(), "Could not execute `index.html` template", "error", err)
		}
	}
}

func getIndexTemplate(r *http.Request, fs fs.FS) (*template.Template, error) {
	t := template.New("initial state")
	indexHtml, err := fs.Open("index.html")
	if err != nil {
		slog.ErrorContext(r.Context(), "Could not find `index.html` template", "error", err)
		return nil, err
	}
	indexStr, err := io.ReadAll(indexHtml)
	if err != nil {
		slog.ErrorContext(r.Context(), "Could not read from `index.html`", "error", err)
		return nil, err
	}
	t, err = t.Parse(string(indexStr))
	if err != nil {
		slog.ErrorContext(r.Context(), "Error parsing `index.html`", "error", err)
		return nil, err
	}
	return t, nil
}

type shareData struct {
	ID           string       `json:"id"`
	Description  string       `json:"description"`
	Downloadable bool         `json:"downloadable"`
	Tracks       []shareTrack `json:"tracks"`
}

type shareTrack struct {
	ID        string    `json:"id,omitempty"`
	Title     string    `json:"title,omitempty"`
	Artist    string    `json:"artist,omitempty"`
	Album     string    `json:"album,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	Duration  float32   `json:"duration,omitempty"`
}

func addShareData(r *http.Request, data map[string]any, shareInfo *model.Share) {
	ctx := r.Context()
	if shareInfo == nil || shareInfo.ID == "" {
		return
	}
	sd := shareData{
		ID:           shareInfo.ID,
		Description:  shareInfo.Description,
		Downloadable: shareInfo.Downloadable,
	}
	sd.Tracks = slice.Map(shareInfo.Tracks, func(mf model.MediaFile) shareTrack {
		return shareTrack{
			ID:        mf.ID,
			Title:     mf.Title,
			Artist:    mf.Artist,
			Album:     mf.Album,
			Duration:  mf.Duration,
			UpdatedAt: mf.UpdatedAt,
		}
	})

	shareInfoJson, err := json.Marshal(sd)
	if err != nil {
		slog.ErrorContext(ctx, "Error converting shareInfo to JSON", "config", shareInfo, "error", err)
	} else {
		log.TraceContext(ctx, "Injecting shareInfo in index.html", "config", string(shareInfoJson))
	}

	if shareInfo.Description != "" {
		data["ShareDescription"] = shareInfo.Description
	} else {
		data["ShareDescription"] = shareInfo.Contents
	}
	data["ShareURL"] = shareInfo.URL
	data["ShareImageURL"] = shareInfo.ImageURL
	data["ShareInfo"] = string(shareInfoJson)
}
