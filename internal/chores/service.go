package chores

import (
	"context"
	"errors"
	"strings"
	"time"

	"famframe/internal/sse"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Chore struct {
	ID          string
	HouseholdID string
	MemberID    string
	Title       string
	Icon        string
	TimeOfDay   string // "morning", "afternoon", "evening", "anytime"
	Stars       int
	Recurrence  string // "daily", "weekdays", "weekends", "weekly", "once"
	DaysOfWeek  []int16
	DueDate     *time.Time
	Completed   bool
}

type Reward struct {
	ID          string
	HouseholdID string
	Title       string
	Description string
	Icon        string
	StarCost    int
}

type Redemption struct {
	ID          string
	MemberID    string
	MemberName  string
	MemberEmoji string
	RewardTitle string
	StarsSpent  int
	Kind        string // "redeem", "bonus", "deduct"
	RedeemedAt  time.Time
}

type Service struct {
	db     *pgxpool.Pool
	broker *sse.Broker
}

func NewService(db *pgxpool.Pool, broker *sse.Broker) *Service {
	return &Service{db: db, broker: broker}
}

func (s *Service) ListForDate(ctx context.Context, householdID string, date time.Time) ([]Chore, error) {
	dateStr := date.Format("2006-01-02")
	dow := int16(date.Weekday())

	rows, err := s.db.Query(ctx, `
		SELECT c.id, c.household_id, c.member_id, c.title, c.icon, c.time_of_day,
		       c.stars, c.recurrence, c.days_of_week, c.due_date,
		       (cc.id IS NOT NULL) AS completed
		FROM chores c
		LEFT JOIN chore_completions cc
		  ON cc.chore_id = c.id AND cc.completed_date = $2::date
		WHERE c.household_id = $1 AND c.active = true
		ORDER BY
			CASE c.time_of_day
				WHEN 'morning' THEN 1
				WHEN 'afternoon' THEN 2
				WHEN 'evening' THEN 3
				ELSE 4
			END,
			c.sort_order ASC, c.created_at ASC
	`, householdID, dateStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Chore
	for rows.Next() {
		var c Chore
		if err := rows.Scan(
			&c.ID, &c.HouseholdID, &c.MemberID, &c.Title, &c.Icon, &c.TimeOfDay,
			&c.Stars, &c.Recurrence, &c.DaysOfWeek, &c.DueDate, &c.Completed,
		); err != nil {
			return nil, err
		}
		if matchesDate(c, dateStr, dow) {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func matchesDate(c Chore, dateStr string, dow int16) bool {
	switch c.Recurrence {
	case "daily":
		return true
	case "weekdays":
		return dow >= 1 && dow <= 5
	case "weekends":
		return dow == 0 || dow == 6
	case "once":
		if c.DueDate == nil {
			return true
		}
		return c.DueDate.Format("2006-01-02") == dateStr
	case "weekly":
		for _, d := range c.DaysOfWeek {
			if d == dow {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func (s *Service) Create(ctx context.Context, householdID, memberID, title, icon, timeOfDay, recurrence string, stars int, days []int16, dueDate *time.Time) error {
	title = strings.TrimSpace(title)
	if title == "" || memberID == "" {
		return errors.New("chore title and family member are required")
	}
	if icon == "" {
		icon = "✨"
	}
	if stars < 0 {
		stars = 0
	}
	if len(days) == 0 {
		days = []int16{0, 1, 2, 3, 4, 5, 6}
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO chores (household_id, member_id, title, icon, time_of_day, stars, recurrence, days_of_week, due_date)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, householdID, memberID, title, icon, timeOfDay, stars, recurrence, days, dueDate)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

func (s *Service) Update(ctx context.Context, householdID, choreID, memberID, title, icon, timeOfDay, recurrence string, stars int, days []int16, dueDate *time.Time) error {
	title = strings.TrimSpace(title)
	if title == "" || memberID == "" {
		return errors.New("chore title and family member are required")
	}
	if icon == "" {
		icon = "✨"
	}
	if stars < 0 {
		stars = 0
	}
	if len(days) == 0 {
		days = []int16{0, 1, 2, 3, 4, 5, 6}
	}
	_, err := s.db.Exec(ctx, `
		UPDATE chores
		SET member_id = $1, title = $2, icon = $3, time_of_day = $4,
		    stars = $5, recurrence = $6, days_of_week = $7, due_date = $8
		WHERE id = $9 AND household_id = $10
	`, memberID, title, icon, timeOfDay, stars, recurrence, days, dueDate, choreID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

func (s *Service) Delete(ctx context.Context, householdID, choreID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM chores WHERE id = $1 AND household_id = $2`, choreID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

// ToggleCompletion atomically marks or unmarks a chore for a date and updates the member's star balance.
func (s *Service) ToggleCompletion(ctx context.Context, householdID, choreID string, date time.Time) (bool, int, error) {
	dateStr := date.Format("2006-01-02")
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback(ctx)

	var memberID string
	var stars int
	err = tx.QueryRow(ctx, `
		SELECT member_id, stars FROM chores WHERE id = $1 AND household_id = $2
	`, choreID, householdID).Scan(&memberID, &stars)
	if err != nil {
		return false, 0, err
	}

	var existingID string
	var awarded int
	err = tx.QueryRow(ctx, `
		SELECT id, stars_awarded FROM chore_completions
		WHERE chore_id = $1 AND completed_date = $2::date
	`, choreID, dateStr).Scan(&existingID, &awarded)

	var nowCompleted bool
	var newBalance int

	if err == nil {
		// Uncomplete and refund stars
		if _, err := tx.Exec(ctx, `DELETE FROM chore_completions WHERE id = $1`, existingID); err != nil {
			return false, 0, err
		}
		if err := tx.QueryRow(ctx, `
			UPDATE family_members
			SET star_balance = GREATEST(0, star_balance - $1)
			WHERE id = $2
			RETURNING star_balance
		`, awarded, memberID).Scan(&newBalance); err != nil {
			return false, 0, err
		}
		nowCompleted = false
	} else if errors.Is(err, pgx.ErrNoRows) {
		// Complete and award stars
		if _, err := tx.Exec(ctx, `
			INSERT INTO chore_completions (chore_id, member_id, completed_date, stars_awarded)
			VALUES ($1, $2, $3::date, $4)
		`, choreID, memberID, dateStr, stars); err != nil {
			return false, 0, err
		}
		if err := tx.QueryRow(ctx, `
			UPDATE family_members
			SET star_balance = star_balance + $1
			WHERE id = $2
			RETURNING star_balance
		`, stars, memberID).Scan(&newBalance); err != nil {
			return false, 0, err
		}
		nowCompleted = true
	} else {
		return false, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, 0, err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return nowCompleted, newBalance, nil
}

func (s *Service) ListRewards(ctx context.Context, householdID string) ([]Reward, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, title, description, icon, star_cost
		FROM rewards
		WHERE household_id = $1 AND active = true
		ORDER BY star_cost ASC, created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Reward
	for rows.Next() {
		var r Reward
		if err := rows.Scan(&r.ID, &r.HouseholdID, &r.Title, &r.Description, &r.Icon, &r.StarCost); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (s *Service) CreateReward(ctx context.Context, householdID, title, description, icon string, starCost int) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("reward title is required")
	}
	if icon == "" {
		icon = "🎁"
	}
	if starCost < 1 {
		starCost = 1
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO rewards (household_id, title, description, icon, star_cost)
		VALUES ($1, $2, $3, $4, $5)
	`, householdID, title, strings.TrimSpace(description), icon, starCost)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

func (s *Service) UpdateReward(ctx context.Context, householdID, rewardID, title, description, icon string, starCost int) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("reward title is required")
	}
	if icon == "" {
		icon = "🎁"
	}
	if starCost < 1 {
		starCost = 1
	}
	_, err := s.db.Exec(ctx, `
		UPDATE rewards
		SET title = $1, description = $2, icon = $3, star_cost = $4
		WHERE id = $5 AND household_id = $6
	`, title, strings.TrimSpace(description), icon, starCost, rewardID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

func (s *Service) AdjustStars(ctx context.Context, householdID, memberID string, delta int, reason string) error {
	if delta == 0 {
		return errors.New("adjustment amount must be non-zero")
	}
	reason = strings.TrimSpace(reason)
	kind := "bonus"
	amount := delta
	if delta < 0 {
		kind = "deduct"
		amount = -delta
	}
	if reason == "" {
		if kind == "bonus" {
			reason = "Parent bonus"
		} else {
			reason = "Parent adjustment"
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		UPDATE family_members
		SET star_balance = GREATEST(0, star_balance + $1)
		WHERE id = $2 AND household_id = $3
	`, delta, memberID, householdID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO reward_redemptions (household_id, member_id, reward_title, stars_spent, kind)
		VALUES ($1, $2, $3, $4, $5)
	`, householdID, memberID, reason, amount, kind); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return nil
}

func (s *Service) DeleteReward(ctx context.Context, householdID, rewardID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM rewards WHERE id = $1 AND household_id = $2`, rewardID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

func (s *Service) RedeemReward(ctx context.Context, householdID, rewardID, memberID string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var title string
	var cost int
	err = tx.QueryRow(ctx, `SELECT title, star_cost FROM rewards WHERE id = $1 AND household_id = $2`, rewardID, householdID).Scan(&title, &cost)
	if err != nil {
		return err
	}

	var balance int
	err = tx.QueryRow(ctx, `SELECT star_balance FROM family_members WHERE id = $1 AND household_id = $2 FOR UPDATE`, memberID, householdID).Scan(&balance)
	if err != nil {
		return err
	}
	if balance < cost {
		return errors.New("not enough stars yet")
	}

	if _, err := tx.Exec(ctx, `UPDATE family_members SET star_balance = star_balance - $1 WHERE id = $2`, cost, memberID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO reward_redemptions (household_id, reward_id, member_id, reward_title, stars_spent)
		VALUES ($1, $2, $3, $4, $5)
	`, householdID, rewardID, memberID, title, cost); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return nil
}

func (s *Service) ListRedemptions(ctx context.Context, householdID string, limit int) ([]Redemption, error) {
	if limit <= 0 {
		limit = 15
	}
	rows, err := s.db.Query(ctx, `
		SELECT r.id, r.member_id, m.name, m.avatar_emoji, r.reward_title, r.stars_spent, COALESCE(r.kind, 'redeem'), r.redeemed_at
		FROM reward_redemptions r
		JOIN family_members m ON m.id = r.member_id
		WHERE r.household_id = $1
		ORDER BY r.redeemed_at DESC
		LIMIT $2
	`, householdID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Redemption
	for rows.Next() {
		var item Redemption
		if err := rows.Scan(&item.ID, &item.MemberID, &item.MemberName, &item.MemberEmoji, &item.RewardTitle, &item.StarsSpent, &item.Kind, &item.RedeemedAt); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}
