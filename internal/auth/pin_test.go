package auth

import (
	"testing"
	"time"
)

func TestSignedPinUnlockCookie(t *testing.T) {
	svc := &Service{encKey: []byte("0123456789abcdef0123456789abcdef")}
	token := svc.signPinUnlockToken("device-1", time.Now().Add(10*time.Minute))

	if !svc.verifyPinUnlockToken(token, "device-1", time.Now()) {
		t.Fatal("expected valid signed PIN token to verify")
	}
	if svc.verifyPinUnlockToken("1", "device-1", time.Now()) {
		t.Fatal("unsigned legacy value '1' must be rejected")
	}
	if svc.verifyPinUnlockToken(token, "device-2", time.Now()) {
		t.Fatal("token bound to device-1 must not verify for device-2")
	}
	if svc.verifyPinUnlockToken(token, "device-1", time.Now().Add(20*time.Minute)) {
		t.Fatal("expired PIN token must be rejected")
	}
	if svc.verifyPinUnlockToken(token+"tamper", "device-1", time.Now()) {
		t.Fatal("tampered PIN token must be rejected")
	}
}
