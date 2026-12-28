package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"famframe/internal/crypto"
	"famframe/internal/netguard"

	"golang.org/x/oauth2"
)

type OIDCStatus struct {
	Configured  bool
	DisplayName string
	IssuerURL   string
	ClientID    string
	HasSecret   bool
}

type oidcDiscovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
}

func (s *Service) GetOIDCStatus(ctx context.Context, householdID string) OIDCStatus {
	var name, issuer, cid string
	var secEnc []byte
	_ = s.db.QueryRow(ctx, `
		SELECT oidc_display_name, oidc_issuer_url, oidc_client_id, oidc_client_secret_enc
		FROM households WHERE id = $1
	`, householdID).Scan(&name, &issuer, &cid, &secEnc)
	if name == "" {
		name = "SSO"
	}
	return OIDCStatus{
		Configured:  issuer != "" && cid != "" && len(secEnc) > 0,
		DisplayName: name,
		IssuerURL:   issuer,
		ClientID:    cid,
		HasSecret:   len(secEnc) > 0,
	}
}

func (s *Service) SaveOIDCConfig(ctx context.Context, householdID, displayName, issuerURL, clientID, clientSecret string) error {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = "SSO"
	}
	issuerURL = strings.TrimRight(strings.TrimSpace(issuerURL), "/")
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)

	if issuerURL == "" && clientID == "" {
		// Clear OIDC configuration
		_, err := s.db.Exec(ctx, `
			UPDATE households
			SET oidc_display_name = 'SSO', oidc_issuer_url = '', oidc_client_id = '', oidc_client_secret_enc = NULL
			WHERE id = $1
		`, householdID)
		return err
	}
	if issuerURL == "" || clientID == "" {
		return errors.New("OIDC Issuer URL and Client ID are required")
	}
	if _, err := netguard.ValidateOutboundURL(issuerURL); err != nil {
		return fmt.Errorf("invalid OIDC Issuer URL: %w", err)
	}

	if clientSecret == "" {
		var existing []byte
		_ = s.db.QueryRow(ctx, `SELECT oidc_client_secret_enc FROM households WHERE id = $1`, householdID).Scan(&existing)
		if len(existing) == 0 {
			return errors.New("OIDC Client Secret is required")
		}
		_, err := s.db.Exec(ctx, `
			UPDATE households
			SET oidc_display_name = $1, oidc_issuer_url = $2, oidc_client_id = $3
			WHERE id = $4
		`, displayName, issuerURL, clientID, householdID)
		return err
	}

	enc, err := crypto.Encrypt(s.encKey, []byte(clientSecret))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE households
		SET oidc_display_name = $1, oidc_issuer_url = $2, oidc_client_id = $3, oidc_client_secret_enc = $4
		WHERE id = $5
	`, displayName, issuerURL, clientID, enc, householdID)
	return err
}

func (s *Service) fetchOIDCDiscovery(ctx context.Context, issuerURL string) (*oidcDiscovery, error) {
	wellKnown := strings.TrimRight(issuerURL, "/") + "/.well-known/openid-configuration"
	if _, err := netguard.ValidateOutboundURL(wellKnown); err != nil {
		return nil, fmt.Errorf("unsafe OIDC discovery URL: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
	if err != nil {
		return nil, err
	}
	client := netguard.NewSafeHTTPClient(8 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch OIDC discovery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC discovery returned HTTP %d", resp.StatusCode)
	}
	var doc oidcDiscovery
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse OIDC discovery: %w", err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" {
		return nil, errors.New("OIDC discovery document missing endpoints")
	}
	return &doc, nil
}

func (s *Service) oidcOAuthConfig(ctx context.Context, householdID string) (*oauth2.Config, *oidcDiscovery, error) {
	var issuer, cid string
	var secEnc []byte
	err := s.db.QueryRow(ctx, `
		SELECT oidc_issuer_url, oidc_client_id, oidc_client_secret_enc
		FROM households WHERE id = $1
	`, householdID).Scan(&issuer, &cid, &secEnc)
	if err != nil || issuer == "" || cid == "" || len(secEnc) == 0 {
		return nil, nil, errors.New("OIDC SSO is not configured")
	}
	secBytes, err := crypto.Decrypt(s.encKey, secEnc)
	if err != nil {
		return nil, nil, fmt.Errorf("decrypt OIDC secret: %w", err)
	}
	doc, err := s.fetchOIDCDiscovery(ctx, issuer)
	if err != nil {
		return nil, nil, err
	}
	return &oauth2.Config{
		ClientID:     cid,
		ClientSecret: string(secBytes),
		RedirectURL:  s.baseURL + "/auth/oidc/callback",
		Scopes:       []string{"openid", "email", "profile"},
		Endpoint: oauth2.Endpoint{
			AuthURL:  doc.AuthorizationEndpoint,
			TokenURL: doc.TokenEndpoint,
		},
	}, doc, nil
}

func (s *Service) OIDCAuthURL(ctx context.Context, householdID, state string) (string, error) {
	cfg, _, err := s.oidcOAuthConfig(ctx, householdID)
	if err != nil {
		return "", err
	}
	return cfg.AuthCodeURL(state), nil
}

// ExchangeOIDCCode exchanges an OIDC authorization code and extracts the authenticated user's email.
func (s *Service) ExchangeOIDCCode(ctx context.Context, householdID, code string) (string, error) {
	cfg, doc, err := s.oidcOAuthConfig(ctx, householdID)
	if err != nil {
		return "", err
	}
	tok, err := cfg.Exchange(ctx, code)
	if err != nil {
		return "", fmt.Errorf("OIDC token exchange: %w", err)
	}

	// 1. Try UserInfo endpoint (most reliable across Authentik, Authelia, Pocket ID, Keycloak)
	if doc.UserinfoEndpoint != "" {
		client := cfg.Client(ctx, tok)
		if resp, err := client.Get(doc.UserinfoEndpoint); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var claims struct {
					Email string `json:"email"`
				}
				if json.NewDecoder(resp.Body).Decode(&claims) == nil && strings.TrimSpace(claims.Email) != "" {
					return strings.ToLower(strings.TrimSpace(claims.Email)), nil
				}
			}
		}
	}

	// 2. Fallback: extract email from id_token JWT payload returned directly over TLS from token endpoint
	if rawID, ok := tok.Extra("id_token").(string); ok && rawID != "" {
		if email := ExtractEmailFromJWT(rawID); email != "" {
			return email, nil
		}
	}

	return "", errors.New("OIDC provider did not return an email address (ensure 'email' scope is granted)")
}

// ExtractEmailFromJWT decodes the payload segment of a JWT received from a trusted TLS token endpoint and returns the email claim.
func ExtractEmailFromJWT(jwt string) string {
	parts := strings.Split(jwt, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(claims.Email))
}
