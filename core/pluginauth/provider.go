package pluginauth

import (
	"context"

	"github.com/navidrome/navidrome/core/auth"
)

// CapabilityAuth is the plugin capability that offers logins.
const CapabilityAuth = "Auth"

// Login is one login button a plugin offers.
type Login struct {
	ID    string
	Label string
}

type StartRequest struct {
	LoginID     string
	CallbackURL string
	State       string
}

type StartResponse struct {
	RedirectURL string
	Keep        string
}

type CallbackRequest struct {
	LoginID     string
	CallbackURL string
	Query       map[string]string
	Keep        string
}

// Provider is a loaded plugin with the Auth capability.
type Provider interface {
	GetLogins(ctx context.Context) ([]Login, error)
	Start(ctx context.Context, req StartRequest) (StartResponse, error)
	Callback(ctx context.Context, req CallbackRequest) (auth.ExternalIdentity, error)
	Accounts() auth.AccountPolicy
}

// PluginLoader finds the loaded plugins with the Auth capability.
type PluginLoader interface {
	PluginNames(capability string) []string
	LoadAuth(name string) (Provider, bool)
}
