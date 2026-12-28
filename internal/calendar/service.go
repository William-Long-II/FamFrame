package calendar

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"famframe/internal/config"
	"famframe/internal/crypto"
	"famframe/internal/sse"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/teambition/rrule-go"
)

type Service struct {
	db      *pgxpool.Pool
	cfg     *config.Config
	broker  *sse.Broker
	pending *pendingStore
}

func NewService(db *pgxpool.Pool, cfg *config.Config, broker *sse.Broker) *Service {
	return &Service{db: db, cfg: cfg, broker: broker, pending: newPendingStore()}
}

func (s *Service) GetPendingOAuth(token, householdID string) *PendingOAuth {
	return s.pending.Get(token, householdID)
}

func (s *Service) FinalizePendingOAuth(ctx context.Context, householdID, pendingToken string, selections []CalendarSelection) (int, error) {
	pend := s.pending.Get(pendingToken, householdID)
	if pend == nil {
		return 0, errors.New("calendar selection session expired — please connect again")
	}
	if len(selections) == 0 {
		return 0, errors.New("please select at least one calendar to sync")
	}

	var created []*Connection
	for _, sel := range selections {
		if sel.ExternalCalendarID == "" {
			continue
		}
		name := strings.TrimSpace(sel.Name)
		if name == "" {
			name = pend.AccountEmail
		}
		color := sel.Color
		if color == "" {
			if pend.Provider == "google" {
				color = "#4285F4"
			} else {
				color = "#0078D4"
			}
		}

		var id string
		err := s.db.QueryRow(ctx, `
			INSERT INTO calendar_connections (
				household_id, member_id, provider, name, account_email,
				external_calendar_id, access_token_enc, refresh_token_enc,
				token_expiry, color, read_only, enabled
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, true)
			RETURNING id
		`, householdID, sel.MemberID, pend.Provider, name, pend.AccountEmail,
			sel.ExternalCalendarID, pend.AccessTokenEnc, pend.RefreshTokenEnc,
			pend.TokenExpiry, color, sel.ReadOnly).Scan(&id)
		if err != nil {
			return len(created), err
		}
		if conn, err := s.GetConnection(ctx, householdID, id); err == nil {
			created = append(created, conn)
		}
	}

	s.pending.Delete(pendingToken)

	// Trigger initial sync for each selected calendar asynchronously
	for _, conn := range created {
		c := conn
		go func() {
			syncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = s.SyncConnection(syncCtx, c)
		}()
	}

	return len(created), nil
}

func (s *Service) ListConnections(ctx context.Context, householdID string) ([]Connection, error) {
	rows, err := s.db.Query(ctx, `
		SELECT c.id, c.household_id, c.member_id, COALESCE(m.name, ''), c.provider, c.name,
		       c.account_email, c.external_calendar_id, c.ics_url,
		       c.access_token_enc, c.refresh_token_enc, c.token_expiry,
		       c.sync_cursor, c.color, c.read_only, c.enabled, c.last_synced_at, c.last_error
		FROM calendar_connections c
		LEFT JOIN family_members m ON m.id = c.member_id
		WHERE c.household_id = $1
		ORDER BY c.created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Connection
	for rows.Next() {
		var c Connection
		if err := rows.Scan(
			&c.ID, &c.HouseholdID, &c.MemberID, &c.MemberName, &c.Provider, &c.Name,
			&c.AccountEmail, &c.ExternalCalendarID, &c.ICSURL,
			&c.AccessTokenEnc, &c.RefreshTokenEnc, &c.TokenExpiry,
			&c.SyncCursor, &c.Color, &c.ReadOnly, &c.Enabled, &c.LastSyncedAt, &c.LastError,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) GetConnection(ctx context.Context, householdID, connID string) (*Connection, error) {
	var c Connection
	err := s.db.QueryRow(ctx, `
		SELECT c.id, c.household_id, c.member_id, COALESCE(m.name, ''), c.provider, c.name,
		       c.account_email, c.external_calendar_id, c.ics_url,
		       c.access_token_enc, c.refresh_token_enc, c.token_expiry,
		       c.sync_cursor, c.color, c.read_only, c.enabled, c.last_synced_at, c.last_error
		FROM calendar_connections c
		LEFT JOIN family_members m ON m.id = c.member_id
		WHERE c.id = $1 AND c.household_id = $2
	`, connID, householdID).Scan(
		&c.ID, &c.HouseholdID, &c.MemberID, &c.MemberName, &c.Provider, &c.Name,
		&c.AccountEmail, &c.ExternalCalendarID, &c.ICSURL,
		&c.AccessTokenEnc, &c.RefreshTokenEnc, &c.TokenExpiry,
		&c.SyncCursor, &c.Color, &c.ReadOnly, &c.Enabled, &c.LastSyncedAt, &c.LastError,
	)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Service) AddICSConnection(ctx context.Context, householdID string, memberID *string, name, icsURL, color string) (*Connection, error) {
	name = strings.TrimSpace(name)
	icsURL = strings.TrimSpace(icsURL)
	if strings.HasPrefix(icsURL, "webcal://") {
		icsURL = "https://" + strings.TrimPrefix(icsURL, "webcal://")
	}
	if name == "" || icsURL == "" {
		return nil, errors.New("calendar name and .ics URL are required")
	}
	if color == "" {
		color = "#6366F1"
	}

	var id string
	err := s.db.QueryRow(ctx, `
		INSERT INTO calendar_connections (household_id, member_id, provider, name, ics_url, color, read_only, enabled)
		VALUES ($1, $2, 'ics', $3, $4, $5, true, true)
		RETURNING id
	`, householdID, memberID, name, icsURL, color).Scan(&id)
	if err != nil {
		return nil, err
	}
	conn, err := s.GetConnection(ctx, householdID, id)
	if err != nil {
		return nil, err
	}
	// Run an immediate initial sync asynchronously
	go func() {
		syncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = s.SyncConnection(syncCtx, conn)
	}()
	return conn, nil
}

func (s *Service) DeleteConnection(ctx context.Context, householdID, connID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM calendar_connections WHERE id = $1 AND household_id = $2`, connID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "calendar", "refresh")
	}
	return err
}

func (s *Service) UpdateConnectionMeta(ctx context.Context, householdID, connID string, memberID *string, color string, enabled bool) error {
	if color == "" {
		color = "#3B82F6"
	}
	_, err := s.db.Exec(ctx, `
		UPDATE calendar_connections
		SET member_id = $1, color = $2, enabled = $3
		WHERE id = $4 AND household_id = $5
	`, memberID, color, enabled, connID, householdID)
	if err != nil {
		return err
	}
	// Propagate updated member/color onto synced events from this connection
	_, _ = s.db.Exec(ctx, `
		UPDATE calendar_events
		SET member_id = $1, color = $2
		WHERE connection_id = $3 AND household_id = $4
	`, memberID, color, connID, householdID)
	if s.broker != nil {
		s.broker.Publish(householdID, "calendar", "refresh")
	}
	return nil
}

// ListRemoteCalendars lists available calendars on a connected Google or Outlook account.
func (s *Service) ListRemoteCalendars(ctx context.Context, householdID, connID string) ([]RemoteCalendar, error) {
	conn, err := s.GetConnection(ctx, householdID, connID)
	if err != nil {
		return nil, err
	}
	switch conn.Provider {
	case "google":
		return s.ListGoogleCalendars(ctx, conn)
	case "outlook":
		return s.ListOutlookCalendars(ctx, conn)
	default:
		return nil, errors.New("sub-calendar selection is only available for Google and Outlook connections")
	}
}

// AddSubCalendar clones OAuth credentials from an existing Google/Outlook connection to sync an additional calendar
// (such as a shared "Family" calendar or kids sports calendar) without signing in again.
func (s *Service) AddSubCalendar(ctx context.Context, householdID, sourceConnID, externalCalID, calName string, memberID *string, color string, readOnly bool) (*Connection, error) {
	src, err := s.GetConnection(ctx, householdID, sourceConnID)
	if err != nil {
		return nil, err
	}
	if src.Provider != "google" && src.Provider != "outlook" {
		return nil, errors.New("source connection is not Google or Outlook")
	}
	calName = strings.TrimSpace(calName)
	if calName == "" || externalCalID == "" {
		return nil, errors.New("calendar selection is required")
	}
	if color == "" {
		color = src.Color
	}

	var id string
	err = s.db.QueryRow(ctx, `
		INSERT INTO calendar_connections (
			household_id, member_id, provider, name, account_email,
			external_calendar_id, access_token_enc, refresh_token_enc,
			token_expiry, color, read_only, enabled
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, true)
		RETURNING id
	`, householdID, memberID, src.Provider, calName, src.AccountEmail,
		externalCalID, src.AccessTokenEnc, src.RefreshTokenEnc,
		src.TokenExpiry, color, readOnly).Scan(&id)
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

// ListEvents returns events overlapping [rangeStart, rangeEnd), expanding RRULE recurrences.
func (s *Service) ListEvents(ctx context.Context, householdID string, rangeStart, rangeEnd time.Time, memberFilter string) ([]Event, error) {
	rows, err := s.db.Query(ctx, `
		SELECT e.id, e.household_id, e.connection_id, COALESCE(c.provider, ''),
		       COALESCE(e.member_id, c.member_id),
		       COALESCE(m.name, ''), COALESCE(m.avatar_emoji, ''),
		       e.external_id, e.etag, e.title, e.description, e.location,
		       e.start_at, e.end_at, e.all_day, e.rrule,
		       COALESCE(NULLIF(e.color, ''), m.color, c.color, '#E07A5F'),
		       COALESCE(c.read_only, false)
		FROM calendar_events e
		LEFT JOIN calendar_connections c ON c.id = e.connection_id
		LEFT JOIN family_members m ON m.id = COALESCE(e.member_id, c.member_id)
		WHERE e.household_id = $1
		  AND (c.id IS NULL OR c.enabled = true)
		  AND (
		        (e.rrule = '' AND e.start_at < $3 AND e.end_at > $2)
		     OR (e.rrule <> '' AND e.start_at < $3)
		  )
		ORDER BY e.start_at ASC
	`, householdID, rangeStart, rangeEnd)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(
			&e.ID, &e.HouseholdID, &e.ConnectionID, &e.Provider,
			&e.MemberID, &e.MemberName, &e.MemberEmoji,
			&e.ExternalID, &e.ETag, &e.Title, &e.Description, &e.Location,
			&e.StartAt, &e.EndAt, &e.AllDay, &e.RRule, &e.Color, &e.ReadOnly,
		); err != nil {
			return nil, err
		}

		if memberFilter != "" {
			if e.MemberID == nil || *e.MemberID != memberFilter {
				continue
			}
		}

		if e.RRule == "" {
			result = append(result, e)
			continue
		}

		// Expand recurring events cleanly within [rangeStart, rangeEnd)
		expanded := expandRecurringEvent(e, rangeStart, rangeEnd)
		result = append(result, expanded...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].StartAt.Equal(result[j].StartAt) {
			return result[i].Title < result[j].Title
		}
		return result[i].StartAt.Before(result[j].StartAt)
	})
	return result, nil
}

func expandRecurringEvent(e Event, rangeStart, rangeEnd time.Time) []Event {
	ruleStr := strings.TrimPrefix(strings.TrimSpace(e.RRule), "RRULE:")
	opt, err := rrule.StrToROption(ruleStr)
	if err != nil {
		if e.StartAt.Before(rangeEnd) && e.EndAt.After(rangeStart) {
			return []Event{e}
		}
		return nil
	}
	opt.Dtstart = e.StartAt
	rule, err := rrule.NewRRule(*opt)
	if err != nil {
		return []Event{e}
	}
	dur := e.EndAt.Sub(e.StartAt)
	if dur <= 0 {
		dur = time.Hour
	}
	instances := rule.Between(rangeStart.Add(-dur), rangeEnd, true)
	out := make([]Event, 0, len(instances))
	for _, start := range instances {
		occ := e
		occ.StartAt = start
		occ.EndAt = start.Add(dur)
		if occ.StartAt.Before(rangeEnd) && occ.EndAt.After(rangeStart) {
			out = append(out, occ)
		}
	}
	return out
}

func (s *Service) GetEvent(ctx context.Context, householdID, eventID string) (*Event, error) {
	var e Event
	err := s.db.QueryRow(ctx, `
		SELECT e.id, e.household_id, e.connection_id, COALESCE(c.provider, ''),
		       COALESCE(e.member_id, c.member_id),
		       COALESCE(m.name, ''), COALESCE(m.avatar_emoji, ''),
		       e.external_id, e.etag, e.title, e.description, e.location,
		       e.start_at, e.end_at, e.all_day, e.rrule,
		       COALESCE(NULLIF(e.color, ''), m.color, c.color, '#E07A5F'),
		       COALESCE(c.read_only, false)
		FROM calendar_events e
		LEFT JOIN calendar_connections c ON c.id = e.connection_id
		LEFT JOIN family_members m ON m.id = COALESCE(e.member_id, c.member_id)
		WHERE e.id = $1 AND e.household_id = $2
	`, eventID, householdID).Scan(
		&e.ID, &e.HouseholdID, &e.ConnectionID, &e.Provider,
		&e.MemberID, &e.MemberName, &e.MemberEmoji,
		&e.ExternalID, &e.ETag, &e.Title, &e.Description, &e.Location,
		&e.StartAt, &e.EndAt, &e.AllDay, &e.RRule, &e.Color, &e.ReadOnly,
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// CreateEvent creates a local event and pushes it to Google/Outlook when attached to a two-way connection.
func (s *Service) CreateEvent(ctx context.Context, householdID string, in EventInput) (*Event, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return nil, errors.New("event title is required")
	}
	if !in.EndAt.After(in.StartAt) {
		if in.AllDay {
			in.EndAt = in.StartAt.Add(24 * time.Hour)
		} else {
			in.EndAt = in.StartAt.Add(time.Hour)
		}
	}

	var externalID, etag string
	if in.ConnectionID != nil && *in.ConnectionID != "" {
		conn, err := s.GetConnection(ctx, householdID, *in.ConnectionID)
		if err != nil {
			return nil, fmt.Errorf("load connection: %w", err)
		}
		if conn.ReadOnly {
			return nil, errors.New("cannot create events on a read-only calendar feed")
		}
		switch conn.Provider {
		case "google":
			extID, tag, err := s.pushGoogleCreate(ctx, conn, in)
			if err != nil {
				return nil, fmt.Errorf("sync create to Google Calendar: %w", err)
			}
			externalID, etag = extID, tag
		case "outlook":
			extID, tag, err := s.pushOutlookCreate(ctx, conn, in)
			if err != nil {
				return nil, fmt.Errorf("sync create to Outlook Calendar: %w", err)
			}
			externalID, etag = extID, tag
		}
	}

	var id string
	err := s.db.QueryRow(ctx, `
		INSERT INTO calendar_events (
			household_id, connection_id, member_id, external_id, etag,
			title, description, location, start_at, end_at, all_day, rrule, color
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id
	`, householdID, in.ConnectionID, in.MemberID, externalID, etag,
		in.Title, in.Description, in.Location, in.StartAt, in.EndAt, in.AllDay, in.RRule, in.Color).Scan(&id)
	if err != nil {
		return nil, err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "calendar", "refresh")
	}
	return s.GetEvent(ctx, householdID, id)
}

// UpdateEvent updates an event locally and pushes changes to Google/Outlook if synced.
func (s *Service) UpdateEvent(ctx context.Context, householdID, eventID string, in EventInput) (*Event, error) {
	existing, err := s.GetEvent(ctx, householdID, eventID)
	if err != nil {
		return nil, err
	}
	if existing.ReadOnly {
		return nil, errors.New("events from read-only .ics feeds cannot be edited")
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return nil, errors.New("event title is required")
	}
	if !in.EndAt.After(in.StartAt) {
		if in.AllDay {
			in.EndAt = in.StartAt.Add(24 * time.Hour)
		} else {
			in.EndAt = in.StartAt.Add(time.Hour)
		}
	}

	etag := existing.ETag
	if existing.ConnectionID != nil && existing.ExternalID != "" {
		conn, err := s.GetConnection(ctx, householdID, *existing.ConnectionID)
		if err == nil {
			switch conn.Provider {
			case "google":
				if newTag, err := s.pushGoogleUpdate(ctx, conn, existing.ExternalID, in); err != nil {
					return nil, fmt.Errorf("sync update to Google Calendar: %w", err)
				} else if newTag != "" {
					etag = newTag
				}
			case "outlook":
				if newTag, err := s.pushOutlookUpdate(ctx, conn, existing.ExternalID, in); err != nil {
					return nil, fmt.Errorf("sync update to Outlook Calendar: %w", err)
				} else if newTag != "" {
					etag = newTag
				}
			}
		}
	}

	_, err = s.db.Exec(ctx, `
		UPDATE calendar_events
		SET member_id = $1, title = $2, description = $3, location = $4,
		    start_at = $5, end_at = $6, all_day = $7, rrule = $8, color = $9,
		    etag = $10, updated_at = NOW()
		WHERE id = $11 AND household_id = $12
	`, in.MemberID, in.Title, in.Description, in.Location,
		in.StartAt, in.EndAt, in.AllDay, in.RRule, in.Color, etag, eventID, householdID)
	if err != nil {
		return nil, err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "calendar", "refresh")
	}
	return s.GetEvent(ctx, householdID, eventID)
}

// DeleteEvent removes an event locally and deletes it on Google/Outlook if synced.
func (s *Service) DeleteEvent(ctx context.Context, householdID, eventID string) error {
	existing, err := s.GetEvent(ctx, householdID, eventID)
	if err != nil {
		return err
	}
	if existing.ReadOnly {
		return errors.New("events from read-only .ics feeds cannot be deleted")
	}
	if existing.ConnectionID != nil && existing.ExternalID != "" {
		conn, err := s.GetConnection(ctx, householdID, *existing.ConnectionID)
		if err == nil {
			switch conn.Provider {
			case "google":
				if err := s.pushGoogleDelete(ctx, conn, existing.ExternalID); err != nil {
					return fmt.Errorf("sync delete to Google Calendar: %w", err)
				}
			case "outlook":
				if err := s.pushOutlookDelete(ctx, conn, existing.ExternalID); err != nil {
					return fmt.Errorf("sync delete to Outlook Calendar: %w", err)
				}
			}
		}
	}

	_, err = s.db.Exec(ctx, `DELETE FROM calendar_events WHERE id = $1 AND household_id = $2`, eventID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "calendar", "refresh")
	}
	return err
}

// NextUp returns the next upcoming event for the screensaver overlay.
func (s *Service) NextUp(ctx context.Context, householdID string) *Event {
	now := time.Now()
	events, err := s.ListEvents(ctx, householdID, now, now.Add(48*time.Hour), "")
	if err != nil || len(events) == 0 {
		return nil
	}
	return &events[0]
}

// SyncConnection runs a pull sync for Google, Outlook, or ICS.
func (s *Service) SyncConnection(ctx context.Context, conn *Connection) error {
	var err error
	switch conn.Provider {
	case "ics":
		err = s.syncICS(ctx, conn)
	case "google":
		err = s.syncGoogle(ctx, conn)
	case "outlook":
		err = s.syncOutlook(ctx, conn)
	default:
		return fmt.Errorf("unknown provider %q", conn.Provider)
	}

	if err != nil {
		_, _ = s.db.Exec(ctx, `UPDATE calendar_connections SET last_error = $1 WHERE id = $2`, err.Error(), conn.ID)
		return err
	}
	_, _ = s.db.Exec(ctx, `UPDATE calendar_connections SET last_synced_at = NOW(), last_error = '' WHERE id = $1`, conn.ID)
	if s.broker != nil {
		s.broker.Publish(conn.HouseholdID, "calendar", "refresh")
	}
	return nil
}

func (s *Service) encryptToken(plain string) ([]byte, error) {
	if plain == "" {
		return nil, nil
	}
	return crypto.Encrypt(s.cfg.EncryptionKey, []byte(plain))
}

func (s *Service) decryptToken(enc []byte) (string, error) {
	if len(enc) == 0 {
		return "", nil
	}
	plain, err := crypto.Decrypt(s.cfg.EncryptionKey, enc)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Service) saveTokens(ctx context.Context, connID, accessToken, refreshToken string, expiry time.Time) error {
	accEnc, err := s.encryptToken(accessToken)
	if err != nil {
		return err
	}
	var refEnc []byte
	if refreshToken != "" {
		refEnc, err = s.encryptToken(refreshToken)
		if err != nil {
			return err
		}
		_, err = s.db.Exec(ctx, `
			UPDATE calendar_connections
			SET access_token_enc = $1, refresh_token_enc = $2, token_expiry = $3
			WHERE id = $4
		`, accEnc, refEnc, expiry, connID)
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE calendar_connections
		SET access_token_enc = $1, token_expiry = $2
		WHERE id = $3
	`, accEnc, expiry, connID)
	return err
}
