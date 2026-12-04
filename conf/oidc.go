package conf

import "fmt"

type oidcOptions struct {
	Enabled              bool
	IssuerURL            string
	ClientID             string
	ClientSecret         string
	Scopes               string
	AutoCreateUsers      bool
	UserClaim            string
	DisablePasswordLogin bool
	ButtonText           string
}

// PasswordLoginDisabled requires OIDC to be enabled, so turning OIDC off can never lock everyone out.
func (o oidcOptions) PasswordLoginDisabled() bool {
	return o.Enabled && o.DisablePasswordLogin
}

func (s *Options) validateOIDC() error {
	if !s.OIDC.Enabled {
		return nil
	}
	// BaseURL is required so the redirect URI never comes from request headers
	required := []struct{ name, value string }{
		{"OIDC.IssuerURL", s.OIDC.IssuerURL},
		{"OIDC.ClientID", s.OIDC.ClientID},
		{"OIDC.ClientSecret", s.OIDC.ClientSecret},
		{"OIDC.UserClaim", s.OIDC.UserClaim},
		{"BaseURL", s.BaseURL},
	}
	for _, o := range required {
		if o.value == "" {
			return fmt.Errorf("%s is required when OIDC.Enabled is true", o.name)
		}
	}
	if err := validateURL("OIDC.IssuerURL", s.OIDC.IssuerURL)(); err != nil {
		return err
	}
	return validateURL("BaseURL", s.BaseURL)()
}
