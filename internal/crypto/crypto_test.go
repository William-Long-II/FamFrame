package crypto

import (
	"bytes"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	plain := []byte("super-secret-oauth-refresh-token")

	c1, err := Encrypt(key, plain)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	c2, err := Encrypt(key, plain)
	if err != nil {
		t.Fatalf("Encrypt second call failed: %v", err)
	}
	if bytes.Equal(c1, c2) {
		t.Fatal("expected random nonces to produce distinct ciphertexts")
	}

	got, err := Decrypt(key, c1)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("got %q, want %q", got, plain)
	}

	// Tampering must fail authentication
	c1[len(c1)-1] ^= 0xFF
	if _, err := Decrypt(key, c1); err == nil {
		t.Fatal("expected tampered ciphertext to fail decryption")
	}
}
