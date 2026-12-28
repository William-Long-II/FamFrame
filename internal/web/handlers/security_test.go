package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"famframe/internal/config"
)

func TestSecurityHeadersMiddleware(t *testing.T) {
	srv := &Server{Cfg: &config.Config{CookieSecure: true, BaseURL: "https://fam.example.com"}}
	h := srv.securityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/today", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options header")
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("expected HSTS header when CookieSecure=true")
	}
}

func TestCSRFOriginMiddleware(t *testing.T) {
	srv := &Server{Cfg: &config.Config{BaseURL: "https://fam.example.com"}}
	h := srv.csrfOriginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Cross-site POST should be blocked
	req := httptest.NewRequest(http.MethodPost, "/settings/household", nil)
	req.Host = "fam.example.com"
	req.Header.Set("Origin", "https://evil.example.net")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", rec.Code)
	}

	// Same-origin POST should pass
	req2 := httptest.NewRequest(http.MethodPost, "/settings/household", nil)
	req2.Host = "fam.example.com"
	req2.Header.Set("Origin", "https://fam.example.com")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for same-origin POST, got %d", rec2.Code)
	}

	// Public webhook POST should pass even cross-site
	req3 := httptest.NewRequest(http.MethodPost, "/api/bus/webhook/tok123", nil)
	req3.Host = "fam.example.com"
	req3.Header.Set("Origin", "https://macrodroid.app")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 for webhook POST, got %d", rec3.Code)
	}
}

func TestIPRateLimiter(t *testing.T) {
	lim := newIPRateLimiter(3, time.Minute)
	for i := 0; i < 3; i++ {
		if !lim.allow("203.0.113.10") {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if lim.allow("203.0.113.10") {
		t.Fatalf("4th attempt should be rate limited")
	}
	if !lim.allow("203.0.113.11") {
		t.Fatalf("different IP should be allowed")
	}
}

func TestGzipMiddleware(t *testing.T) {
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(strings.Repeat("hello famframe ", 50)))
	}))

	req := httptest.NewRequest(http.MethodGet, "/today", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding")
	}

	// SSE /events must never be gzipped
	reqSSE := httptest.NewRequest(http.MethodGet, "/events", nil)
	reqSSE.Header.Set("Accept-Encoding", "gzip")
	recSSE := httptest.NewRecorder()
	h.ServeHTTP(recSSE, reqSSE)
	if recSSE.Header().Get("Content-Encoding") != "" {
		t.Fatalf("SSE stream must not be gzipped")
	}
}
