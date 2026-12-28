package netguard

import (
	"net"
	"testing"
)

func TestValidateOutboundURL(t *testing.T) {
	blocked := []string{
		"file:///etc/passwd",
		"ftp://example.com/cal.ics",
		"http://localhost:8080/admin",
		"http://127.0.0.1:5432/",
		"http://[::1]:8080/",
		"http://169.254.169.254/latest/meta-data/",
		"http://0.0.0.0/",
		"javascript:alert(1)",
	}
	for _, raw := range blocked {
		if _, err := ValidateOutboundURL(raw); err == nil {
			t.Errorf("expected %q to be blocked, got nil error", raw)
		}
	}

	allowed := []string{
		"https://calendar.google.com/calendar/ical/example/basic.ics",
		"https://auth.example.com/application/o/famframe",
		"http://192.168.1.50:5232/user/cal.ics",
	}
	for _, raw := range allowed {
		if _, err := ValidateOutboundURL(raw); err != nil {
			t.Errorf("expected %q to be allowed, got error: %v", raw, err)
		}
	}
}

func TestIsBlockedIP(t *testing.T) {
	if !isBlockedIP(net.ParseIP("127.0.0.1")) {
		t.Fatal("127.0.0.1 must be blocked")
	}
	if !isBlockedIP(net.ParseIP("169.254.169.254")) {
		t.Fatal("169.254.169.254 (cloud metadata) must be blocked")
	}
	if !isBlockedIP(net.ParseIP("::1")) {
		t.Fatal("::1 must be blocked")
	}
	if isBlockedIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("8.8.8.8 must be allowed")
	}
	if isBlockedIP(net.ParseIP("192.168.1.10")) {
		t.Fatal("LAN 192.168.1.10 should be allowed for self-hosted services")
	}
}
