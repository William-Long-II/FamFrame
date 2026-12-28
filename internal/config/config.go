package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

type Config struct {
	Port                  string
	BaseURL               string
	DatabaseURL           string
	EncryptionKey         []byte
	EphemeralKey          bool
	CookieSecure          bool
	PhotosDir             string
	PhotosWatchDir        string
	GoogleClientID        string
	GoogleClientSecret    string
	MicrosoftClientID     string
	MicrosoftClientSecret string
	MicrosoftTenantID     string
}

func Load() (*Config, error) {
	cfg := &Config{
		Port:                  envOr("PORT", "8080"),
		BaseURL:               strings.TrimRight(envOr("BASE_URL", "http://localhost:8080"), "/"),
		DatabaseURL:           os.Getenv("DATABASE_URL"),
		CookieSecure:          strings.EqualFold(os.Getenv("COOKIE_SECURE"), "true"),
		PhotosDir:             envOr("PHOTOS_DIR", "./data/photos"),
		PhotosWatchDir:        envOr("PHOTOS_WATCH_DIR", "/data/watch"),
		GoogleClientID:        strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		GoogleClientSecret:    strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET")),
		MicrosoftClientID:     strings.TrimSpace(os.Getenv("MICROSOFT_CLIENT_ID")),
		MicrosoftClientSecret: strings.TrimSpace(os.Getenv("MICROSOFT_CLIENT_SECRET")),
		MicrosoftTenantID:     envOr("MICROSOFT_TENANT_ID", "common"),
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	keyHex := strings.TrimSpace(os.Getenv("APP_ENCRYPTION_KEY"))
	if keyHex == "" {
		// Generate ephemeral key for dev only if not set
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate ephemeral key: %w", err)
		}
		cfg.EncryptionKey = buf
		cfg.EphemeralKey = true
	} else {
		key, err := hex.DecodeString(keyHex)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("APP_ENCRYPTION_KEY must be a 64-character hex string (32 bytes)")
		}
		cfg.EncryptionKey = key
	}

	return cfg, nil
}

func (c *Config) GoogleOAuthConfigured() bool {
	return c.GoogleClientID != "" && c.GoogleClientSecret != ""
}

func (c *Config) MicrosoftOAuthConfigured() bool {
	return c.MicrosoftClientID != "" && c.MicrosoftClientSecret != ""
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
