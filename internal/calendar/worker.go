package calendar

import (
	"context"
	"log/slog"
	"time"
)

// StartSyncWorker polls enabled Google, Outlook, and .ics calendar connections periodically.
func (s *Service) StartSyncWorker(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	go func() {
		// Short initial delay on boot
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
		s.syncAllEnabled(ctx)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.syncAllEnabled(ctx)
			}
		}
	}()
}

func (s *Service) syncAllEnabled(ctx context.Context) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, member_id, '', provider, name,
		       account_email, external_calendar_id, ics_url,
		       access_token_enc, refresh_token_enc, token_expiry,
		       sync_cursor, color, read_only, enabled, last_synced_at, last_error
		FROM calendar_connections
		WHERE enabled = true
	`)
	if err != nil {
		slog.Error("calendar worker query failed", "err", err)
		return
	}
	var conns []Connection
	for rows.Next() {
		var c Connection
		if err := rows.Scan(
			&c.ID, &c.HouseholdID, &c.MemberID, &c.MemberName, &c.Provider, &c.Name,
			&c.AccountEmail, &c.ExternalCalendarID, &c.ICSURL,
			&c.AccessTokenEnc, &c.RefreshTokenEnc, &c.TokenExpiry,
			&c.SyncCursor, &c.Color, &c.ReadOnly, &c.Enabled, &c.LastSyncedAt, &c.LastError,
		); err == nil {
			conns = append(conns, c)
		}
	}
	rows.Close()

	for i := range conns {
		syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		if err := s.SyncConnection(syncCtx, &conns[i]); err != nil {
			slog.Warn("calendar sync failed", "provider", conns[i].Provider, "name", conns[i].Name, "err", err)
		}
		cancel()
	}
}
