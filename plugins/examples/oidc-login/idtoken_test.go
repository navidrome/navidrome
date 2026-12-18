package main

import (
	"cmp"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

const (
	testIssuer = "https://idp.example.com"
	testClient = "navidrome"
	testNonce  = "nonce-123"
)

var (
	b64     = base64.RawURLEncoding
	testNow = time.Unix(1_800_000_000, 0)
)

func TestVerifyIDToken(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherRSA, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecPub, err := ecKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	keys := jwks{Keys: []jwk{
		rsaJWK(rsaKey, "rsa1"),
		{Kty: "EC", Kid: "ec1", Crv: "P-256", X: b64.EncodeToString(ecPub[1:33]), Y: b64.EncodeToString(ecPub[33:])},
	}}
	now := testNow
	signEC := func(c map[string]any) string {
		input := encodeSegments(t, map[string]any{"alg": "ES256", "kid": "ec1"}, c)
		digest := sha256.Sum256([]byte(input))
		r, s, err := ecdsa.Sign(rand.Reader, ecKey, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return input + "." + b64.EncodeToString(sig)
	}
	// hs256 signs with the RSA public key as the HMAC secret: the classic algorithm confusion attack.
	hs256 := func() string {
		input := encodeSegments(t, map[string]any{"alg": "HS256", "kid": "rsa1"}, testClaims(nil))
		mac := hmac.New(sha256.New, []byte(keys.Keys[0].N))
		mac.Write([]byte(input))
		return input + "." + b64.EncodeToString(mac.Sum(nil))
	}
	good := signRSA(t, rsaKey, "rsa1", testClaims(nil))
	goodEC := signEC(testClaims(nil))
	parts := strings.Split(good, ".")
	ecParts := strings.Split(goodEC, ".")
	tampered := encodeSegment(t, testClaims(func(c map[string]any) { c["sub"] = "admin" }))
	want := tokenCheck{Issuer: testIssuer, ClientID: testClient, Nonce: testNonce, Algs: []string{"RS256", "ES256"}, Now: now}

	// Rows with no token sign the default claims, after change, with rsa1.
	tests := []struct {
		name    string
		token   string
		change  func(map[string]any)
		algs    []string
		wantErr string
	}{
		{name: "good RS256", token: good},
		{name: "good ES256", token: goodEC},
		{name: "no kid, one RSA key", token: signRSA(t, rsaKey, "", testClaims(nil))},
		{name: "aud list with azp", change: func(c map[string]any) {
			c["aud"] = []string{testClient, "other"}
			c["azp"] = testClient
		}},
		{name: "bad signature", token: signRSA(t, otherRSA, "rsa1", testClaims(nil)), wantErr: "invalid ID token signature"},
		{name: "tampered RS256 claims", token: parts[0] + "." + tampered + "." + parts[2], wantErr: "invalid ID token signature"},
		{name: "tampered ES256 claims", token: ecParts[0] + "." + tampered + "." + ecParts[2], wantErr: "invalid ID token signature"},
		{name: "wrong iss", change: func(c map[string]any) { c["iss"] = "https://evil.example.com" }, wantErr: "issuer"},
		{name: "wrong aud", change: func(c map[string]any) { c["aud"] = "other" }, wantErr: "audience"},
		{name: "aud list without azp", change: func(c map[string]any) { c["aud"] = []string{testClient, "other"} }, wantErr: "authorized party"},
		{name: "expired", change: func(c map[string]any) { c["exp"] = now.Unix() - 300 }, wantErr: "expired"},
		{name: "issued in the future", change: func(c map[string]any) { c["iat"] = now.Unix() + 300 }, wantErr: "future"},
		{name: "wrong nonce", change: func(c map[string]any) { c["nonce"] = "other" }, wantErr: "nonce"},
		{name: "missing nonce", change: func(c map[string]any) { delete(c, "nonce") }, wantErr: "nonce"},
		{name: "alg none", token: encodeSegments(t, map[string]any{"alg": "none", "kid": "rsa1"}, testClaims(nil)) + ".", wantErr: "not allowed"},
		{name: "HS256 confusion", token: hs256(), algs: []string{"RS256", "ES256", "HS256"}, wantErr: "not allowed"},
		{name: "alg not in discovery", token: goodEC, algs: []string{"RS256"}, wantErr: "not allowed"},
		{name: "malformed", token: "abc.def", wantErr: "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := cmp.Or(tt.token, signRSA(t, rsaKey, "rsa1", testClaims(tt.change)))
			check := want
			if tt.algs != nil {
				check.Algs = tt.algs
			}
			got, err := verifyIDToken(token, keys, check)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got["sub"] != "user-1" {
					t.Fatalf("sub = %v, want user-1", got["sub"])
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}

	t.Run("no kid and two RSA keys is errUnknownKey", func(t *testing.T) {
		two := jwks{Keys: []jwk{rsaJWK(rsaKey, "rsa1"), rsaJWK(otherRSA, "rsa2")}}
		_, err := verifyIDToken(signRSA(t, rsaKey, "", testClaims(nil)), two, want)
		if !errors.Is(err, errUnknownKey) {
			t.Fatalf("error = %v, want errUnknownKey", err)
		}
	})

	t.Run("unknown kid is errUnknownKey", func(t *testing.T) {
		_, err := verifyIDToken(signRSA(t, rsaKey, "rotated", testClaims(nil)), keys, want)
		if !errors.Is(err, errUnknownKey) {
			t.Fatalf("error = %v, want errUnknownKey", err)
		}
	})
}

// testClaims returns the claims of a good token, after change.
func testClaims(change func(map[string]any)) map[string]any {
	c := map[string]any{
		"iss": testIssuer, "aud": testClient, "sub": "user-1", "nonce": testNonce,
		"iat": testNow.Unix() - 10, "exp": testNow.Unix() + 300,
	}
	if change != nil {
		change(c)
	}
	return c
}

func signRSA(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	input := encodeSegments(t, map[string]any{"alg": "RS256", "kid": kid}, claims)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64.EncodeToString(sig)
}

func rsaJWK(key *rsa.PrivateKey, kid string) jwk {
	return jwk{Kty: "RSA", Kid: kid, Use: "sig", N: b64.EncodeToString(key.N.Bytes()), E: b64.EncodeToString(big.NewInt(int64(key.E)).Bytes())}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func encodeSegment(t *testing.T, v any) string {
	t.Helper()
	return b64.EncodeToString(mustJSON(t, v))
}

func encodeSegments(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	return encodeSegment(t, header) + "." + encodeSegment(t, claims)
}
