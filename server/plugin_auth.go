package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"

	"github.com/go-chi/chi/v5"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/pluginauth"
	"github.com/navidrome/navidrome/core/publicurl"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
)

const (
	pluginLoginCookie  = "nd_plugin_login"
	loginHandoffCookie = "nd_login_handoff"
	pluginAuthPath     = "/auth/plugin"
)

func mountPluginAuthRoutes(r chi.Router, logins *pluginauth.Service, rateLimiter func(http.Handler) http.Handler) {
	r.Route("/plugin/{plugin}/{login}", func(r chi.Router) {
		if rateLimiter != nil {
			r.Use(rateLimiter)
		}
		r.Get("/login", pluginLogin(logins))
		r.Get("/callback", pluginLoginCallback(logins))
	})
}

func pluginLoginURL(pluginName, loginID, action string) string {
	return path.Join(pluginAuthPath, url.PathEscape(pluginName), url.PathEscape(loginID), action)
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
		callbackURL := publicurl.AbsoluteURL(ctx, pluginLoginURL(pluginName, loginID, "callback"), nil)
		recordID, redirectURL, err := logins.Begin(ctx, pluginName, loginID, callbackURL)
		if errors.Is(err, pluginauth.ErrUnknownLogin) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Error(ctx, "Could not start plugin login", "plugin", pluginName, "login", loginID, err)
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

		user, err := finishPluginLogin(ctx, logins, r, pluginName, loginID)
		if err != nil {
			log.Warn(ctx, "Plugin login failed", "plugin", pluginName, "login", loginID, err)
			sendLoginHandoff(w, r, logins.NewHandoff("", err))
			return
		}
		log.Info(ctx, "User logged in through plugin", "plugin", pluginName, "login", loginID, "username", user.UserName)
		sendLoginHandoff(w, r, logins.NewHandoff(user.ID, nil))
	}
}

func finishPluginLogin(ctx context.Context, logins *pluginauth.Service, r *http.Request, pluginName, loginID string) (*model.User, error) {
	cookie, err := r.Cookie(pluginLoginCookie)
	if err != nil {
		return nil, pluginauth.ErrInvalidLogin
	}
	query := map[string]string{}
	for k, v := range r.URL.Query() {
		query[k] = v[0]
	}
	return logins.Finish(ctx, cookie.Value, pluginName, loginID, query)
}

func sendLoginHandoff(w http.ResponseWriter, r *http.Request, code string) {
	setLoginCookie(w, r, loginHandoffCookie, code, appPath(), int(pluginauth.HandoffTTL.Seconds()))
	http.Redirect(w, r, appPath()+"/", http.StatusFound)
}

// loginFromHandoff returns the auth payload or the error key a plugin login left for this browser.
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
	if err != nil {
		log.Error(ctx, "Could not load user of plugin login", "userID", h.UserID, err)
		return nil, pluginauth.ErrorKeyFailed
	}
	token, err := auth.CreateToken(user)
	if err != nil {
		log.Error(ctx, "Could not create token for plugin login", "user", user.UserName, err)
		return nil, pluginauth.ErrorKeyFailed
	}
	if err := ds.User().UpdateLastLoginAt(ctx, user.ID); err != nil {
		log.Error(ctx, "Could not update LastLoginAt", "user", user.UserName, err)
	}
	payload := buildAuthPayload(user)
	payload["token"] = token
	return payload, ""
}

func pluginLoginButtons(ctx context.Context, logins *pluginauth.Service) []map[string]string {
	buttons := logins.Buttons(ctx)
	result := make([]map[string]string, len(buttons))
	for i, b := range buttons {
		result[i] = map[string]string{
			"label": b.Label,
			"url":   path.Join(conf.Server().BasePath, pluginLoginURL(b.Plugin, b.Login, "login")),
		}
	}
	return result
}
