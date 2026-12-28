package calendar

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"famframe/internal/netguard"
)

type parsedICSEvent struct {
	UID         string
	Summary     string
	Description string
	Location    string
	StartAt     time.Time
	EndAt       time.Time
	AllDay      bool
	RRule       string
}

func (s *Service) syncICS(ctx context.Context, conn *Connection) error {
	if _, err := netguard.ValidateOutboundURL(conn.ICSURL); err != nil {
		return fmt.Errorf("unsafe ics url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, conn.ICSURL, nil)
	if err != nil {
		return fmt.Errorf("build ics request: %w", err)
	}
	req.Header.Set("User-Agent", "FamFrame/1.0")

	client := netguard.NewSafeHTTPClient(20 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch ics feed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ics feed returned HTTP %d", resp.StatusCode)
	}

	events, err := ParseICS(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return fmt.Errorf("parse ics: %w", err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	seenUIDs := make([]string, 0, len(events))
	for _, ev := range events {
		if ev.UID == "" || ev.StartAt.IsZero() {
			continue
		}
		if !ev.EndAt.After(ev.StartAt) {
			if ev.AllDay {
				ev.EndAt = ev.StartAt.Add(24 * time.Hour)
			} else {
				ev.EndAt = ev.StartAt.Add(time.Hour)
			}
		}
		seenUIDs = append(seenUIDs, ev.UID)
		_, err := tx.Exec(ctx, `
			INSERT INTO calendar_events (
				household_id, connection_id, member_id, external_id,
				title, description, location, start_at, end_at, all_day, rrule, color
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
			ON CONFLICT (connection_id, external_id)
			WHERE connection_id IS NOT NULL AND external_id <> ''
			DO UPDATE SET
				title = EXCLUDED.title,
				description = EXCLUDED.description,
				location = EXCLUDED.location,
				start_at = EXCLUDED.start_at,
				end_at = EXCLUDED.end_at,
				all_day = EXCLUDED.all_day,
				rrule = EXCLUDED.rrule,
				updated_at = NOW()
		`, conn.HouseholdID, conn.ID, conn.MemberID, ev.UID,
			ev.Summary, ev.Description, ev.Location, ev.StartAt, ev.EndAt, ev.AllDay, ev.RRule, conn.Color)
		if err != nil {
			return fmt.Errorf("upsert ics event: %w", err)
		}
	}

	// Prune events that disappeared from the feed
	if len(seenUIDs) > 0 {
		_, err = tx.Exec(ctx, `
			DELETE FROM calendar_events
			WHERE connection_id = $1 AND NOT (external_id = ANY($2))
		`, conn.ID, seenUIDs)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM calendar_events WHERE connection_id = $1`, conn.ID)
	}
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// ParseICS parses VEVENT entries from an RFC 5545 iCalendar stream (Apple iCloud, Google, Outlook, etc.).
func ParseICS(r io.Reader) ([]parsedICSEvent, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)

	// Unfold RFC 5545 folded lines (leading space or tab continues previous line)
	var lines []string
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && len(lines) > 0 {
			lines[len(lines)-1] += line[1:]
		} else {
			lines = append(lines, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	var events []parsedICSEvent
	var cur *parsedICSEvent
	inAlarm := false

	for _, line := range lines {
		switch line {
		case "BEGIN:VEVENT":
			cur = &parsedICSEvent{}
			continue
		case "END:VEVENT":
			if cur != nil && cur.Summary != "" {
				events = append(events, *cur)
			}
			cur = nil
			continue
		case "BEGIN:VALARM":
			inAlarm = true
			continue
		case "END:VALARM":
			inAlarm = false
			continue
		}
		if cur == nil || inAlarm {
			continue
		}

		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		keyPart := line[:colon]
		val := line[colon+1:]

		propName, params := splitICSKey(keyPart)
		switch propName {
		case "UID":
			cur.UID = strings.TrimSpace(val)
		case "SUMMARY":
			cur.Summary = unescapeICSText(val)
		case "DESCRIPTION":
			cur.Description = unescapeICSText(val)
		case "LOCATION":
			cur.Location = unescapeICSText(val)
		case "RRULE":
			cur.RRule = strings.TrimSpace(val)
		case "DTSTART":
			if t, allDay, ok := parseICSTime(val, params); ok {
				cur.StartAt = t
				cur.AllDay = allDay
			}
		case "DTEND":
			if t, _, ok := parseICSTime(val, params); ok {
				cur.EndAt = t
			}
		}
	}
	return events, nil
}

func splitICSKey(raw string) (string, map[string]string) {
	parts := strings.Split(raw, ";")
	name := strings.ToUpper(strings.TrimSpace(parts[0]))
	params := make(map[string]string)
	for _, p := range parts[1:] {
		if eq := strings.IndexByte(p, '='); eq > 0 {
			params[strings.ToUpper(strings.TrimSpace(p[:eq]))] = strings.Trim(strings.TrimSpace(p[eq+1:]), `"`)
		}
	}
	return name, params
}

func parseICSTime(val string, params map[string]string) (time.Time, bool, bool) {
	val = strings.TrimSpace(val)
	if params["VALUE"] == "DATE" || len(val) == 8 {
		t, err := time.Parse("20060102", val)
		if err != nil {
			return time.Time{}, false, false
		}
		return t.UTC(), true, true
	}
	if strings.HasSuffix(val, "Z") {
		t, err := time.Parse("20060102T150405Z", val)
		if err != nil {
			return time.Time{}, false, false
		}
		return t.UTC(), false, true
	}
	loc := time.UTC
	if tzid := params["TZID"]; tzid != "" {
		if loaded, err := time.LoadLocation(tzid); err == nil {
			loc = loaded
		}
	}
	t, err := time.ParseInLocation("20060102T150405", val, loc)
	if err != nil {
		return time.Time{}, false, false
	}
	return t.UTC(), false, true
}

func unescapeICSText(s string) string {
	r := strings.NewReplacer(
		`\n`, "\n",
		`\N`, "\n",
		`\,`, ",",
		`\;`, ";",
		`\\`, `\`,
	)
	return r.Replace(s)
}
