package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
)

const cacheTTLSeconds = 3600

type discovery struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	SigningAlgs           []string `json:"id_token_signing_alg_values_supported"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
}

func getDiscovery(issuer string) (discovery, error) {
	var d discovery
	if err := fetchJSON(strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", &d, true); err != nil {
		return d, fmt.Errorf("discovery: %w", err)
	}
	if d.Issuer != issuer {
		return d, fmt.Errorf("discovery issuer %q does not match %q", d.Issuer, issuer)
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSURI == "" {
		return d, errors.New("discovery document is missing endpoints")
	}
	return d, nil
}

// allowedAlgs never trusts the discovery list alone: it only keeps algorithms this plugin verifies.
func (d discovery) allowedAlgs() []string {
	if len(d.SigningAlgs) == 0 {
		return []string{"RS256"}
	}
	var algs []string
	for _, a := range d.SigningAlgs {
		if slices.Contains(supportedAlgs, a) {
			algs = append(algs, a)
		}
	}
	return algs
}

func getJWKS(uri string, useCache bool) (jwks, error) {
	var keys jwks
	err := fetchJSON(uri, &keys, useCache)
	return keys, err
}

// fetchJSON GETs url into out, through a KVStore cache entry that expires after an hour.
func fetchJSON(url string, out any, useCache bool) error {
	key := "cache:" + url
	if useCache {
		if body, ok, err := host.KVStoreGet(key); err == nil && ok && json.Unmarshal(body, out) == nil {
			return nil
		}
	}
	resp, err := host.HTTPSend(host.HTTPRequest{Method: "GET", URL: url, Headers: map[string]string{"Accept": "application/json"}})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	_ = host.KVStoreSetWithTTL(key, resp.Body, cacheTTLSeconds)
	return nil
}

// authURL builds the authorization request: code flow with PKCE S256 and a nonce.
func authURL(d discovery, p idp, redirectURI, state, nonce, verifier string) string {
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {p.Scopes},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode()
}

func exchangeCode(d discovery, p idp, code, redirectURI, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json"}
	// client_secret_basic is the default when the provider does not list its methods.
	basic := p.ClientSecret != "" && (len(d.TokenAuthMethods) == 0 || slices.Contains(d.TokenAuthMethods, "client_secret_basic"))
	if basic {
		creds := url.QueryEscape(p.ClientID) + ":" + url.QueryEscape(p.ClientSecret)
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(creds))
	} else {
		form.Set("client_id", p.ClientID)
		if p.ClientSecret != "" {
			form.Set("client_secret", p.ClientSecret)
		}
	}
	resp, err := host.HTTPSend(host.HTTPRequest{Method: "POST", URL: d.TokenEndpoint, Headers: headers, Body: []byte(form.Encode())})
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	var tok struct {
		IDToken          string `json:"id_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(resp.Body, &tok)
	if resp.StatusCode != http.StatusOK || tok.IDToken == "" {
		return "", fmt.Errorf("token request: status %d: %s %s", resp.StatusCode, tok.Error, tok.ErrorDescription)
	}
	return tok.IDToken, nil
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
