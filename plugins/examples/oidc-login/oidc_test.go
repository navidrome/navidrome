package main

import (
	"strings"
	"testing"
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
