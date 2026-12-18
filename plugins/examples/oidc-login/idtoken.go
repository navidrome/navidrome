package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
)

// algKeyType maps each ID token algorithm this plugin can verify to its JWK key type. Both hash with SHA-256.
var algKeyType = map[string]string{"RS256": "RSA", "ES256": "EC"}

const clockSkew = 2 * time.Minute

var errUnknownKey = errors.New("no JWKS key matches the ID token")

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

type jwks struct {
	Keys []jwk `json:"keys"`
}

// tokenCheck is what a valid ID token must match.
type tokenCheck struct {
	Issuer   string
	ClientID string
	Nonce    string
	Algs     []string
	Now      time.Time
}

// verifyIDToken checks the signature and claims of a compact JWS ID token and returns its claims.
func verifyIDToken(raw string, keys jwks, want tokenCheck) (map[string]any, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed ID token")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return nil, fmt.Errorf("ID token header: %w", err)
	}
	// want.Algs is filtered already: checking algKeyType too keeps this function safe on its own.
	if _, ok := algKeyType[header.Alg]; !ok || !slices.Contains(want.Algs, header.Alg) {
		return nil, fmt.Errorf("ID token algorithm %q not allowed", header.Alg)
	}
	key, ok := findKey(keys, header.Kid, header.Alg)
	if !ok {
		return nil, errUnknownKey
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("ID token signature: %w", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := verifySignature(key, digest[:], sig); err != nil {
		if header.Kid == "" {
			err = errors.Join(err, errUnknownKey) // the only key may be an old one
		}
		return nil, err
	}

	var claims map[string]any
	if err := decodeSegment(parts[1], &claims); err != nil {
		return nil, fmt.Errorf("ID token claims: %w", err)
	}
	return claims, checkClaims(claims, want)
}

// findKey returns the signing key named kid. A token may leave kid out when there is only one key for alg.
func findKey(keys jwks, kid, alg string) (jwk, bool) {
	var usable []jwk
	for _, k := range keys.Keys {
		if k.Kty == algKeyType[alg] && (k.Use == "" || k.Use == "sig") && (k.Alg == "" || k.Alg == alg) {
			usable = append(usable, k)
		}
	}
	if kid == "" && len(usable) == 1 {
		return usable[0], true
	}
	if i := slices.IndexFunc(usable, func(k jwk) bool { return k.Kid == kid }); i >= 0 {
		return usable[i], true
	}
	return jwk{}, false
}

func verifySignature(key jwk, digest, sig []byte) error {
	if key.Kty == "RSA" {
		n, errN := base64.RawURLEncoding.DecodeString(key.N)
		e, errE := base64.RawURLEncoding.DecodeString(key.E)
		if errN != nil || errE != nil || len(e) > 4 {
			return errors.New("invalid RSA key")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest, sig); err != nil {
			return errors.New("invalid ID token signature")
		}
		return nil
	}

	x, errX := base64.RawURLEncoding.DecodeString(key.X)
	y, errY := base64.RawURLEncoding.DecodeString(key.Y)
	if key.Crv != "P-256" || errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
		return errors.New("invalid EC key")
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), slices.Concat([]byte{4}, x, y))
	if err != nil {
		return fmt.Errorf("invalid EC key: %w", err)
	}
	if len(sig) != 64 || !ecdsa.Verify(pub, digest, new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return errors.New("invalid ID token signature")
	}
	return nil
}

func checkClaims(claims map[string]any, want tokenCheck) error {
	if iss, _ := claims["iss"].(string); iss != want.Issuer {
		return fmt.Errorf("ID token issuer %q does not match %q", iss, want.Issuer)
	}
	var aud []string
	switch v := claims["aud"].(type) {
	case string:
		aud = []string{v}
	case []any:
		for _, a := range v {
			s, _ := a.(string)
			aud = append(aud, s)
		}
	}
	if !slices.Contains(aud, want.ClientID) {
		return errors.New("ID token audience does not include the client ID")
	}
	azp, hasAzp := claims["azp"].(string)
	if (hasAzp || len(aud) > 1) && azp != want.ClientID {
		return errors.New("ID token authorized party is not the client ID")
	}
	exp, okExp := claims["exp"].(float64)
	iat, okIat := claims["iat"].(float64)
	if !okExp || !okIat {
		return errors.New("ID token has no exp or iat")
	}
	if want.Now.After(time.Unix(int64(exp), 0).Add(clockSkew)) {
		return errors.New("ID token expired")
	}
	if time.Unix(int64(iat), 0).After(want.Now.Add(clockSkew)) {
		return errors.New("ID token issued in the future")
	}
	if nonce, _ := claims["nonce"].(string); want.Nonce == "" || nonce != want.Nonce {
		return errors.New("ID token nonce does not match")
	}
	if sub, _ := claims["sub"].(string); sub == "" {
		return errors.New("ID token has no sub")
	}
	return nil
}

func decodeSegment(seg string, out any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
