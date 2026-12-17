package capabilities

// Auth lets a plugin log users in through an external identity provider (OIDC, OAuth2).
// Navidrome owns the routes, the login state, the user accounts and the session; the plugin
// only talks to the identity provider and says who the user is.
//
// A redirect login needs all three functions. Each call runs in a fresh plugin instance, so
// anything Start needs in Callback goes in AuthStartResponse.Keep.
//
//nd:capability name=auth
type Auth interface {
	// GetLogins returns the login buttons this plugin offers, one per configured identity provider.
	//nd:export name=nd_auth_get_logins
	GetLogins() (GetLoginsResponse, error)

	// Start begins a login. The plugin returns the identity provider URL to send the browser to.
	//nd:export name=nd_auth_start
	Start(AuthStartRequest) (AuthStartResponse, error)

	// Callback finishes a login when the identity provider sends the browser back.
	//nd:export name=nd_auth_callback
	Callback(AuthCallbackRequest) (AuthCallbackResponse, error)
}

// GetLoginsResponse lists the logins offered by the plugin.
type GetLoginsResponse struct {
	Logins []Login `json:"logins"`
}

// Login is one login button.
type Login struct {
	// ID identifies the login in the plugin and in its URLs. It must match [a-z0-9_-]{1,32}.
	ID string `json:"id"`
	// Label is the button text, for example "Sign in with Google".
	Label string `json:"label"`
	// LinkByUsername links an unknown subject to the existing user with the same username.
	LinkByUsername bool `json:"linkByUsername,omitempty"`
	// CreateUsers creates a user for an unknown subject. Navidrome only does it when the
	// plugin is allowed for all users, and never makes that user an admin.
	CreateUsers bool `json:"createUsers,omitempty"`
}

// AuthStartRequest is the request to begin a login.
type AuthStartRequest struct {
	// LoginID is the login the user chose.
	LoginID string `json:"loginId"`
	// CallbackURL is the absolute URL the identity provider must send the browser back to (redirect_uri).
	CallbackURL string `json:"callbackUrl"`
	// State is made by Navidrome. The plugin must send it to the identity provider, which returns it
	// in the callback query.
	State string `json:"state"`
}

// AuthStartResponse tells Navidrome where to send the browser.
type AuthStartResponse struct {
	// RedirectURL is the identity provider URL. Only http and https URLs are accepted.
	RedirectURL string `json:"redirectUrl"`
	// Keep is opaque data (nonce, PKCE verifier) that Navidrome stores and gives back to Callback.
	Keep string `json:"keep,omitempty"`
}

// AuthCallbackRequest is the request to finish a login.
type AuthCallbackRequest struct {
	// LoginID is the login the user chose.
	LoginID string `json:"loginId"`
	// CallbackURL is the same URL sent to Start.
	CallbackURL string `json:"callbackUrl"`
	// Query holds the callback query parameters, the first value of each.
	Query map[string]string `json:"query"`
	// Keep is the value Start returned.
	Keep string `json:"keep,omitempty"`
}

// AuthCallbackResponse says who the user is.
type AuthCallbackResponse struct {
	// Subject is the permanent identifier of the user at the identity provider, at most 255
	// characters. For OIDC, build it from the iss and sub claims.
	Subject string `json:"subject"`
	// Username is used to link existing users and to name new ones.
	Username string `json:"username"`
	// Name is the display name for a new user.
	Name string `json:"name,omitempty"`
	// Email is the email for a new user.
	Email string `json:"email,omitempty"`
}
