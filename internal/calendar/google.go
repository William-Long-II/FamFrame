package calendar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

type OAuthProviderStatus struct {
	GoogleConfigured  bool
	GoogleClientID    string
	GoogleFromDB      bool
	OutlookConfigured bool
	OutlookClientID   string
	OutlookTenantID   string
	OutlookFromDB     bool
}

func (s *Service) OAuthStatus(ctx context.Context, householdID string) OAuthProviderStatus {
	var gID, mID, mTenant string
	var gSec, mSec []byte
	_ = s.db.QueryRow(ctx, `
		SELECT google_client_id, google_client_secret_enc,
		       microsoft_client_id, microsoft_client_secret_enc, microsoft_tenant_id
		FROM households WHERE id = $1
	`, householdID).Scan(&gID, &gSec, &mID, &mSec, &mTenant)

	st := OAuthProviderStatus{
		OutlookTenantID: "common",
	}
	if gID != "" && len(gSec) > 0 {
		st.GoogleConfigured = true
		st.GoogleClientID = gID
		st.GoogleFromDB = true
	} else if s.cfg.GoogleOAuthConfigured() {
		st.GoogleConfigured = true
		st.GoogleClientID = s.cfg.GoogleClientID
	}

	if mID != "" && len(mSec) > 0 {
		st.OutlookConfigured = true
		st.OutlookClientID = mID
		st.OutlookFromDB = true
		if mTenant != "" {
			st.OutlookTenantID = mTenant
		}
	} else if s.cfg.MicrosoftOAuthConfigured() {
		st.OutlookConfigured = true
		st.OutlookClientID = s.cfg.MicrosoftClientID
		if s.cfg.MicrosoftTenantID != "" {
			st.OutlookTenantID = s.cfg.MicrosoftTenantID
		}
	}
	return st
}

func (s *Service) SaveOAuthCredentials(ctx context.Context, householdID, provider, clientID, clientSecret, tenantID string) error {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		tenantID = "common"
	}

	switch provider {
	case "google":
		if clientID == "" {
			// Clear saved DB credentials (falls back to .env if present)
			_, err := s.db.Exec(ctx, `UPDATE households SET google_client_id = '', google_client_secret_enc = NULL WHERE id = $1`, householdID)
			return err
		}
		if clientSecret == "" {
			// Keep existing encrypted secret when only updating Client ID
			var existing []byte
			_ = s.db.QueryRow(ctx, `SELECT google_client_secret_enc FROM households WHERE id = $1`, householdID).Scan(&existing)
			if len(existing) == 0 {
				return errors.New("Google Client Secret is required")
			}
			_, err := s.db.Exec(ctx, `UPDATE households SET google_client_id = $1 WHERE id = $2`, clientID, householdID)
			return err
		}
		enc, err := s.encryptToken(clientSecret)
		if err != nil {
			return err
		}
		_, err = s.db.Exec(ctx, `UPDATE households SET google_client_id = $1, google_client_secret_enc = $2 WHERE id = $3`, clientID, enc, householdID)
		return err

	case "outlook":
		if clientID == "" {
			_, err := s.db.Exec(ctx, `UPDATE households SET microsoft_client_id = '', microsoft_client_secret_enc = NULL, microsoft_tenant_id = 'common' WHERE id = $1`, householdID)
			return err
		}
		if clientSecret == "" {
			var existing []byte
			_ = s.db.QueryRow(ctx, `SELECT microsoft_client_secret_enc FROM households WHERE id = $1`, householdID).Scan(&existing)
			if len(existing) == 0 {
				return errors.New("Microsoft Client Secret is required")
			}
			_, err := s.db.Exec(ctx, `UPDATE households SET microsoft_client_id = $1, microsoft_tenant_id = $2 WHERE id = $3`, clientID, tenantID, householdID)
			return err
		}
		enc, err := s.encryptToken(clientSecret)
		if err != nil {
			return err
		}
		_, err = s.db.Exec(ctx, `UPDATE households SET microsoft_client_id = $1, microsoft_client_secret_enc = $2, microsoft_tenant_id = $3 WHERE id = $4`, clientID, enc, tenantID, householdID)
		return err

	default:
		return errors.New("unsupported provider")
	}
}

func (s *Service) GoogleOAuthConfig(ctx context.Context, householdID string) (*oauth2.Config, bool) {
	clientID := s.cfg.GoogleClientID
	clientSecret := s.cfg.GoogleClientSecret
	if householdID != "" {
		var dbID string
		var dbSecEnc []byte
		if err := s.db.QueryRow(ctx, `SELECT google_client_id, google_client_secret_enc FROM households WHERE id = $1`, householdID).Scan(&dbID, &dbSecEnc); err == nil {
			if dbID != "" && len(dbSecEnc) > 0 {
				if dec, err := s.decryptToken(dbSecEnc); err == nil && dec != "" {
					clientID = dbID
					clientSecret = dec
				}
			}
		}
	}
	if clientID == "" || clientSecret == "" {
		return nil, false
	}
	return &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  s.cfg.BaseURL + "/settings/calendars/google/callback",
		Scopes: []string{
			"https://www.googleapis.com/auth/calendar.events",
			"https://www.googleapis.com/auth/calendar.readonly",
			"https://www.googleapis.com/auth/userinfo.email",
		},
		Endpoint: google.Endpoint,
	}, true
}

func (s *Service) GoogleAuthURL(ctx context.Context, householdID, state string) (string, error) {
	cfg, ok := s.GoogleOAuthConfig(ctx, householdID)
	if !ok {
		return "", errors.New("Google OAuth is not configured yet — click Set Up Two-Way in Settings")
	}
	return cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce), nil
}

func (s *Service) StartPendingGoogleOAuth(ctx context.Context, householdID, code string) (string, error) {
	oauthCfg, ok := s.GoogleOAuthConfig(ctx, householdID)
	if !ok {
		return "", errors.New("Google OAuth is not configured yet")
	}
	tok, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return "", fmt.Errorf("google token exchange: %w", err)
	}

	client := oauthCfg.Client(ctx, tok)
	email := "Google Calendar"
	if resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo"); err == nil {
		defer resp.Body.Close()
		var u struct {
			Email string `json:"email"`
		}
		if json.NewDecoder(resp.Body).Decode(&u) == nil && u.Email != "" {
			email = u.Email
		}
	}

	accEnc, err := s.encryptToken(tok.AccessToken)
	if err != nil {
		return "", err
	}
	refEnc, err := s.encryptToken(tok.RefreshToken)
	if err != nil {
		return "", err
	}

	tempConn := &Connection{
		HouseholdID:     householdID,
		Provider:        "google",
		AccessTokenEnc:  accEnc,
		RefreshTokenEnc: refEnc,
		TokenExpiry:     &tok.Expiry,
	}
	cals, err := s.ListGoogleCalendars(ctx, tempConn)
	if err != nil {
		return "", fmt.Errorf("list google calendars: %w", err)
	}

	return s.pending.Put(&PendingOAuth{
		HouseholdID:     householdID,
		Provider:        "google",
		AccountEmail:    email,
		AccessTokenEnc:  accEnc,
		RefreshTokenEnc: refEnc,
		TokenExpiry:     tok.Expiry,
		Calendars:       cals,
	})
}

func (s *Service) CompleteGoogleOAuth(ctx context.Context, householdID string, memberID *string, code string) (*Connection, error) {
	oauthCfg, ok := s.GoogleOAuthConfig(ctx, householdID)
	if !ok {
		return nil, errors.New("Google OAuth is not configured yet")
	}
	tok, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("google token exchange: %w", err)
	}

	// Fetch account email
	client := oauthCfg.Client(ctx, tok)
	email := "Google Calendar"
	if resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo"); err == nil {
		defer resp.Body.Close()
		var u struct {
			Email string `json:"email"`
		}
		if json.NewDecoder(resp.Body).Decode(&u) == nil && u.Email != "" {
			email = u.Email
		}
	}

	accEnc, err := s.encryptToken(tok.AccessToken)
	if err != nil {
		return nil, err
	}
	refEnc, err := s.encryptToken(tok.RefreshToken)
	if err != nil {
		return nil, err
	}

	var id string
	err = s.db.QueryRow(ctx, `
		INSERT INTO calendar_connections (
			household_id, member_id, provider, name, account_email,
			external_calendar_id, access_token_enc, refresh_token_enc,
			token_expiry, color, read_only, enabled
		)
		VALUES ($1, $2, 'google', $3, $4, 'primary', $5, $6, $7, '#4285F4', false, true)
		RETURNING id
	`, householdID, memberID, "Google ("+email+")", email, accEnc, refEnc, tok.Expiry).Scan(&id)
	if err != nil {
		return nil, err
	}

	conn, err := s.GetConnection(ctx, householdID, id)
	if err != nil {
		return nil, err
	}
	go func() {
		syncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = s.SyncConnection(syncCtx, conn)
	}()
	return conn, nil
}

func (s *Service) googleHTTPClient(ctx context.Context, conn *Connection) (*http.Client, error) {
	oauthCfg, ok := s.GoogleOAuthConfig(ctx, conn.HouseholdID)
	if !ok {
		return nil, errors.New("Google OAuth credentials missing")
	}
	acc, err := s.decryptToken(conn.AccessTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt google access token: %w", err)
	}
	ref, err := s.decryptToken(conn.RefreshTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt google refresh token: %w", err)
	}
	var expiry time.Time
	if conn.TokenExpiry != nil {
		expiry = *conn.TokenExpiry
	}
	tok := &oauth2.Token{
		AccessToken:  acc,
		RefreshToken: ref,
		Expiry:       expiry,
		TokenType:    "Bearer",
	}
	ts := oauthCfg.TokenSource(ctx, tok)
	newTok, err := ts.Token()
	if err != nil {
		return nil, fmt.Errorf("refresh google token: %w", err)
	}
	if newTok.AccessToken != acc || (newTok.RefreshToken != "" && newTok.RefreshToken != ref) {
		_ = s.saveTokens(ctx, conn.ID, newTok.AccessToken, newTok.RefreshToken, newTok.Expiry)
	}
	return oauth2.NewClient(ctx, oauth2.StaticTokenSource(newTok)), nil
}

// ListGoogleCalendars returns all calendars accessible in the connected Google account (primary, Family, shared, etc.).
func (s *Service) ListGoogleCalendars(ctx context.Context, conn *Connection) ([]RemoteCalendar, error) {
	client, err := s.googleHTTPClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	resp, err := client.Get("https://www.googleapis.com/calendar/v3/users/me/calendarList?minAccessRole=reader")
	if err != nil {
		return nil, fmt.Errorf("fetch google calendar list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("google calendarList failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Items []struct {
			ID              string `json:"id"`
			Summary         string `json:"summary"`
			SummaryOverride string `json:"summaryOverride"`
			Primary         bool   `json:"primary"`
			AccessRole      string `json:"accessRole"`
			BackgroundColor string `json:"backgroundColor"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]RemoteCalendar, 0, len(payload.Items))
	for _, it := range payload.Items {
		name := it.SummaryOverride
		if name == "" {
			name = it.Summary
		}
		if name == "" {
			name = it.ID
		}
		ro := it.AccessRole != "owner" && it.AccessRole != "writer"
		color := it.BackgroundColor
		if color == "" {
			color = "#4285F4"
		}
		out = append(out, RemoteCalendar{
			ID:       it.ID,
			Name:     name,
			Primary:  it.Primary,
			ReadOnly: ro,
			Color:    color,
		})
	}
	return out, nil
}

type googleEventPayload struct {
	ID          string   `json:"id,omitempty"`
	ETag        string   `json:"etag,omitempty"`
	Status      string   `json:"status,omitempty"`
	Summary     string   `json:"summary"`
	Description string   `json:"description,omitempty"`
	Location    string   `json:"location,omitempty"`
	Recurrence  []string `json:"recurrence,omitempty"`
	Start       struct {
		Date     string `json:"date,omitempty"`
		DateTime string `json:"dateTime,omitempty"`
	} `json:"start"`
	End struct {
		Date     string `json:"date,omitempty"`
		DateTime string `json:"dateTime,omitempty"`
	} `json:"end"`
}

func (s *Service) syncGoogle(ctx context.Context, conn *Connection) error {
	client, err := s.googleHTTPClient(ctx, conn)
	if err != nil {
		return err
	}

	calID := conn.ExternalCalendarID
	if calID == "" {
		calID = "primary"
	}

	syncToken := conn.SyncCursor
	pageToken := ""

	for {
		params := url.Values{}
		params.Set("maxResults", "250")
		params.Set("singleEvents", "true")
		if syncToken != "" {
			params.Set("syncToken", syncToken)
		} else {
			params.Set("timeMin", time.Now().AddDate(0, -1, 0).UTC().Format(time.RFC3339))
			params.Set("timeMax", time.Now().AddDate(0, 12, 0).UTC().Format(time.RFC3339))
		}
		if pageToken != "" {
			params.Set("pageToken", pageToken)
		}

		endpoint := fmt.Sprintf("https://www.googleapis.com/calendar/v3/calendars/%s/events?%s",
			url.PathEscape(calID), params.Encode())
		resp, err := client.Get(endpoint)
		if err != nil {
			return fmt.Errorf("google list events: %w", err)
		}

		// HTTP 410 Gone means syncToken expired — reset and do full sync
		if resp.StatusCode == http.StatusGone && syncToken != "" {
			resp.Body.Close()
			syncToken = ""
			pageToken = ""
			_, _ = s.db.Exec(ctx, `UPDATE calendar_connections SET sync_cursor = '' WHERE id = $1`, conn.ID)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return fmt.Errorf("google api error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}

		var page struct {
			Items         []googleEventPayload `json:"items"`
			NextPageToken string               `json:"nextPageToken"`
			NextSyncToken string               `json:"nextSyncToken"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			resp.Body.Close()
			return err
		}
		resp.Body.Close()

		for _, item := range page.Items {
			if item.ID == "" {
				continue
			}
			if item.Status == "cancelled" {
				_, _ = s.db.Exec(ctx, `DELETE FROM calendar_events WHERE connection_id = $1 AND external_id = $2`, conn.ID, item.ID)
				continue
			}
			startAt, endAt, allDay, ok := parseGoogleTimes(item)
			if !ok {
				continue
			}
			title := item.Summary
			if title == "" {
				title = "(Busy)"
			}
			_, err := s.db.Exec(ctx, `
				INSERT INTO calendar_events (
					household_id, connection_id, member_id, external_id, etag,
					title, description, location, start_at, end_at, all_day, color
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
				ON CONFLICT (connection_id, external_id)
				WHERE connection_id IS NOT NULL AND external_id <> ''
				DO UPDATE SET
					etag = EXCLUDED.etag,
					title = EXCLUDED.title,
					description = EXCLUDED.description,
					location = EXCLUDED.location,
					start_at = EXCLUDED.start_at,
					end_at = EXCLUDED.end_at,
					all_day = EXCLUDED.all_day,
					updated_at = NOW()
			`, conn.HouseholdID, conn.ID, conn.MemberID, item.ID, item.ETag,
				title, item.Description, item.Location, startAt, endAt, allDay, conn.Color)
			if err != nil {
				return err
			}
		}

		if page.NextSyncToken != "" {
			_, _ = s.db.Exec(ctx, `UPDATE calendar_connections SET sync_cursor = $1 WHERE id = $2`, page.NextSyncToken, conn.ID)
		}
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	return nil
}

func parseGoogleTimes(item googleEventPayload) (time.Time, time.Time, bool, bool) {
	if item.Start.Date != "" {
		st, err := time.Parse("2006-01-02", item.Start.Date)
		if err != nil {
			return time.Time{}, time.Time{}, false, false
		}
		et, err := time.Parse("2006-01-02", item.End.Date)
		if err != nil || !et.After(st) {
			et = st.Add(24 * time.Hour)
		}
		return st.UTC(), et.UTC(), true, true
	}
	st, err := time.Parse(time.RFC3339, item.Start.DateTime)
	if err != nil {
		return time.Time{}, time.Time{}, false, false
	}
	et, err := time.Parse(time.RFC3339, item.End.DateTime)
	if err != nil || !et.After(st) {
		et = st.Add(time.Hour)
	}
	return st.UTC(), et.UTC(), false, true
}

func buildGooglePayload(in EventInput) googleEventPayload {
	var p googleEventPayload
	p.Summary = in.Title
	p.Description = in.Description
	p.Location = in.Location
	if in.AllDay {
		p.Start.Date = in.StartAt.Format("2006-01-02")
		p.End.Date = in.EndAt.Format("2006-01-02")
	} else {
		p.Start.DateTime = in.StartAt.UTC().Format(time.RFC3339)
		p.End.DateTime = in.EndAt.UTC().Format(time.RFC3339)
	}
	if in.RRule != "" {
		rule := strings.TrimSpace(in.RRule)
		if !strings.HasPrefix(rule, "RRULE:") {
			rule = "RRULE:" + rule
		}
		p.Recurrence = []string{rule}
	}
	return p
}

func (s *Service) pushGoogleCreate(ctx context.Context, conn *Connection, in EventInput) (string, string, error) {
	client, err := s.googleHTTPClient(ctx, conn)
	if err != nil {
		return "", "", err
	}
	body, _ := json.Marshal(buildGooglePayload(in))
	calID := conn.ExternalCalendarID
	if calID == "" {
		calID = "primary"
	}
	endpoint := fmt.Sprintf("https://www.googleapis.com/calendar/v3/calendars/%s/events", url.PathEscape(calID))
	resp, err := client.Post(endpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", "", fmt.Errorf("google create failed (%d): %s", resp.StatusCode, string(raw))
	}
	var out googleEventPayload
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", err
	}
	return out.ID, out.ETag, nil
}

func (s *Service) pushGoogleUpdate(ctx context.Context, conn *Connection, externalID string, in EventInput) (string, error) {
	client, err := s.googleHTTPClient(ctx, conn)
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(buildGooglePayload(in))
	calID := conn.ExternalCalendarID
	if calID == "" {
		calID = "primary"
	}
	endpoint := fmt.Sprintf("https://www.googleapis.com/calendar/v3/calendars/%s/events/%s",
		url.PathEscape(calID), url.PathEscape(externalID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("google update failed (%d): %s", resp.StatusCode, string(raw))
	}
	var out googleEventPayload
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.ETag, nil
}

func (s *Service) pushGoogleDelete(ctx context.Context, conn *Connection, externalID string) error {
	client, err := s.googleHTTPClient(ctx, conn)
	if err != nil {
		return err
	}
	calID := conn.ExternalCalendarID
	if calID == "" {
		calID = "primary"
	}
	endpoint := fmt.Sprintf("https://www.googleapis.com/calendar/v3/calendars/%s/events/%s",
		url.PathEscape(calID), url.PathEscape(externalID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusGone {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("google delete failed (%d): %s", resp.StatusCode, string(raw))
	}
	return nil
}
