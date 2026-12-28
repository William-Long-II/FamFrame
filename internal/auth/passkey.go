package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"famframe/internal/crypto"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
)

const WebAuthnCookieName = "ff_webauthn_sid"

type PasskeyRecord struct {
	ID         string
	UserID     string
	Name       string
	LastUsedAt *time.Time
	CreatedAt  time.Time
}

type webAuthnUser struct {
	id          []byte
	email       string
	displayName string
	creds       []webauthn.Credential
}

func (u *webAuthnUser) WebAuthnID() []byte                         { return u.id }
func (u *webAuthnUser) WebAuthnName() string                       { return u.email }
func (u *webAuthnUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *webAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

type ceremonyEntry struct {
	data      webauthn.SessionData
	userID    string
	label     string
	expiresAt time.Time
}

type ceremonyStore struct {
	mu    sync.Mutex
	items map[string]ceremonyEntry
}

func newCeremonyStore() *ceremonyStore {
	return &ceremonyStore{items: make(map[string]ceremonyEntry)}
}

func (c *ceremonyStore) put(entry ceremonyEntry) (string, error) {
	tok, err := crypto.RandomToken(16)
	if err != nil {
		return "", err
	}
	entry.expiresAt = time.Now().Add(5 * time.Minute)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, v := range c.items {
		if now.After(v.expiresAt) {
			delete(c.items, k)
		}
	}
	c.items[tok] = entry
	return tok, nil
}

func (c *ceremonyStore) take(tok string) (ceremonyEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.items[tok]
	delete(c.items, tok)
	if !ok || time.Now().After(v.expiresAt) {
		return ceremonyEntry{}, false
	}
	return v, true
}

func (s *Service) newWebAuthn() (*webauthn.WebAuthn, error) {
	u, err := url.Parse(s.baseURL)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("invalid BASE_URL for passkeys")
	}
	return webauthn.New(&webauthn.Config{
		RPDisplayName: "FamFrame",
		RPID:          u.Hostname(),
		RPOrigins:     []string{strings.TrimRight(s.baseURL, "/")},
	})
}

func (s *Service) loadWebAuthnUser(ctx context.Context, userID string) (*webAuthnUser, error) {
	var email, name string
	err := s.db.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1`, userID).Scan(&email, &name)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT credential_json FROM user_passkeys WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var creds []webauthn.Credential
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var cred webauthn.Credential
		if json.Unmarshal(raw, &cred) == nil {
			creds = append(creds, cred)
		}
	}
	return &webAuthnUser{
		id:          []byte(userID),
		email:       email,
		displayName: name,
		creds:       creds,
	}, rows.Err()
}

// BeginPasskeyRegistration creates WebAuthn CreationOptions for a signed-in user to enroll a new Passkey.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, userID, label string) (*protocol.CredentialCreation, string, error) {
	wa, err := s.newWebAuthn()
	if err != nil {
		return nil, "", err
	}
	u, err := s.loadWebAuthnUser(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Passkey"
	}

	residentKey := protocol.ResidentKeyRequirementRequired
	options, session, err := wa.BeginRegistration(
		u,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      residentKey,
			UserVerification: protocol.VerificationPreferred,
		}),
		webauthn.WithExclusions(webauthn.Credentials(u.creds).CredentialDescriptors()),
	)
	if err != nil {
		return nil, "", err
	}

	sid, err := s.ceremonies.put(ceremonyEntry{
		data:   *session,
		userID: userID,
		label:  label,
	})
	if err != nil {
		return nil, "", err
	}
	return options, sid, nil
}

// FinishPasskeyRegistration verifies the browser's attestation and persists the Passkey credential.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, householdID, userID, sid string, r *http.Request) error {
	entry, ok := s.ceremonies.take(sid)
	if !ok || entry.userID != userID {
		return errors.New("passkey registration session expired — please try again")
	}
	wa, err := s.newWebAuthn()
	if err != nil {
		return err
	}
	u, err := s.loadWebAuthnUser(ctx, userID)
	if err != nil {
		return err
	}

	cred, err := wa.FinishRegistration(u, entry.data, r)
	if err != nil {
		return fmt.Errorf("passkey verification failed: %w", err)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return err
	}

	_, err = s.db.Exec(ctx, `
		INSERT INTO user_passkeys (user_id, household_id, name, credential_id, credential_json)
		VALUES ($1, $2, $3, $4, $5)
	`, userID, householdID, entry.label, cred.ID, credJSON)
	return err
}

// BeginPasskeyLogin starts a discoverable (usernameless) WebAuthn Passkey login.
func (s *Service) BeginPasskeyLogin() (*protocol.CredentialAssertion, string, error) {
	wa, err := s.newWebAuthn()
	if err != nil {
		return nil, "", err
	}
	options, session, err := wa.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationPreferred),
	)
	if err != nil {
		return nil, "", err
	}
	sid, err := s.ceremonies.put(ceremonyEntry{data: *session})
	if err != nil {
		return nil, "", err
	}
	return options, sid, nil
}

// FinishPasskeyLogin validates the Passkey assertion, updates sign count, and returns a new FamFrame session token.
func (s *Service) FinishPasskeyLogin(ctx context.Context, sid string, r *http.Request) (string, error) {
	entry, ok := s.ceremonies.take(sid)
	if !ok {
		return "", errors.New("passkey sign-in expired — please try again")
	}
	wa, err := s.newWebAuthn()
	if err != nil {
		return "", err
	}

	var matchedUserID, matchedHouseholdID string
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		var uid, hid string
		err := s.db.QueryRow(ctx, `
			SELECT user_id, household_id FROM user_passkeys WHERE credential_id = $1
		`, rawID).Scan(&uid, &hid)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errors.New("unrecognized passkey")
			}
			return nil, err
		}
		matchedUserID = uid
		matchedHouseholdID = hid
		return s.loadWebAuthnUser(ctx, uid)
	}

	_, cred, err := wa.FinishPasskeyLogin(handler, entry.data, r)
	if err != nil {
		return "", fmt.Errorf("passkey sign-in failed: %w", err)
	}

	if cred != nil {
		if updatedJSON, err := json.Marshal(cred); err == nil {
			_, _ = s.db.Exec(ctx, `
				UPDATE user_passkeys SET credential_json = $1, last_used_at = NOW()
				WHERE credential_id = $2
			`, updatedJSON, cred.ID)
		}
	}

	return s.createSession(ctx, matchedUserID, matchedHouseholdID)
}

func (s *Service) ListUserPasskeys(ctx context.Context, userID string) ([]PasskeyRecord, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, user_id, name, last_used_at, created_at
		FROM user_passkeys
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []PasskeyRecord
	for rows.Next() {
		var rec PasskeyRecord
		if err := rows.Scan(&rec.ID, &rec.UserID, &rec.Name, &rec.LastUsedAt, &rec.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, rec)
	}
	return list, rows.Err()
}

func (s *Service) DeleteUserPasskey(ctx context.Context, userID, passkeyID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM user_passkeys WHERE id = $1 AND user_id = $2`, passkeyID, userID)
	return err
}

func (s *Service) HasAnyPasskeys(ctx context.Context) bool {
	var exists bool
	_ = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_passkeys LIMIT 1)`).Scan(&exists)
	return exists
}

func (s *Service) SetWebAuthnCookie(w http.ResponseWriter, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name:     WebAuthnCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
}
