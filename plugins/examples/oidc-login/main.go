// OIDC login plugin for Navidrome: adds a "Sign in with X" button for each configured OpenID Connect provider.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/auth"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

func init() {
	auth.Register(&oidcLogin{})
}

type oidcLogin struct{}

// idp is one entry of the "idps" config array.
type idp struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Issuer         string `json:"issuer"`
	ClientID       string `json:"clientId"`
	ClientSecret   string `json:"clientSecret"`
	Scopes         string `json:"scopes"`
	UsernameClaim  string `json:"usernameClaim"`
	LinkByUsername bool   `json:"linkByUsername"`
	CreateUsers    bool   `json:"createUsers"`
}

// keep carries the per-login secrets from Start to Callback, through Navidrome.
type keep struct {
	Verifier string `json:"verifier"`
	Nonce    string `json:"nonce"`
}

func loadIdPs() ([]idp, error) {
	raw, ok := pdk.GetConfig("idps")
	if !ok || raw == "" {
		return nil, nil
	}
	var idps []idp
	if err := json.Unmarshal([]byte(raw), &idps); err != nil {
		return nil, fmt.Errorf("invalid idps config: %w", err)
	}
	for i := range idps {
		idps[i].Scopes = cmp.Or(idps[i].Scopes, "openid profile email")
		idps[i].UsernameClaim = cmp.Or(idps[i].UsernameClaim, "preferred_username")
	}
	return idps, nil
}

// loadIdP returns the provider configured for loginID, with its discovery document.
func loadIdP(loginID string) (idp, discovery, error) {
	idps, err := loadIdPs()
	if err != nil {
		return idp{}, discovery{}, err
	}
	for _, p := range idps {
		if p.ID == loginID {
			d, err := getDiscovery(p.Issuer)
			return p, d, err
		}
	}
	return idp{}, discovery{}, fmt.Errorf("unknown login %q", loginID)
}

func (o *oidcLogin) GetLogins() (auth.GetLoginsResponse, error) {
	idps, err := loadIdPs()
	if err != nil {
		return auth.GetLoginsResponse{}, err
	}
	logins := make([]auth.Login, len(idps))
	for i, p := range idps {
		logins[i] = auth.Login{ID: p.ID, Label: p.Label, LinkByUsername: p.LinkByUsername, CreateUsers: p.CreateUsers}
	}
	return auth.GetLoginsResponse{Logins: logins}, nil
}

func (o *oidcLogin) Start(req auth.AuthStartRequest) (auth.AuthStartResponse, error) {
	p, d, err := loadIdP(req.LoginID)
	if err != nil {
		return auth.AuthStartResponse{}, err
	}
	k := keep{Verifier: randomString(), Nonce: randomString()}
	redirectURL, err := authURL(d, p, req.CallbackURL, req.State, k.Nonce, k.Verifier)
	if err != nil {
		return auth.AuthStartResponse{}, err
	}
	kept, err := json.Marshal(k)
	if err != nil {
		return auth.AuthStartResponse{}, err
	}
	return auth.AuthStartResponse{RedirectURL: redirectURL, Keep: string(kept)}, nil
}

func (o *oidcLogin) Callback(req auth.AuthCallbackRequest) (auth.AuthCallbackResponse, error) {
	if e := req.Query["error"]; e != "" {
		return auth.AuthCallbackResponse{}, fmt.Errorf("identity provider error: %s %s", e, req.Query["error_description"])
	}
	code := req.Query["code"]
	if code == "" {
		return auth.AuthCallbackResponse{}, errors.New("callback has no code")
	}
	var k keep
	if err := json.Unmarshal([]byte(req.Keep), &k); err != nil || k.Verifier == "" || k.Nonce == "" {
		return auth.AuthCallbackResponse{}, errors.New("invalid login state")
	}
	p, d, err := loadIdP(req.LoginID)
	if err != nil {
		return auth.AuthCallbackResponse{}, err
	}
	rawToken, err := exchangeCode(d, p, code, req.CallbackURL, k.Verifier)
	if err != nil {
		return auth.AuthCallbackResponse{}, err
	}
	claims, err := verifyWithJWKS(d.JWKSURI, rawToken, tokenCheck{
		Issuer: p.Issuer, ClientID: p.ClientID, Nonce: k.Nonce, Algs: d.allowedAlgs(), Now: time.Now(),
	})
	if err != nil {
		return auth.AuthCallbackResponse{}, err
	}

	username, _ := claims[p.UsernameClaim].(string)
	if username == "" {
		return auth.AuthCallbackResponse{}, fmt.Errorf("ID token has no %q claim", p.UsernameClaim)
	}
	sub, _ := claims["sub"].(string)
	name, _ := claims["name"].(string)
	email, _ := claims["email"].(string)
	return auth.AuthCallbackResponse{Subject: p.Issuer + "|" + sub, Username: username, Name: name, Email: email}, nil
}

// verifyWithJWKS fetches the JWKS again once when cached keys don't match, as providers rotate keys.
func verifyWithJWKS(jwksURI, rawToken string, want tokenCheck) (map[string]any, error) {
	var keys jwks
	fromCache, err := fetchJSON(jwksURI, &keys, true)
	if err != nil {
		return nil, fmt.Errorf("JWKS: %w", err)
	}
	claims, err := verifyIDToken(rawToken, keys, want)
	if !fromCache || !errors.Is(err, errUnknownKey) {
		return claims, err
	}
	var fresh jwks
	if _, err := fetchJSON(jwksURI, &fresh, false); err != nil {
		return nil, fmt.Errorf("JWKS: %w", err)
	}
	return verifyIDToken(rawToken, fresh, want)
}

func main() {}
