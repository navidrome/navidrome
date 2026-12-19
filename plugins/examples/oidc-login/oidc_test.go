package main

import (
	"strings"
	"testing"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/stretchr/testify/mock"
)

func TestAllowedAlgs(t *testing.T) {
	d := discovery{SigningAlgs: []string{"none", "HS256", "RS256", "ES256", "PS256"}}
	if got := strings.Join(d.allowedAlgs(), ","); got != "RS256,ES256" {
		t.Fatalf("allowedAlgs = %s, want RS256,ES256", got)
	}
	if got := strings.Join(discovery{}.allowedAlgs(), ","); got != "RS256" {
		t.Fatalf("allowedAlgs with no list = %s, want RS256", got)
	}
}

func TestGetDiscoveryEndpointSchemes(t *testing.T) {
	const secure, plain = "https://idp.example.com", "http://idp.example.com"
	tests := []struct {
		name                      string
		issuer, auth, token, jwks string
		wantErr                   bool
	}{
		{name: "all HTTPS", issuer: secure, auth: secure, token: secure, jwks: secure},
		{name: "HTTP issuer", issuer: plain, auth: plain, token: plain, jwks: plain},
		{name: "HTTP authorization endpoint", issuer: secure, auth: plain, token: secure, jwks: secure, wantErr: true},
		{name: "HTTP token endpoint", issuer: secure, auth: secure, token: plain, jwks: secure, wantErr: true},
		{name: "HTTP JWKS", issuer: secure, auth: secure, token: secure, jwks: plain, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetHostMocks(t)
			doc := discovery{Issuer: tt.issuer, AuthorizationEndpoint: tt.auth + "/auth", TokenEndpoint: tt.token + "/token", JWKSURI: tt.jwks + "/jwks"}
			host.CacheMock.On("GetBytes", mock.Anything).Return(mustJSON(t, doc), true, nil)
			if _, err := getDiscovery(tt.issuer); (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}

func TestGetDiscoveryRedirects(t *testing.T) {
	const issuer, wellKnown = "https://idp.example.com", "/.well-known/openid-configuration"
	const moved = "/index.php" + wellKnown
	tests := []struct {
		name     string
		issuer   string
		location string
		// next is where the first redirect's target redirects to, if it does
		next    string
		wantErr bool
	}{
		{name: "other path", issuer: issuer, location: issuer + moved},
		{name: "relative path", issuer: issuer, location: moved},
		{name: "explicit default port", issuer: issuer, location: issuer + ":443" + moved},
		{name: "host in upper case", issuer: issuer, location: "https://IDP.EXAMPLE.COM" + moved},
		{name: "same custom port", issuer: issuer + ":8443", location: issuer + ":8443" + moved},
		{name: "second redirect", issuer: issuer, location: moved, next: "/other", wantErr: true},
		{name: "HTTPS to HTTP", issuer: issuer, location: "http://idp.example.com" + moved, wantErr: true},
		{name: "HTTP issuer", issuer: "http://idp.example.com", location: moved, wantErr: true},
		{name: "HTTP to HTTPS", issuer: "http://idp.example.com", location: issuer + moved, wantErr: true},
		{name: "other host", issuer: issuer, location: "https://evil.example.com" + moved, wantErr: true},
		{name: "other host without scheme", issuer: issuer, location: "//evil.example.com" + moved, wantErr: true},
		{name: "other port", issuer: issuer, location: issuer + ":8443" + moved, wantErr: true},
		{name: "credentials", issuer: issuer, location: "https://user:pass@idp.example.com" + moved, wantErr: true},
		{name: "query", issuer: issuer, location: moved + "?a=b", wantErr: true},
		{name: "fragment", issuer: issuer, location: moved + "#a", wantErr: true},
		{name: "no location", issuer: issuer, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetHostMocks(t)
			doc := discovery{Issuer: tt.issuer, AuthorizationEndpoint: tt.issuer + "/auth", TokenEndpoint: tt.issuer + "/token", JWKSURI: tt.issuer + "/jwks"}
			host.CacheMock.On("GetBytes", mock.Anything).Return(nil, false, nil)
			host.CacheMock.On("SetBytes", mock.Anything, mock.Anything, mock.Anything).Return(nil)
			redirect := func(path, location string) {
				host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.NoFollowRedirects && r.URL == tt.issuer+path })).
					Return(&host.HTTPResponse{StatusCode: 301, Headers: map[string]string{"Location": location}}, nil)
			}
			redirect(wellKnown, tt.location)
			if tt.next != "" {
				redirect(tt.location, tt.next)
			}
			// Any other address serves a valid document, so only a refused redirect fails
			host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.NoFollowRedirects })).
				Return(&host.HTTPResponse{StatusCode: 200, Body: mustJSON(t, doc)}, nil)

			d, err := getDiscovery(tt.issuer)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
			wantRequests := 2
			if tt.wantErr && tt.next == "" {
				wantRequests = 1
			}
			if n := len(host.HTTPMock.Calls); n != wantRequests {
				t.Fatalf("sent %d requests, want %d", n, wantRequests)
			}
			if !tt.wantErr && d.TokenEndpoint != doc.TokenEndpoint {
				t.Fatalf("token endpoint = %q, want %q", d.TokenEndpoint, doc.TokenEndpoint)
			}
		})
	}
}

func TestExchangeCodeRefusesRedirects(t *testing.T) {
	resetHostMocks(t)
	host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.NoFollowRedirects })).
		Return(&host.HTTPResponse{StatusCode: 308, Headers: map[string]string{"Location": "/other"}}, nil)
	_, err := exchangeCode(discovery{TokenEndpoint: "https://idp.example.com/token"}, idp{}, "code", "https://nd.example.com/callback", "verifier")
	if err == nil || !strings.Contains(err.Error(), "status 308") {
		t.Fatalf("error = %v, want status 308", err)
	}
	if n := len(host.HTTPMock.Calls); n != 1 {
		t.Fatalf("sent %d requests, want 1", n)
	}
}
