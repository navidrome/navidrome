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

func TestFetchJSONRefusesRedirects(t *testing.T) {
	resetHostMocks(t)
	host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.NoFollowRedirects })).
		Return(&host.HTTPResponse{StatusCode: 301}, nil)
	_, err := fetchJSON("https://idp.example.com/jwks", &jwks{}, false)
	if err == nil || !strings.Contains(err.Error(), "status 301") {
		t.Fatalf("error = %v, want status 301", err)
	}
}

func TestExchangeCodeRefusesRedirects(t *testing.T) {
	resetHostMocks(t)
	host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.NoFollowRedirects })).
		Return(&host.HTTPResponse{StatusCode: 308}, nil)
	_, err := exchangeCode(discovery{TokenEndpoint: "https://idp.example.com/token"}, idp{}, "code", "https://nd.example.com/callback", "verifier")
	if err == nil || !strings.Contains(err.Error(), "status 308") {
		t.Fatalf("error = %v, want status 308", err)
	}
}
