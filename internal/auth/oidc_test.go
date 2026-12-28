package auth

import (
	"encoding/base64"
	"testing"
)

func TestExtractEmailFromJWT(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"123","email":"Will@Example.com"}`))
	tok := header + "." + payload + ".sig"

	if got := ExtractEmailFromJWT(tok); got != "will@example.com" {
		t.Fatalf("ExtractEmailFromJWT = %q, want %q", got, "will@example.com")
	}
	if got := ExtractEmailFromJWT("not-a-jwt"); got != "" {
		t.Fatalf("expected empty string for invalid jwt, got %q", got)
	}
}
