package main

import (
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

var b64 = base64.RawURLEncoding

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
		{Kty: "RSA", Kid: "rsa1", Use: "sig", N: b64.EncodeToString(rsaKey.N.Bytes()), E: b64.EncodeToString(big.NewInt(int64(rsaKey.E)).Bytes())},
		{Kty: "EC", Kid: "ec1", Crv: "P-256", X: b64.EncodeToString(ecPub[1:33]), Y: b64.EncodeToString(ecPub[33:])},
	}}
	now := time.Unix(1_800_000_000, 0)

	claims := func(change func(map[string]any)) map[string]any {
		c := map[string]any{
			"iss": testIssuer, "aud": testClient, "sub": "user-1", "nonce": testNonce,
			"iat": now.Unix() - 10, "exp": now.Unix() + 300,
		}
		if change != nil {
			change(c)
		}
		return c
	}
	signRSA := func(key *rsa.PrivateKey, kid string, c map[string]any) string {
		input := encodeSegments(t, map[string]any{"alg": "RS256", "kid": kid}, c)
		digest := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return input + "." + b64.EncodeToString(sig)
	}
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
		input := encodeSegments(t, map[string]any{"alg": "HS256", "kid": "rsa1"}, claims(nil))
		mac := hmac.New(sha256.New, []byte(keys.Keys[0].N))
		mac.Write([]byte(input))
		return input + "." + b64.EncodeToString(mac.Sum(nil))
	}
	good := signRSA(rsaKey, "rsa1", claims(nil))
	parts := strings.Split(good, ".")
	ecParts := strings.Split(signEC(claims(nil)), ".")
	tampered := encodeSegment(t, claims(func(c map[string]any) { c["sub"] = "admin" }))

	tests := []struct {
		name    string
		token   string
		algs    []string
		wantErr string
	}{
		{name: "good RS256", token: good},
		{name: "good ES256", token: signEC(claims(nil))},
		{name: "aud list with azp", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) {
			c["aud"] = []string{testClient, "other"}
			c["azp"] = testClient
		}))},
		{name: "bad signature", token: signRSA(otherRSA, "rsa1", claims(nil)), wantErr: "invalid ID token signature"},
		{name: "tampered RS256 claims", token: parts[0] + "." + tampered + "." + parts[2], wantErr: "invalid ID token signature"},
		{name: "tampered ES256 claims", token: ecParts[0] + "." + tampered + "." + ecParts[2], wantErr: "invalid ID token signature"},
		{name: "wrong iss", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { c["iss"] = "https://evil.example.com" })), wantErr: "issuer"},
		{name: "wrong aud", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { c["aud"] = "other" })), wantErr: "audience"},
		{name: "aud list without azp", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { c["aud"] = []string{testClient, "other"} })), wantErr: "authorized party"},
		{name: "expired", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { c["exp"] = now.Unix() - 300 })), wantErr: "expired"},
		{name: "issued in the future", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { c["iat"] = now.Unix() + 300 })), wantErr: "future"},
		{name: "wrong nonce", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { c["nonce"] = "other" })), wantErr: "nonce"},
		{name: "missing nonce", token: signRSA(rsaKey, "rsa1", claims(func(c map[string]any) { delete(c, "nonce") })), wantErr: "nonce"},
		{name: "alg none", token: encodeSegments(t, map[string]any{"alg": "none", "kid": "rsa1"}, claims(nil)) + ".", wantErr: "not allowed"},
		{name: "HS256 confusion", token: hs256(), algs: []string{"RS256", "ES256", "HS256"}, wantErr: "not allowed"},
		{name: "alg not in discovery", token: signEC(claims(nil)), algs: []string{"RS256"}, wantErr: "not allowed"},
		{name: "malformed", token: "abc.def", wantErr: "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			algs := tt.algs
			if algs == nil {
				algs = supportedAlgs
			}
			got, err := verifyIDToken(tt.token, keys, tokenCheck{Issuer: testIssuer, ClientID: testClient, Nonce: testNonce, Algs: algs, Now: now})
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

	t.Run("unknown kid is errUnknownKey", func(t *testing.T) {
		_, err := verifyIDToken(signRSA(rsaKey, "rotated", claims(nil)), keys, tokenCheck{Issuer: testIssuer, ClientID: testClient, Nonce: testNonce, Algs: supportedAlgs, Now: now})
		if !errors.Is(err, errUnknownKey) {
			t.Fatalf("error = %v, want errUnknownKey", err)
		}
	})
}

func TestAllowedAlgs(t *testing.T) {
	d := discovery{SigningAlgs: []string{"none", "HS256", "RS256", "ES256", "PS256"}}
	if got := strings.Join(d.allowedAlgs(), ","); got != "RS256,ES256" {
		t.Fatalf("allowedAlgs = %s, want RS256,ES256", got)
	}
	if got := strings.Join(discovery{}.allowedAlgs(), ","); got != "RS256" {
		t.Fatalf("allowedAlgs with no list = %s, want RS256", got)
	}
}

func encodeSegment(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b64.EncodeToString(b)
}

func encodeSegments(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	return encodeSegment(t, header) + "." + encodeSegment(t, claims)
}
