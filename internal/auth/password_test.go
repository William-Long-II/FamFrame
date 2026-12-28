package auth

import "testing"

func TestArgon2idSecret(t *testing.T) {
	hash, err := HashSecret("family-secret-123")
	if err != nil {
		t.Fatalf("HashSecret failed: %v", err)
	}
	ok, err := VerifySecret("family-secret-123", hash)
	if err != nil || !ok {
		t.Fatalf("expected valid secret to verify, ok=%v err=%v", ok, err)
	}
	ok, err = VerifySecret("wrong-password", hash)
	if err != nil || ok {
		t.Fatalf("expected wrong secret to fail, ok=%v err=%v", ok, err)
	}
}
