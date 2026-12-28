package notes

import (
	"context"
	"errors"
	"strings"
	"time"

	"famframe/internal/sse"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Note struct {
	ID          string
	HouseholdID string
	Kind        string // "note" or "countdown"
	Title       string
	Body        string
	Icon        string
	Color       string
	TargetDate  *time.Time
	CreatedAt   time.Time
}

type Service struct {
	db     *pgxpool.Pool
	broker *sse.Broker
}

func NewService(db *pgxpool.Pool, broker *sse.Broker) *Service {
	return &Service{db: db, broker: broker}
}

func (s *Service) List(ctx context.Context, householdID string) ([]Note, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, kind, title, body, icon, color, target_date, created_at
		FROM family_notes
		WHERE household_id = $1
		ORDER BY CASE WHEN kind = 'countdown' THEN 0 ELSE 1 END, target_date ASC NULLS LAST, created_at DESC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Note
	for rows.Next() {
		var n Note
		if err := rows.Scan(&n.ID, &n.HouseholdID, &n.Kind, &n.Title, &n.Body, &n.Icon, &n.Color, &n.TargetDate, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, householdID, kind, title, body, icon, color string, targetDate *time.Time) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("title is required")
	}
	if kind != "countdown" {
		kind = "note"
	}
	if kind == "countdown" && targetDate == nil {
		return errors.New("countdown date is required")
	}
	icon = strings.TrimSpace(icon)
	if icon == "" {
		if kind == "countdown" {
			icon = "🎉"
		} else {
			icon = "📌"
		}
	}
	color = strings.TrimSpace(color)
	if color == "" {
		color = "#F59E0B"
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO family_notes (household_id, kind, title, body, icon, color, target_date)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, householdID, kind, title, strings.TrimSpace(body), icon, color, targetDate)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "notes", "refresh")
	}
	return err
}

func (s *Service) Delete(ctx context.Context, householdID, noteID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM family_notes WHERE id = $1 AND household_id = $2`, noteID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "notes", "refresh")
	}
	return err
}

// DaysUntil returns whole calendar days from today (in loc) to targetDate.
func DaysUntil(target time.Time, now time.Time) int {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	goal := time.Date(target.Year(), target.Month(), target.Day(), 0, 0, 0, 0, time.UTC)
	return int(goal.Sub(today).Hours() / 24)
}
