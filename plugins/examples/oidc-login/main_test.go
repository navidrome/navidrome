package main

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"strings"
	"testing"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/stretchr/testify/mock"
)

func TestVerifyWithJWKS(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const jwksURI = "https://idp.example.com/jwks"
	oldKeys := jwks{Keys: []jwk{rsaJWK(key, "old")}}
	newKeys := jwks{Keys: []jwk{rsaJWK(key, "new")}}
	token := signRSA(t, key, "new", testClaims(nil))
	want := tokenCheck{Issuer: testIssuer, ClientID: testClient, Nonce: testNonce, Algs: []string{"RS256"}, Now: testNow}

	t.Run("unknown kid in cached keys fetches the JWKS once", func(t *testing.T) {
		fetches := mockJWKS(t, jwksURI, mustJSON(t, oldKeys), newKeys)
		if _, err := verifyWithJWKS(jwksURI, token, want); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if n := fetches(); n != 1 {
			t.Fatalf("JWKS fetched %d times, want 1", n)
		}
	})
	t.Run("token without kid signed by a rotated key fetches the JWKS once", func(t *testing.T) {
		oldKey, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		fetches := mockJWKS(t, jwksURI, mustJSON(t, jwks{Keys: []jwk{rsaJWK(oldKey, "old")}}), newKeys)
		if _, err := verifyWithJWKS(jwksURI, signRSA(t, key, "", testClaims(nil)), want); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if n := fetches(); n != 1 {
			t.Fatalf("JWKS fetched %d times, want 1", n)
		}
	})
	t.Run("unknown kid in fetched keys does not fetch again", func(t *testing.T) {
		fetches := mockJWKS(t, jwksURI, nil, oldKeys)
		if _, err := verifyWithJWKS(jwksURI, token, want); !errors.Is(err, errUnknownKey) {
			t.Fatalf("error = %v, want errUnknownKey", err)
		}
		if n := fetches(); n != 1 {
			t.Fatalf("JWKS fetched %d times, want 1", n)
		}
	})
	for name, cached := range map[string][]byte{"first fetch": nil, "fetch after an unknown kid": mustJSON(t, oldKeys)} {
		t.Run(name+" does not follow a redirect", func(t *testing.T) {
			resetHostMocks(t)
			host.CacheMock.On("GetBytes", "json:"+jwksURI).Return(cached, cached != nil, nil)
			host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.NoFollowRedirects })).
				Return(&host.HTTPResponse{StatusCode: 301, Headers: map[string]string{"Location": "/other"}}, nil)
			if _, err := verifyWithJWKS(jwksURI, token, want); err == nil || !strings.Contains(err.Error(), "status 301") {
				t.Fatalf("error = %v, want status 301", err)
			}
			if n := len(host.HTTPMock.Calls); n != 1 {
				t.Fatalf("sent %d requests, want 1", n)
			}
		})
	}
}

// mockJWKS serves cached from the cache (a miss when nil) and served from the network, and counts network fetches.
func mockJWKS(t *testing.T, uri string, cached []byte, served jwks) (fetches func() int) {
	t.Helper()
	resetHostMocks(t)
	host.CacheMock.On("GetBytes", "json:"+uri).Return(cached, cached != nil, nil)
	host.CacheMock.On("SetBytes", "json:"+uri, mock.Anything, int64(cacheTTLSeconds)).Return(nil)
	host.HTTPMock.On("Send", mock.MatchedBy(func(r host.HTTPRequest) bool { return r.URL == uri })).
		Return(&host.HTTPResponse{StatusCode: 200, Body: mustJSON(t, served)}, nil)
	return func() int { return len(host.HTTPMock.Calls) }
}

// resetHostMocks clears the global host mocks when the test ends.
func resetHostMocks(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		host.CacheMock.ExpectedCalls, host.CacheMock.Calls = nil, nil
		host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	})
}
