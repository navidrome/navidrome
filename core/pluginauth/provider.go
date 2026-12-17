package pluginauth

import "context"

// CapabilityAuth is the plugin capability that offers logins.
const CapabilityAuth = "Auth"

// Login is one login button a plugin offers.
type Login struct {
	ID             string
	Label          string
	LinkByUsername bool
	CreateUsers    bool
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

// Identity is who the plugin says the user is.
type Identity struct {
	Subject  string
	Username string
	Name     string
	Email    string
}

// Provider is a loaded plugin with the Auth capability.
type Provider interface {
	GetLogins(ctx context.Context) ([]Login, error)
	Start(ctx context.Context, req StartRequest) (StartResponse, error)
	Callback(ctx context.Context, req CallbackRequest) (Identity, error)
	// AllowsAllUsers reports whether the admin allowed the plugin for every user, which creating users needs.
	AllowsAllUsers() bool
	AllowsUser(userID string) bool
}

// PluginLoader finds the loaded plugins with the Auth capability.
type PluginLoader interface {
	PluginNames(capability string) []string
	LoadAuth(name string) (Provider, bool)
}
