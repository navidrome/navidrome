package main

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

const (
	cacheTTLSeconds = 3600
	statusOK        = 200
)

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
	if _, err := fetchJSON(strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", &d, true, httpGetDiscovery); err != nil {
		return d, fmt.Errorf("discovery: %w", err)
	}
	if d.Issuer != issuer {
		return d, fmt.Errorf("discovery issuer %q does not match %q", d.Issuer, issuer)
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSURI == "" {
		return d, errors.New("discovery document is missing endpoints")
	}
	// The client secret and the code must not leave over plain HTTP, unless the admin chose an HTTP issuer.
	if strings.HasPrefix(issuer, "https://") {
		for _, endpoint := range []string{d.AuthorizationEndpoint, d.TokenEndpoint, d.JWKSURI} {
			if !strings.HasPrefix(endpoint, "https://") {
				return d, fmt.Errorf("endpoint %q of an HTTPS issuer is not HTTPS", endpoint)
			}
		}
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
		if _, ok := algKeyType[a]; ok {
			algs = append(algs, a)
		}
	}
	return algs
}

// httpGet never follows a redirect: it could leave HTTPS, where anyone on the network could replace the endpoints or the keys.
func httpGet(url string) (*host.HTTPResponse, error) {
	return host.HTTPSend(host.HTTPRequest{
		Method: "GET", URL: url, Headers: map[string]string{"Accept": "application/json"}, NoFollowRedirects: true,
	})
}

// httpGetDiscovery is httpGet, but follows one redirect when it stays on the same HTTPS server.
func httpGetDiscovery(url string) (*host.HTTPResponse, error) {
	resp, err := httpGet(url)
	if err != nil || !slices.Contains([]int32{301, 302, 303, 307, 308}, resp.StatusCode) {
		return resp, err
	}
	target, err := pathOnlyRedirect(url, resp.Headers["Location"])
	if err != nil {
		return nil, fmt.Errorf("GET %s: status %d: %w", url, resp.StatusCode, err)
	}
	return httpGet(target)
}

// pathOnlyRedirect resolves location against from, and refuses it unless both are HTTPS and only the path differs.
func pathOnlyRedirect(from, location string) (string, error) {
	base, err := url.Parse(from)
	if err != nil {
		return "", err
	}
	target, err := base.Parse(location)
	if err != nil {
		return "", err
	}
	origin := func(u *url.URL) string {
		return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + cmp.Or(u.Port(), "443")
	}
	if location == "" || base.Scheme != "https" || origin(target) != origin(base) ||
		target.User != nil || target.RawQuery != base.RawQuery || target.Fragment != "" {
		return "", fmt.Errorf("redirect to %q refused", location)
	}
	return target.String(), nil
}

// fetchJSON reads url into out with get, through an hour-long cache entry, and reports whether out came from the cache.
func fetchJSON(url string, out any, useCache bool, get func(url string) (*host.HTTPResponse, error)) (fromCache bool, err error) {
	key := "json:" + url
	if useCache {
		if cached, ok, err := host.CacheGetBytes(key); err == nil && ok && json.Unmarshal(cached, out) == nil {
			return true, nil
		}
	}
	resp, err := get(url)
	if err != nil {
		return false, err
	}
	if resp.StatusCode != statusOK {
		return false, fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return false, fmt.Errorf("GET %s: %w", url, err)
	}
	parsed, err := json.Marshal(out)
	if err == nil {
		err = host.CacheSetBytes(key, parsed, cacheTTLSeconds)
	}
	if err != nil {
		pdk.Log(pdk.LogDebug, fmt.Sprintf("caching %s: %v", url, err))
	}
	return false, nil
}

// authURL builds the authorization request: code flow with PKCE S256 and a nonce.
func authURL(d discovery, p idp, redirectURI, state, nonce, verifier string) (string, error) {
	u, err := url.Parse(d.AuthorizationEndpoint)
	if err != nil {
		return "", fmt.Errorf("authorization endpoint: %w", err)
	}
	challenge := sha256.Sum256([]byte(verifier))
	q := u.Query()
	maps.Copy(q, url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {p.Scopes},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	})
	u.RawQuery = q.Encode()
	return u.String(), nil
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
	// A 307 or 308 would send the client secret again, to wherever it points
	resp, err := host.HTTPSend(host.HTTPRequest{
		Method: "POST", URL: d.TokenEndpoint, Headers: headers, Body: []byte(form.Encode()), NoFollowRedirects: true,
	})
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	var tok struct {
		IDToken          string `json:"id_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(resp.Body, &tok)
	if resp.StatusCode != statusOK || tok.IDToken == "" {
		return "", fmt.Errorf("token request: status %d: %s %s", resp.StatusCode, tok.Error, tok.ErrorDescription)
	}
	return tok.IDToken, nil
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
