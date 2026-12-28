package members

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Member struct {
	ID          string
	HouseholdID string
	UserID      *string
	Name        string
	Color       string
	AvatarEmoji string
	Role        string // "parent" | "kid"
	StarBalance int
	SortOrder   int
}

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) List(ctx context.Context, householdID string) ([]Member, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, user_id, name, color, avatar_emoji, role, star_balance, sort_order
		FROM family_members
		WHERE household_id = $1
		ORDER BY sort_order ASC, created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.HouseholdID, &m.UserID, &m.Name, &m.Color, &m.AvatarEmoji, &m.Role, &m.StarBalance, &m.SortOrder); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (s *Service) Create(ctx context.Context, householdID, name, color, emoji, role string) (*Member, error) {
	name = strings.TrimSpace(name)
	if color == "" {
		color = "#3B82F6"
	}
	if emoji == "" {
		emoji = "😊"
	}
	if role != "parent" && role != "kid" {
		role = "kid"
	}
	var m Member
	err := s.db.QueryRow(ctx, `
		INSERT INTO family_members (household_id, name, color, avatar_emoji, role, sort_order)
		VALUES ($1, $2, $3, $4, $5, COALESCE((SELECT MAX(sort_order)+1 FROM family_members WHERE household_id = $1), 0))
		RETURNING id, household_id, user_id, name, color, avatar_emoji, role, star_balance, sort_order
	`, householdID, name, color, emoji, role).Scan(
		&m.ID, &m.HouseholdID, &m.UserID, &m.Name, &m.Color, &m.AvatarEmoji, &m.Role, &m.StarBalance, &m.SortOrder,
	)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Service) Update(ctx context.Context, householdID, memberID, name, color, emoji, role string) error {
	name = strings.TrimSpace(name)
	_, err := s.db.Exec(ctx, `
		UPDATE family_members
		SET name = $1, color = $2, avatar_emoji = $3, role = $4
		WHERE id = $5 AND household_id = $6
	`, name, color, emoji, role, memberID, householdID)
	return err
}

func (s *Service) Delete(ctx context.Context, householdID, memberID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM family_members WHERE id = $1 AND household_id = $2`, memberID, householdID)
	return err
}
