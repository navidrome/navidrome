package plugins

import (
	"context"

	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/pluginauth"
	"github.com/navidrome/navidrome/plugins/capabilities"
)

const CapabilityAuth Capability = pluginauth.CapabilityAuth

const (
	FuncAuthGetLogins = "nd_auth_get_logins"
	FuncAuthStart     = "nd_auth_start"
	FuncAuthCallback  = "nd_auth_callback"
)

func init() {
	registerCapability(
		CapabilityAuth,
		FuncAuthGetLogins,
		FuncAuthStart,
		FuncAuthCallback,
	)
}

func newAuthPlugin(p *plugin) pluginauth.Provider {
	return &AuthPlugin{plugin: p}
}

// AuthPlugin adapts a WASM plugin with the Auth capability.
type AuthPlugin struct {
	plugin *plugin
}

func (a *AuthPlugin) GetLogins(ctx context.Context) ([]pluginauth.Login, error) {
	resp, err := callPluginFunction[struct{}, capabilities.GetLoginsResponse](ctx, a.plugin, FuncAuthGetLogins, struct{}{})
	if err != nil {
		return nil, err
	}
	logins := make([]pluginauth.Login, len(resp.Logins))
	for i, l := range resp.Logins {
		logins[i] = pluginauth.Login(l)
	}
	return logins, nil
}

func (a *AuthPlugin) Start(ctx context.Context, req pluginauth.StartRequest) (pluginauth.StartResponse, error) {
	resp, err := callPluginFunction[capabilities.AuthStartRequest, capabilities.AuthStartResponse](
		ctx, a.plugin, FuncAuthStart, capabilities.AuthStartRequest(req))
	return pluginauth.StartResponse(resp), err
}

func (a *AuthPlugin) Callback(ctx context.Context, req pluginauth.CallbackRequest) (auth.ExternalIdentity, error) {
	resp, err := callPluginFunction[capabilities.AuthCallbackRequest, capabilities.AuthCallbackResponse](
		ctx, a.plugin, FuncAuthCallback, capabilities.AuthCallbackRequest(req))
	return auth.ExternalIdentity(resp), err
}

func (a *AuthPlugin) Accounts() auth.AccountPolicy {
	return auth.AccountPolicy{
		AllowsUser:     a.plugin.hasUserAccess,
		LinkByUsername: a.plugin.linkByUsername,
		// Only a plugin allowed for all users can create one, as a new user is not on any list yet
		CreateUsers: a.plugin.createUsers && a.plugin.manifest.HasUsersPermission() && a.plugin.users.allUsers,
	}
}
