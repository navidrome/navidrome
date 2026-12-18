package pluginauth

import "context"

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
	AllowsUser(userID string) bool
	// LinksByUsername reports whether the admin lets an unknown subject take over the user with the same username.
	LinksByUsername() bool
	// CreatesUsers reports whether the admin lets an unknown subject get a new user.
	CreatesUsers() bool
}

// PluginLoader finds the loaded plugins with the Auth capability.
type PluginLoader interface {
	PluginNames(capability string) []string
	LoadAuth(name string) (Provider, bool)
}
