// Test auth plugin for Navidrome plugin system integration tests. It plays a fake identity
// provider: the callback query carries the identity the test wants back.
package main

import (
	"encoding/json"
	"errors"
	"net/url"

	"github.com/navidrome/navidrome/plugins/pdk/go/auth"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

func init() {
	auth.Register(&testAuth{})
}

type testAuth struct{}

func configError() error {
	if msg, ok := pdk.GetConfig("error"); ok && msg != "" {
		return errors.New(msg)
	}
	return nil
}

func (t *testAuth) GetLogins() (auth.GetLoginsResponse, error) {
	if err := configError(); err != nil {
		return auth.GetLoginsResponse{}, err
	}
	raw, ok := pdk.GetConfig("logins")
	if !ok {
		return auth.GetLoginsResponse{Logins: []auth.Login{{ID: "test", Label: "Sign in with Test", CreateUsers: true}}}, nil
	}
	var logins []auth.Login
	err := json.Unmarshal([]byte(raw), &logins)
	return auth.GetLoginsResponse{Logins: logins}, err
}

func (t *testAuth) Start(req auth.AuthStartRequest) (auth.AuthStartResponse, error) {
	if err := configError(); err != nil {
		return auth.AuthStartResponse{}, err
	}
	idp, ok := pdk.GetConfig("idp_url")
	if !ok {
		idp = "https://idp.example.com/authorize"
	}
	q := url.Values{"state": {req.State}, "redirect_uri": {req.CallbackURL}, "login": {req.LoginID}}
	return auth.AuthStartResponse{RedirectURL: idp + "?" + q.Encode(), Keep: "keep:" + req.State}, nil
}

func (t *testAuth) Callback(req auth.AuthCallbackRequest) (auth.AuthCallbackResponse, error) {
	if err := configError(); err != nil {
		return auth.AuthCallbackResponse{}, err
	}
	if msg, ok := pdk.GetConfig("callback_error"); ok {
		return auth.AuthCallbackResponse{}, errors.New(msg)
	}
	if _, ignore := pdk.GetConfig("ignore_keep"); !ignore && req.Keep != "keep:"+req.Query["state"] {
		return auth.AuthCallbackResponse{}, errors.New("keep does not match state")
	}
	return auth.AuthCallbackResponse{
		Subject:  req.Query["sub"],
		Username: req.Query["username"],
		Name:     req.Query["name"],
		Email:    req.Query["email"],
	}, nil
}

func main() {}
