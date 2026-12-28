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
	"golang.org/x/oauth2/microsoft"
)

func (s *Service) OutlookOAuthConfig(ctx context.Context, householdID string) (*oauth2.Config, bool) {
	clientID := s.cfg.MicrosoftClientID
	clientSecret := s.cfg.MicrosoftClientSecret
	tenant := s.cfg.MicrosoftTenantID
	if householdID != "" {
		var dbID, dbTenant string
		var dbSecEnc []byte
		if err := s.db.QueryRow(ctx, `SELECT microsoft_client_id, microsoft_client_secret_enc, microsoft_tenant_id FROM households WHERE id = $1`, householdID).Scan(&dbID, &dbSecEnc, &dbTenant); err == nil {
			if dbID != "" && len(dbSecEnc) > 0 {
				if dec, err := s.decryptToken(dbSecEnc); err == nil && dec != "" {
					clientID = dbID
					clientSecret = dec
					if dbTenant != "" {
						tenant = dbTenant
					}
				}
			}
		}
	}
	if clientID == "" || clientSecret == "" {
		return nil, false
	}
	if tenant == "" {
		tenant = "common"
	}
	return &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  s.cfg.BaseURL + "/settings/calendars/outlook/callback",
		Scopes: []string{
			"offline_access",
			"User.Read",
			"Calendars.ReadWrite",
		},
		Endpoint: microsoft.AzureADEndpoint(tenant),
	}, true
}

func (s *Service) OutlookAuthURL(ctx context.Context, householdID, state string) (string, error) {
	cfg, ok := s.OutlookOAuthConfig(ctx, householdID)
	if !ok {
		return "", errors.New("Microsoft Outlook OAuth is not configured yet — click Set Up Two-Way in Settings")
	}
	return cfg.AuthCodeURL(state, oauth2.AccessTypeOffline), nil
}

func (s *Service) StartPendingOutlookOAuth(ctx context.Context, householdID, code string) (string, error) {
	oauthCfg, ok := s.OutlookOAuthConfig(ctx, householdID)
	if !ok {
		return "", errors.New("Microsoft Outlook OAuth is not configured yet")
	}
	tok, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return "", fmt.Errorf("outlook token exchange: %w", err)
	}

	client := oauthCfg.Client(ctx, tok)
	email := "Outlook Calendar"
	if resp, err := client.Get("https://graph.microsoft.com/v1.0/me?$select=mail,userPrincipalName"); err == nil {
		defer resp.Body.Close()
		var me struct {
			Mail string `json:"mail"`
			UPN  string `json:"userPrincipalName"`
		}
		if json.NewDecoder(resp.Body).Decode(&me) == nil {
			if me.Mail != "" {
				email = me.Mail
			} else if me.UPN != "" {
				email = me.UPN
			}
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
		Provider:        "outlook",
		AccessTokenEnc:  accEnc,
		RefreshTokenEnc: refEnc,
		TokenExpiry:     &tok.Expiry,
	}
	cals, err := s.ListOutlookCalendars(ctx, tempConn)
	if err != nil {
		return "", fmt.Errorf("list outlook calendars: %w", err)
	}

	return s.pending.Put(&PendingOAuth{
		HouseholdID:     householdID,
		Provider:        "outlook",
		AccountEmail:    email,
		AccessTokenEnc:  accEnc,
		RefreshTokenEnc: refEnc,
		TokenExpiry:     tok.Expiry,
		Calendars:       cals,
	})
}

func (s *Service) CompleteOutlookOAuth(ctx context.Context, householdID string, memberID *string, code string) (*Connection, error) {
	oauthCfg, ok := s.OutlookOAuthConfig(ctx, householdID)
	if !ok {
		return nil, errors.New("Microsoft Outlook OAuth is not configured yet")
	}
	tok, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("outlook token exchange: %w", err)
	}

	client := oauthCfg.Client(ctx, tok)
	email := "Outlook Calendar"
	if resp, err := client.Get("https://graph.microsoft.com/v1.0/me?$select=mail,userPrincipalName"); err == nil {
		defer resp.Body.Close()
		var me struct {
			Mail string `json:"mail"`
			UPN  string `json:"userPrincipalName"`
		}
		if json.NewDecoder(resp.Body).Decode(&me) == nil {
			if me.Mail != "" {
				email = me.Mail
			} else if me.UPN != "" {
				email = me.UPN
			}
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
		VALUES ($1, $2, 'outlook', $3, $4, 'primary', $5, $6, $7, '#0078D4', false, true)
		RETURNING id
	`, householdID, memberID, "Outlook ("+email+")", email, accEnc, refEnc, tok.Expiry).Scan(&id)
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

func (s *Service) outlookHTTPClient(ctx context.Context, conn *Connection) (*http.Client, error) {
	oauthCfg, ok := s.OutlookOAuthConfig(ctx, conn.HouseholdID)
	if !ok {
		return nil, errors.New("Microsoft OAuth credentials missing")
	}
	acc, err := s.decryptToken(conn.AccessTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt outlook access token: %w", err)
	}
	ref, err := s.decryptToken(conn.RefreshTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt outlook refresh token: %w", err)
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
		return nil, fmt.Errorf("refresh outlook token: %w", err)
	}
	if newTok.AccessToken != acc || (newTok.RefreshToken != "" && newTok.RefreshToken != ref) {
		_ = s.saveTokens(ctx, conn.ID, newTok.AccessToken, newTok.RefreshToken, newTok.Expiry)
	}
	return oauth2.NewClient(ctx, oauth2.StaticTokenSource(newTok)), nil
}

// ListOutlookCalendars returns all calendars accessible in the connected Microsoft Outlook account.
func (s *Service) ListOutlookCalendars(ctx context.Context, conn *Connection) ([]RemoteCalendar, error) {
	client, err := s.outlookHTTPClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	resp, err := client.Get("https://graph.microsoft.com/v1.0/me/calendars?$select=id,name,isDefaultCalendar,canEdit,hexColor&$top=50")
	if err != nil {
		return nil, fmt.Errorf("fetch outlook calendars: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("outlook calendars failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Value []struct {
			ID                string `json:"id"`
			Name              string `json:"name"`
			IsDefaultCalendar bool   `json:"isDefaultCalendar"`
			CanEdit           bool   `json:"canEdit"`
			HexColor          string `json:"hexColor"`
		} `json:"value"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]RemoteCalendar, 0, len(payload.Value))
	for _, it := range payload.Value {
		color := it.HexColor
		if color == "" {
			color = "#0078D4"
		}
		out = append(out, RemoteCalendar{
			ID:       it.ID,
			Name:     it.Name,
			Primary:  it.IsDefaultCalendar,
			ReadOnly: !it.CanEdit,
			Color:    color,
		})
	}
	return out, nil
}

type outlookEvent struct {
	ID       string `json:"id,omitempty"`
	ChangeKey string `json:"changeKey,omitempty"`
	Subject  string `json:"subject"`
	BodyPreview string `json:"bodyPreview,omitempty"`
	Body     *struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body,omitempty"`
	Location *struct {
		DisplayName string `json:"displayName"`
	} `json:"location,omitempty"`
	IsAllDay bool `json:"isAllDay"`
	Start    struct {
		DateTime string `json:"dateTime"`
		TimeZone string `json:"timeZone"`
	} `json:"start"`
	End struct {
		DateTime string `json:"dateTime"`
		TimeZone string `json:"timeZone"`
	} `json:"end"`
	Removed *struct {
		Reason string `json:"reason"`
	} `json:"@removed,omitempty"`
}

func (s *Service) syncOutlook(ctx context.Context, conn *Connection) error {
	client, err := s.outlookHTTPClient(ctx, conn)
	if err != nil {
		return err
	}

	nextURL := conn.SyncCursor
	if nextURL == "" {
		start := time.Now().AddDate(0, -1, 0).UTC().Format(time.RFC3339)
		end := time.Now().AddDate(0, 12, 0).UTC().Format(time.RFC3339)
		basePath := "https://graph.microsoft.com/v1.0/me/calendarView/delta"
		if conn.ExternalCalendarID != "" && conn.ExternalCalendarID != "primary" {
			basePath = fmt.Sprintf("https://graph.microsoft.com/v1.0/me/calendars/%s/calendarView/delta", url.PathEscape(conn.ExternalCalendarID))
		}
		nextURL = fmt.Sprintf(
			"%s?startDateTime=%s&endDateTime=%s",
			basePath, url.QueryEscape(start), url.QueryEscape(end),
		)
	}

	for nextURL != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, nextURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Prefer", `outlook.timezone="UTC"`)
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("outlook graph delta: %w", err)
		}

		// Reset expired delta token
		if resp.StatusCode == http.StatusGone && conn.SyncCursor != "" {
			resp.Body.Close()
			conn.SyncCursor = ""
			_, _ = s.db.Exec(ctx, `UPDATE calendar_connections SET sync_cursor = '' WHERE id = $1`, conn.ID)
			return s.syncOutlook(ctx, conn)
		}
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return fmt.Errorf("outlook api error (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}

		var page struct {
			Value     []outlookEvent `json:"value"`
			NextLink  string         `json:"@odata.nextLink"`
			DeltaLink string         `json:"@odata.deltaLink"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			resp.Body.Close()
			return err
		}
		resp.Body.Close()

		for _, item := range page.Value {
			if item.ID == "" {
				continue
			}
			if item.Removed != nil {
				_, _ = s.db.Exec(ctx, `DELETE FROM calendar_events WHERE connection_id = $1 AND external_id = $2`, conn.ID, item.ID)
				continue
			}
			startAt, ok1 := parseOutlookTime(item.Start.DateTime)
			endAt, ok2 := parseOutlookTime(item.End.DateTime)
			if !ok1 {
				continue
			}
			if !ok2 || !endAt.After(startAt) {
				if item.IsAllDay {
					endAt = startAt.Add(24 * time.Hour)
				} else {
					endAt = startAt.Add(time.Hour)
				}
			}
			loc := ""
			if item.Location != nil {
				loc = item.Location.DisplayName
			}
			title := item.Subject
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
			`, conn.HouseholdID, conn.ID, conn.MemberID, item.ID, item.ChangeKey,
				title, item.BodyPreview, loc, startAt, endAt, item.IsAllDay, conn.Color)
			if err != nil {
				return err
			}
		}

		if page.DeltaLink != "" {
			_, _ = s.db.Exec(ctx, `UPDATE calendar_connections SET sync_cursor = $1 WHERE id = $2`, page.DeltaLink, conn.ID)
		}
		nextURL = page.NextLink
	}
	return nil
}

func parseOutlookTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.0000000",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func buildOutlookPayload(in EventInput) map[string]any {
	payload := map[string]any{
		"subject":  in.Title,
		"isAllDay": in.AllDay,
		"body": map[string]string{
			"contentType": "text",
			"content":     in.Description,
		},
		"location": map[string]string{
			"displayName": in.Location,
		},
		"start": map[string]string{
			"dateTime": in.StartAt.UTC().Format("2006-01-02T15:04:05"),
			"timeZone": "UTC",
		},
		"end": map[string]string{
			"dateTime": in.EndAt.UTC().Format("2006-01-02T15:04:05"),
			"timeZone": "UTC",
		},
	}
	return payload
}

func (s *Service) pushOutlookCreate(ctx context.Context, conn *Connection, in EventInput) (string, string, error) {
	client, err := s.outlookHTTPClient(ctx, conn)
	if err != nil {
		return "", "", err
	}
	body, _ := json.Marshal(buildOutlookPayload(in))
	endpoint := "https://graph.microsoft.com/v1.0/me/events"
	if conn.ExternalCalendarID != "" && conn.ExternalCalendarID != "primary" {
		endpoint = fmt.Sprintf("https://graph.microsoft.com/v1.0/me/calendars/%s/events", url.PathEscape(conn.ExternalCalendarID))
	}
	resp, err := client.Post(endpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", "", fmt.Errorf("outlook create failed (%d): %s", resp.StatusCode, string(raw))
	}
	var out outlookEvent
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", err
	}
	return out.ID, out.ChangeKey, nil
}

func (s *Service) pushOutlookUpdate(ctx context.Context, conn *Connection, externalID string, in EventInput) (string, error) {
	client, err := s.outlookHTTPClient(ctx, conn)
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(buildOutlookPayload(in))
	endpoint := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/events/%s", url.PathEscape(externalID))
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
		return "", fmt.Errorf("outlook update failed (%d): %s", resp.StatusCode, string(raw))
	}
	var out outlookEvent
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.ChangeKey, nil
}

func (s *Service) pushOutlookDelete(ctx context.Context, conn *Connection, externalID string) error {
	client, err := s.outlookHTTPClient(ctx, conn)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/events/%s", url.PathEscape(externalID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("outlook delete failed (%d): %s", resp.StatusCode, string(raw))
	}
	return nil
}
