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

func findIdP(id string) (idp, error) {
	idps, err := loadIdPs()
	if err != nil {
		return idp{}, err
	}
	for _, p := range idps {
		if p.ID == id {
			return p, nil
		}
	}
	return idp{}, fmt.Errorf("unknown login %q", id)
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
	p, err := findIdP(req.LoginID)
	if err != nil {
		return auth.AuthStartResponse{}, err
	}
	d, err := getDiscovery(p.Issuer)
	if err != nil {
		return auth.AuthStartResponse{}, err
	}
	k := keep{Verifier: randomString(), Nonce: randomString()}
	kept, err := json.Marshal(k)
	if err != nil {
		return auth.AuthStartResponse{}, err
	}
	return auth.AuthStartResponse{
		RedirectURL: authURL(d, p, req.CallbackURL, req.State, k.Nonce, k.Verifier),
		Keep:        string(kept),
	}, nil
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
	p, err := findIdP(req.LoginID)
	if err != nil {
		return auth.AuthCallbackResponse{}, err
	}
	d, err := getDiscovery(p.Issuer)
	if err != nil {
		return auth.AuthCallbackResponse{}, err
	}
	rawToken, err := exchangeCode(d, p, code, req.CallbackURL, k.Verifier)
	if err != nil {
		return auth.AuthCallbackResponse{}, err
	}
	claims, err := verifyWithJWKS(d, rawToken, tokenCheck{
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

// verifyWithJWKS refetches the JWKS once when no cached key matches, as providers rotate keys.
func verifyWithJWKS(d discovery, rawToken string, want tokenCheck) (map[string]any, error) {
	keys, err := getJWKS(d.JWKSURI, true)
	if err != nil {
		return nil, fmt.Errorf("JWKS: %w", err)
	}
	claims, err := verifyIDToken(rawToken, keys, want)
	if !errors.Is(err, errUnknownKey) {
		return claims, err
	}
	if keys, err = getJWKS(d.JWKSURI, false); err != nil {
		return nil, fmt.Errorf("JWKS: %w", err)
	}
	return verifyIDToken(rawToken, keys, want)
}

func main() {}
