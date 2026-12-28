package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"famframe/internal/crypto"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	SessionCookieName = "ff_session"
	KioskCookieName   = "ff_kiosk"
	PinCookieName     = "ff_pin_ok"
)

type ctxKey struct{}

type Principal struct {
	HouseholdID   string
	HouseholdName string
	Timezone      string
	UserID        string
	UserName      string
	UserEmail     string
	Role          string // "parent", "member", "kiosk"
	IsKiosk       bool
	KioskDeviceID string
	KioskName     string
	HasParentPIN  bool
	PinUnlocked   bool
}

func (p *Principal) CanAdmin() bool {
	if !p.IsKiosk && p.Role == "parent" {
		return true
	}
	if p.IsKiosk && (!p.HasParentPIN || p.PinUnlocked) {
		return true
	}
	return false
}

// CanAccessSettings reports whether the Settings tab should be shown in navigation.
// Wall kiosks keep Settings visible so parents can unlock it with the Parent PIN.
func (p *Principal) CanAccessSettings() bool {
	return p.Role == "parent" || p.IsKiosk
}

func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

type Household struct {
	ID                     string
	Name                   string
	Timezone               string
	WeatherCity            string
	WeatherLat             float64
	WeatherLon             float64
	TempUnit               string
	ScreensaverMinutes     int
	ScreensaverIntervalSec int
	SleepEnabled           bool
	SleepStart             string
	SleepEnd               string
	HasParentPIN           bool
	AccentColor            string
	Clock24h               bool
	RewardUnit             string
	RewardIcon             string
	DefaultView            string
	ScreensaverFit         string // "blur_fit", "cover", "contain"
	ScreensaverOrder       string // "random", "newest", "oldest"
	WeekStartDay           int    // 0 = Sunday, 1 = Monday
	OnboardingCompleted    bool
}

type KioskDevice struct {
	ID         string
	Name       string
	LastSeenAt time.Time
	CreatedAt  time.Time
}

type PairingCode struct {
	Code       string
	DeviceName string
	ExpiresAt  time.Time
}

type UserAccount struct {
	ID        string
	Name      string
	Email     string
	Role      string
	CreatedAt time.Time
}

type Service struct {
	db           *pgxpool.Pool
	cookieSecure bool
	baseURL      string
	encKey       []byte
	ceremonies   *ceremonyStore
}

func NewService(db *pgxpool.Pool, cookieSecure bool, baseURL string, encKey []byte) *Service {
	return &Service{
		db:           db,
		cookieSecure: cookieSecure,
		baseURL:      strings.TrimRight(baseURL, "/"),
		encKey:       encKey,
		ceremonies:   newCeremonyStore(),
	}
}

func (s *Service) GetPrimaryHouseholdID(ctx context.Context) (string, error) {
	var id string
	err := s.db.QueryRow(ctx, `SELECT id FROM households ORDER BY created_at ASC LIMIT 1`).Scan(&id)
	return id, err
}

// LoginByEmail authenticates an existing invited household member by verified SSO email (never auto-creates stranger accounts).
func (s *Service) LoginByEmail(ctx context.Context, email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", errors.New("provider did not supply an email address")
	}
	var userID, householdID string
	err := s.db.QueryRow(ctx, `
		SELECT id, household_id FROM users WHERE LOWER(email) = $1 LIMIT 1
	`, email).Scan(&userID, &householdID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("no FamFrame account found for %s — ask a parent to add your email under Settings → Family Login Accounts", email)
		}
		return "", err
	}
	return s.createSession(ctx, userID, householdID)
}

func (s *Service) HasAnyHousehold(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM households LIMIT 1)`).Scan(&exists)
	return exists, err
}

func (s *Service) SetupHousehold(ctx context.Context, householdName, timezone, parentName, email, password, pin string) (string, string, error) {
	householdName = strings.TrimSpace(householdName)
	parentName = strings.TrimSpace(parentName)
	email = strings.ToLower(strings.TrimSpace(email))
	if timezone == "" {
		timezone = "America/New_York"
	}
	if householdName == "" || parentName == "" || email == "" || len(password) < 6 {
		return "", "", errors.New("please fill in household name, your name, email, and a password (6+ chars)")
	}

	pwHash, err := HashSecret(password)
	if err != nil {
		return "", "", err
	}
	var pinHash string
	if strings.TrimSpace(pin) != "" {
		pinHash, err = HashSecret(strings.TrimSpace(pin))
		if err != nil {
			return "", "", err
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	var householdID string
	err = tx.QueryRow(ctx, `
		INSERT INTO households (name, timezone, parent_pin_hash, onboarding_completed)
		VALUES ($1, $2, $3, false)
		RETURNING id
	`, householdName, timezone, pinHash).Scan(&householdID)
	if err != nil {
		return "", "", fmt.Errorf("create household: %w", err)
	}

	var userID string
	err = tx.QueryRow(ctx, `
		INSERT INTO users (household_id, email, name, password_hash, role)
		VALUES ($1, $2, $3, $4, 'parent')
		RETURNING id
	`, householdID, email, parentName, pwHash).Scan(&userID)
	if err != nil {
		return "", "", fmt.Errorf("create user: %w", err)
	}

	// Create initial family member profile for the parent
	_, err = tx.Exec(ctx, `
		INSERT INTO family_members (household_id, user_id, name, color, avatar_emoji, role, sort_order)
		VALUES ($1, $2, $3, '#E07A5F', '🌟', 'parent', 0)
	`, householdID, userID, parentName)
	if err != nil {
		return "", "", fmt.Errorf("create initial family member: %w", err)
	}

	// Create default shared lists (Grocery, To-Do, Packing)
	defaultLists := []struct {
		name, kind, icon, color string
		order                   int
	}{
		{"Grocery List", "grocery", "🛒", "#3D8B6E", 0},
		{"Family To-Do", "todo", "✅", "#3B82F6", 1},
		{"Packing List", "packing", "🧳", "#F59E0B", 2},
	}
	for _, l := range defaultLists {
		if _, err := tx.Exec(ctx, `
			INSERT INTO lists (household_id, name, kind, icon, color, sort_order)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, householdID, l.name, l.kind, l.icon, l.color, l.order); err != nil {
			return "", "", fmt.Errorf("seed default list: %w", err)
		}
	}

	// Create default photo album
	if _, err := tx.Exec(ctx, `
		INSERT INTO photo_albums (household_id, name, in_screensaver)
		VALUES ($1, 'Family Favorites', true)
	`, householdID); err != nil {
		return "", "", fmt.Errorf("seed default album: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}

	token, err := s.createSession(ctx, userID, householdID)
	if err != nil {
		return "", "", err
	}
	return householdID, token, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var userID, householdID, pwHash string
	err := s.db.QueryRow(ctx, `
		SELECT id, household_id, password_hash FROM users WHERE email = $1
	`, email).Scan(&userID, &householdID, &pwHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errors.New("invalid email or password")
		}
		return "", err
	}

	ok, err := VerifySecret(password, pwHash)
	if err != nil || !ok {
		return "", errors.New("invalid email or password")
	}
	return s.createSession(ctx, userID, householdID)
}

func (s *Service) createSession(ctx context.Context, userID, householdID string) (string, error) {
	raw, err := crypto.RandomToken(32)
	if err != nil {
		return "", err
	}
	hash := crypto.SHA256Hex(raw)
	expires := time.Now().Add(30 * 24 * time.Hour)
	_, err = s.db.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, household_id, expires_at)
		VALUES ($1, $2, $3, $4)
	`, hash, userID, householdID, expires)
	if err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Service) Logout(ctx context.Context, rawToken string) {
	if rawToken == "" {
		return
	}
	_, _ = s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, crypto.SHA256Hex(rawToken))
}

func (s *Service) CreatePairingCode(ctx context.Context, householdID, deviceName string) (*PairingCode, error) {
	deviceName = strings.TrimSpace(deviceName)
	if deviceName == "" {
		deviceName = "Wall Frame"
	}
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return nil, err
	}
	code := fmt.Sprintf("%06d", n.Int64()+100000)
	expires := time.Now().Add(15 * time.Minute)
	_, err = s.db.Exec(ctx, `
		INSERT INTO kiosk_pairing_codes (household_id, code, device_name, expires_at)
		VALUES ($1, $2, $3, $4)
	`, householdID, code, deviceName, expires)
	if err != nil {
		return nil, err
	}
	return &PairingCode{Code: code, DeviceName: deviceName, ExpiresAt: expires}, nil
}

func (s *Service) GetActivePairingCode(ctx context.Context, householdID, code string) (*PairingCode, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, nil
	}
	var pc PairingCode
	err := s.db.QueryRow(ctx, `
		SELECT code, device_name, expires_at
		FROM kiosk_pairing_codes
		WHERE household_id = $1 AND code = $2 AND used_at IS NULL AND expires_at > NOW()
	`, householdID, code).Scan(&pc.Code, &pc.DeviceName, &pc.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return &pc, nil
}

func (s *Service) RedeemPairingCode(ctx context.Context, code string) (string, error) {
	code = strings.TrimSpace(code)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	var id, householdID, deviceName string
	err = tx.QueryRow(ctx, `
		SELECT id, household_id, device_name
		FROM kiosk_pairing_codes
		WHERE code = $1 AND used_at IS NULL AND expires_at > NOW()
		FOR UPDATE
	`, code).Scan(&id, &householdID, &deviceName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errors.New("invalid or expired pairing code")
		}
		return "", err
	}

	raw, err := crypto.RandomToken(32)
	if err != nil {
		return "", err
	}
	hash := crypto.SHA256Hex(raw)

	if _, err := tx.Exec(ctx, `
		INSERT INTO kiosk_devices (household_id, name, token_hash)
		VALUES ($1, $2, $3)
	`, householdID, deviceName, hash); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE kiosk_pairing_codes SET used_at = NOW() WHERE id = $1`, id); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Service) ListKioskDevices(ctx context.Context, householdID string) ([]KioskDevice, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, last_seen_at, created_at
		FROM kiosk_devices
		WHERE household_id = $1 AND revoked_at IS NULL
		ORDER BY created_at DESC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []KioskDevice
	for rows.Next() {
		var d KioskDevice
		if err := rows.Scan(&d.ID, &d.Name, &d.LastSeenAt, &d.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (s *Service) RevokeKioskDevice(ctx context.Context, householdID, deviceID string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE kiosk_devices SET revoked_at = NOW()
		WHERE id = $1 AND household_id = $2
	`, deviceID, householdID)
	return err
}

func (s *Service) VerifyParentPIN(ctx context.Context, householdID, pin string) (bool, error) {
	var pinHash string
	err := s.db.QueryRow(ctx, `SELECT parent_pin_hash FROM households WHERE id = $1`, householdID).Scan(&pinHash)
	if err != nil {
		return false, err
	}
	if pinHash == "" {
		return true, nil
	}
	return VerifySecret(strings.TrimSpace(pin), pinHash)
}

func (s *Service) UpdateParentPIN(ctx context.Context, householdID, newPIN string) error {
	newPIN = strings.TrimSpace(newPIN)
	var hash string
	var err error
	if newPIN != "" {
		hash, err = HashSecret(newPIN)
		if err != nil {
			return err
		}
	}
	_, err = s.db.Exec(ctx, `UPDATE households SET parent_pin_hash = $1 WHERE id = $2`, hash, householdID)
	return err
}

func (s *Service) GetHousehold(ctx context.Context, householdID string) (*Household, error) {
	var h Household
	var pinHash string
	err := s.db.QueryRow(ctx, `
		SELECT id, name, timezone, weather_city, weather_lat, weather_lon, temp_unit,
		       screensaver_minutes, screensaver_interval_sec, sleep_enabled, sleep_start, sleep_end, parent_pin_hash,
		       accent_color, clock_24h, reward_unit, reward_icon, default_view, screensaver_fit, screensaver_order, week_start_day, onboarding_completed
		FROM households WHERE id = $1
	`, householdID).Scan(
		&h.ID, &h.Name, &h.Timezone, &h.WeatherCity, &h.WeatherLat, &h.WeatherLon, &h.TempUnit,
		&h.ScreensaverMinutes, &h.ScreensaverIntervalSec, &h.SleepEnabled, &h.SleepStart, &h.SleepEnd, &pinHash,
		&h.AccentColor, &h.Clock24h, &h.RewardUnit, &h.RewardIcon, &h.DefaultView, &h.ScreensaverFit, &h.ScreensaverOrder, &h.WeekStartDay, &h.OnboardingCompleted,
	)
	if err != nil {
		return nil, err
	}
	h.HasParentPIN = pinHash != ""
	if h.AccentColor == "" {
		h.AccentColor = "terracotta"
	}
	if h.RewardUnit == "" {
		h.RewardUnit = "Stars"
	}
	if h.RewardIcon == "" {
		h.RewardIcon = "★"
	}
	if h.DefaultView != "calendar" {
		h.DefaultView = "today"
	}
	if h.ScreensaverFit != "cover" && h.ScreensaverFit != "contain" {
		h.ScreensaverFit = "blur_fit"
	}
	if h.ScreensaverOrder != "newest" && h.ScreensaverOrder != "oldest" {
		h.ScreensaverOrder = "random"
	}
	return &h, nil
}

func (s *Service) SetOnboardingCompleted(ctx context.Context, householdID string, completed bool) error {
	_, err := s.db.Exec(ctx, `UPDATE households SET onboarding_completed = $1 WHERE id = $2`, completed, householdID)
	return err
}

func (s *Service) UpdateHouseholdSettings(ctx context.Context, h Household) error {
	if h.AccentColor == "" {
		h.AccentColor = "terracotta"
	}
	if strings.TrimSpace(h.RewardUnit) == "" {
		h.RewardUnit = "Stars"
	}
	if strings.TrimSpace(h.RewardIcon) == "" {
		h.RewardIcon = "★"
	}
	if h.DefaultView != "calendar" {
		h.DefaultView = "today"
	}
	if h.ScreensaverFit != "cover" && h.ScreensaverFit != "contain" {
		h.ScreensaverFit = "blur_fit"
	}
	if h.ScreensaverOrder != "newest" && h.ScreensaverOrder != "oldest" {
		h.ScreensaverOrder = "random"
	}
	if h.WeekStartDay != 1 {
		h.WeekStartDay = 0
	}
	_, err := s.db.Exec(ctx, `
		UPDATE households
		SET name = $1, timezone = $2, weather_city = $3, weather_lat = $4, weather_lon = $5,
		    temp_unit = $6, screensaver_minutes = $7, screensaver_interval_sec = $8,
		    sleep_enabled = $9, sleep_start = $10, sleep_end = $11,
		    accent_color = $12, clock_24h = $13, reward_unit = $14, reward_icon = $15,
		    default_view = $16, screensaver_fit = $17, screensaver_order = $18, week_start_day = $19
		WHERE id = $20
	`, h.Name, h.Timezone, h.WeatherCity, h.WeatherLat, h.WeatherLon,
		h.TempUnit, h.ScreensaverMinutes, h.ScreensaverIntervalSec,
		h.SleepEnabled, h.SleepStart, h.SleepEnd,
		h.AccentColor, h.Clock24h, strings.TrimSpace(h.RewardUnit), strings.TrimSpace(h.RewardIcon),
		h.DefaultView, h.ScreensaverFit, h.ScreensaverOrder, h.WeekStartDay, h.ID)
	return err
}

func (s *Service) CreateAdultUser(ctx context.Context, householdID, name, email, password, role string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if role != "parent" && role != "member" {
		role = "member"
	}
	if name == "" || email == "" || len(password) < 6 {
		return errors.New("name, email, and 6+ character password are required")
	}
	hash, err := HashSecret(password)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO users (household_id, email, name, password_hash, role)
		VALUES ($1, $2, $3, $4, $5)
	`, householdID, email, name, hash, role)
	return err
}

func (s *Service) ListUsers(ctx context.Context, householdID string) ([]UserAccount, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, email, role, created_at
		FROM users
		WHERE household_id = $1
		ORDER BY created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []UserAccount
	for rows.Next() {
		var u UserAccount
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

func (s *Service) DeleteUser(ctx context.Context, householdID, userID, requesterID string) error {
	if userID == requesterID {
		return errors.New("you cannot remove your own active login account")
	}
	_, err := s.db.Exec(ctx, `DELETE FROM users WHERE id = $1 AND household_id = $2`, userID, householdID)
	return err
}

func (s *Service) ResetUserPassword(ctx context.Context, householdID, userID, newPassword string) error {
	if len(newPassword) < 6 {
		return errors.New("new password must be at least 6 characters")
	}
	hash, err := HashSecret(newPassword)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `UPDATE users SET password_hash = $1 WHERE id = $2 AND household_id = $3`, hash, userID, householdID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("account not found")
	}
	// Invalidate old sessions for that user so the new password takes effect immediately.
	_, _ = s.db.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	return nil
}

// Cookie helpers
func (s *Service) SetSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
	})
}

func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Service) SetKioskCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     KioskCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   365 * 24 * 3600,
	})
}

func (s *Service) signPinUnlockToken(kioskDeviceID string, expiresAt time.Time) string {
	expStr := strconv.FormatInt(expiresAt.Unix(), 10)
	mac := hmac.New(sha256.New, s.encKey)
	mac.Write([]byte("pin:" + kioskDeviceID + ":" + expStr))
	return expStr + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) verifyPinUnlockToken(token, kioskDeviceID string, now time.Time) bool {
	expStr, sigHex, ok := strings.Cut(token, ".")
	if !ok || expStr == "" || sigHex == "" || kioskDeviceID == "" {
		return false
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || now.Unix() > expUnix {
		return false
	}
	gotSig, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.encKey)
	mac.Write([]byte("pin:" + kioskDeviceID + ":" + expStr))
	return hmac.Equal(gotSig, mac.Sum(nil))
}

func (s *Service) SetPinUnlockedCookie(w http.ResponseWriter, kioskDeviceID string) {
	exp := time.Now().Add(15 * time.Minute)
	http.SetCookie(w, &http.Cookie{
		Name:     PinCookieName,
		Value:    s.signPinUnlockToken(kioskDeviceID, exp),
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   15 * 60,
	})
}

// StartCleanupWorker periodically prunes expired sessions and pairing codes to keep PostgreSQL lean.
func (s *Service) StartCleanupWorker(ctx context.Context) {
	prune := func() {
		_, _ = s.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at < NOW()`)
		_, _ = s.db.Exec(ctx, `DELETE FROM kiosk_pairing_codes WHERE expires_at < NOW() - INTERVAL '1 day'`)
	}
	go func() {
		prune()
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				prune()
			}
		}
	}()
}

// AuthenticateRequest resolves either a user session or a kiosk device cookie.
func (s *Service) AuthenticateRequest(r *http.Request) *Principal {
	ctx := r.Context()

	// 1. Check regular user session
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		var p Principal
		var pinHash string
		err := s.db.QueryRow(ctx, `
			SELECT s.household_id, h.name, h.timezone, u.id, u.name, u.email, u.role, h.parent_pin_hash
			FROM sessions s
			JOIN users u ON u.id = s.user_id
			JOIN households h ON h.id = s.household_id
			WHERE s.token_hash = $1 AND s.expires_at > NOW()
		`, crypto.SHA256Hex(c.Value)).Scan(
			&p.HouseholdID, &p.HouseholdName, &p.Timezone,
			&p.UserID, &p.UserName, &p.UserEmail, &p.Role, &pinHash,
		)
		if err == nil {
			p.HasParentPIN = pinHash != ""
			p.PinUnlocked = true
			return &p
		}
	}

	// 2. Check Wall Kiosk device cookie
	if c, err := r.Cookie(KioskCookieName); err == nil && c.Value != "" {
		var p Principal
		var pinHash string
		err := s.db.QueryRow(ctx, `
			SELECT d.id, d.name, d.household_id, h.name, h.timezone, h.parent_pin_hash
			FROM kiosk_devices d
			JOIN households h ON h.id = d.household_id
			WHERE d.token_hash = $1 AND d.revoked_at IS NULL
		`, crypto.SHA256Hex(c.Value)).Scan(
			&p.KioskDeviceID, &p.KioskName, &p.HouseholdID,
			&p.HouseholdName, &p.Timezone, &pinHash,
		)
		if err == nil {
			p.IsKiosk = true
			p.Role = "kiosk"
			p.HasParentPIN = pinHash != ""
			if pc, err := r.Cookie(PinCookieName); err == nil && s.verifyPinUnlockToken(pc.Value, p.KioskDeviceID, time.Now()) {
				p.PinUnlocked = true
			}
			// Touch last_seen_at asynchronously
			go func(id string) {
				_, _ = s.db.Exec(context.Background(), `UPDATE kiosk_devices SET last_seen_at = NOW() WHERE id = $1`, id)
			}(p.KioskDeviceID)
			return &p
		}
	}

	return nil
}

// RequireAuth middleware enforces login/kiosk session or redirects to /setup or /login.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := s.AuthenticateRequest(r)
		if p == nil {
			exists, err := s.HasAnyHousehold(r.Context())
			target := "/login"
			if err == nil && !exists {
				target = "/setup"
			}
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", target)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}
