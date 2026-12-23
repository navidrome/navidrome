package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"

	"github.com/go-chi/chi/v5"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/pluginauth"
	"github.com/navidrome/navidrome/core/publicurl"
	"github.com/navidrome/navidrome/model"
)

const (
	pluginLoginCookie  = "nd_plugin_login"
	loginHandoffCookie = "nd_login_handoff"
	pluginAuthPath     = "/auth/plugin"
)

func mountPluginAuthRoutes(r chi.Router, logins *pluginauth.Service) {
	r.Route("/plugin/{plugin}/{login}", func(r chi.Router) {
		r.Get("/login", pluginLogin(logins))
		r.Get("/callback", pluginLoginCallback(logins))
	})
}

// pluginLoginURL is absolute so that a login starts on the host of its callback, where its cookie must be.
func pluginLoginURL(ctx context.Context, pluginName, loginID, action string) string {
	return publicurl.AbsoluteURL(ctx, path.Join(pluginAuthPath, url.PathEscape(pluginName), url.PathEscape(loginID), action), nil)
}

// setLoginCookie scopes a login cookie to the paths that read it. Lax, as the identity provider
// comes back with a top-level GET from another site.
func setLoginCookie(w http.ResponseWriter, r *http.Request, name, value, cookiePath string, maxAge int) {
	scheme, _ := ServerAddress(r)
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure only over HTTPS: Navidrome may run over plain HTTP
		Name:     name,
		Value:    value,
		Path:     cookiePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   scheme == "https",
	})
}

func pluginLoginCookiePath() string {
	return path.Join(conf.Server().BasePath, pluginAuthPath) + "/"
}

func appPath() string {
	return path.Join(conf.Server().BasePath, consts.URLPathUI)
}

func pluginLogin(logins *pluginauth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pluginName, loginID := chi.URLParam(r, "plugin"), chi.URLParam(r, "login")
		callbackURL := pluginLoginURL(ctx, pluginName, loginID, "callback")
		recordID, redirectURL, err := logins.Begin(ctx, pluginName, loginID, callbackURL)
		if errors.Is(err, pluginauth.ErrUnknownLogin) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "Could not start plugin login", "plugin", pluginName, "login", loginID, "error", err)
			sendLoginHandoff(w, r, logins.NewHandoff("", err))
			return
		}
		setLoginCookie(w, r, pluginLoginCookie, recordID, pluginLoginCookiePath(), int(pluginauth.LoginTTL.Seconds()))
		http.Redirect(w, r, redirectURL, http.StatusFound)
	}
}

func pluginLoginCallback(logins *pluginauth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pluginName, loginID := chi.URLParam(r, "plugin"), chi.URLParam(r, "login")
		setLoginCookie(w, r, pluginLoginCookie, "", pluginLoginCookiePath(), -1)

		var user *model.User
		cookie, err := r.Cookie(pluginLoginCookie)
		if err == nil {
			query := map[string]string{}
			for k, v := range r.URL.Query() {
				query[k] = v[0]
			}
			user, err = logins.Finish(ctx, cookie.Value, pluginName, loginID, query)
		}
		if err != nil {
			slog.WarnContext(ctx, "Plugin login failed", "plugin", pluginName, "login", loginID, "error", err)
			sendLoginHandoff(w, r, logins.NewHandoff("", err))
			return
		}
		slog.InfoContext(ctx, "User logged in through plugin", "plugin", pluginName, "login", loginID, "username", user.UserName)
		sendLoginHandoff(w, r, logins.NewHandoff(user.ID, nil))
	}
}

func sendLoginHandoff(w http.ResponseWriter, r *http.Request, code string) {
	setLoginCookie(w, r, loginHandoffCookie, code, appPath(), int(pluginauth.HandoffTTL.Seconds()))
	http.Redirect(w, r, appPath()+"/", http.StatusFound)
}

// loginFromHandoff returns the session or the error key a plugin login left for this browser.
func loginFromHandoff(ds model.DataStore, logins *pluginauth.Service, w http.ResponseWriter, r *http.Request) (map[string]any, string) {
	cookie, err := r.Cookie(loginHandoffCookie)
	if err != nil {
		return nil, ""
	}
	setLoginCookie(w, r, loginHandoffCookie, "", appPath(), -1)
	h, ok := logins.TakeHandoff(cookie.Value)
	if !ok {
		return nil, ""
	}
	if h.Error != "" {
		return nil, h.Error
	}

	ctx := r.Context()
	user, err := ds.User().Get(ctx, h.UserID)
	if err == nil {
		user, err = ds.User().FindByUsernameWithPassword(ctx, user.UserName)
	}
	if err == nil && user.ID != h.UserID {
		err = model.ErrNotFound // the username went to another user between the two reads
	}
	if err != nil {
		slog.ErrorContext(ctx, "Could not load user of plugin login", "userID", h.UserID, "error", err)
		return nil, pluginauth.ErrorKeyFailed
	}
	payload, err := sessionPayload(user)
	if err != nil {
		slog.ErrorContext(ctx, "Could not create token for plugin login", "user", user.UserName, "error", err)
		return nil, pluginauth.ErrorKeyFailed
	}
	if err := ds.User().UpdateLastLoginAt(ctx, user.ID); err != nil {
		slog.ErrorContext(ctx, "Could not update LastLoginAt", "user", user.UserName, "error", err)
	}
	return payload, ""
}

func pluginLoginButtons(ctx context.Context, logins *pluginauth.Service) []map[string]string {
	buttons := logins.Buttons(ctx)
	result := make([]map[string]string, len(buttons))
	for i, b := range buttons {
		result[i] = map[string]string{
			"label": b.Label,
			"url":   pluginLoginURL(ctx, b.Plugin, b.Login, "login"),
		}
	}
	return result
}
