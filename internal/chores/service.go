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
	ID             string
	HouseholdID    string
	Title          string
	Description    string
	Icon           string
	StarCost       int
	MaxRedemptions int    // 0 = unlimited
	ResetPeriod    string // "unlimited", "daily", "weekly", "monthly", "one_time"
	LimitScope     string // "household", "member"
	UsedInPeriod   int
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

func (s *Service) CountActive(ctx context.Context, householdID string) int {
	var n int
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM chores WHERE household_id = $1 AND active = true`, householdID).Scan(&n)
	return n
}

// SeedStarters creates a friendly set of daily chores for each kid and sample household rewards
// during first-time onboarding if the household doesn't have any chores yet.
func (s *Service) SeedStarters(ctx context.Context, householdID string, memberIDs []string) (int, error) {
	if len(memberIDs) == 0 || s.CountActive(ctx, householdID) > 0 {
		return 0, nil
	}
	starters := []struct {
		title, icon, tod string
		stars            int
	}{
		{"Make Your Bed", "🛏️", "morning", 1},
		{"Brush Teeth", "🪥", "morning", 1},
		{"Tidy Up Room", "🧹", "evening", 2},
	}
	created := 0
	for _, mid := range memberIDs {
		for _, st := range starters {
			if err := s.Create(ctx, householdID, mid, st.title, st.icon, st.tod, "daily", st.stars, nil, nil); err == nil {
				created++
			}
		}
	}

	var rewardCnt int
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM rewards WHERE household_id = $1 AND active = true`, householdID).Scan(&rewardCnt)
	if rewardCnt == 0 {
		_ = s.CreateReward(ctx, householdID, "Pick Friday Night Movie", "Choose the movie for family movie night", "🎬", 10, 1, "weekly", "household")
		_ = s.CreateReward(ctx, householdID, "30 Min Extra Screen Time", "Bonus tablet, gaming, or TV time", "🎮", 8, 1, "daily", "member")
		_ = s.CreateReward(ctx, householdID, "Ice Cream Outing", "Trip to your favorite ice cream shop", "🍦", 25, 0, "unlimited", "household")
	}
	return created, nil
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

func normalizeRewardLimit(maxRedemptions int, resetPeriod, limitScope string) (int, string, string) {
	switch resetPeriod {
	case "daily", "weekly", "monthly", "one_time":
	default:
		resetPeriod = "unlimited"
	}
	if resetPeriod == "unlimited" {
		maxRedemptions = 0
	} else if maxRedemptions < 1 {
		maxRedemptions = 1
	}
	if limitScope != "member" {
		limitScope = "household"
	}
	return maxRedemptions, resetPeriod, limitScope
}

// periodWindowStart returns the start timestamp for the current reset period in now's location.
// For "one_time", bounded=true and start is zero time (meaning all time).
func periodWindowStart(now time.Time, period string) (time.Time, bool) {
	loc := now.Location()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch period {
	case "daily":
		return dayStart, true
	case "weekly":
		wd := int(dayStart.Weekday())
		if wd == 0 {
			wd = 7
		}
		return dayStart.AddDate(0, 0, -(wd - 1)), true
	case "monthly":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc), true
	case "one_time":
		return time.Time{}, true
	default:
		return time.Time{}, false
	}
}

func (s *Service) ListRewards(ctx context.Context, householdID string, now time.Time) ([]Reward, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, title, description, icon, star_cost,
		       max_redemptions, reset_period, limit_scope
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
		if err := rows.Scan(
			&r.ID, &r.HouseholdID, &r.Title, &r.Description, &r.Icon, &r.StarCost,
			&r.MaxRedemptions, &r.ResetPeriod, &r.LimitScope,
		); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range list {
		r := &list[i]
		if r.MaxRedemptions <= 0 || r.ResetPeriod == "unlimited" {
			continue
		}
		since, bounded := periodWindowStart(now, r.ResetPeriod)
		if !bounded {
			continue
		}
		if since.IsZero() {
			_ = s.db.QueryRow(ctx, `
				SELECT COUNT(*) FROM reward_redemptions
				WHERE reward_id = $1 AND COALESCE(kind, 'redeem') = 'redeem'
			`, r.ID).Scan(&r.UsedInPeriod)
		} else {
			_ = s.db.QueryRow(ctx, `
				SELECT COUNT(*) FROM reward_redemptions
				WHERE reward_id = $1 AND COALESCE(kind, 'redeem') = 'redeem' AND redeemed_at >= $2
			`, r.ID, since.UTC()).Scan(&r.UsedInPeriod)
		}
	}
	return list, nil
}

func (s *Service) CreateReward(ctx context.Context, householdID, title, description, icon string, starCost, maxRedemptions int, resetPeriod, limitScope string) error {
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
	maxRedemptions, resetPeriod, limitScope = normalizeRewardLimit(maxRedemptions, resetPeriod, limitScope)
	_, err := s.db.Exec(ctx, `
		INSERT INTO rewards (household_id, title, description, icon, star_cost, max_redemptions, reset_period, limit_scope)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, householdID, title, strings.TrimSpace(description), icon, starCost, maxRedemptions, resetPeriod, limitScope)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "chores", "refresh")
	}
	return err
}

func (s *Service) UpdateReward(ctx context.Context, householdID, rewardID, title, description, icon string, starCost, maxRedemptions int, resetPeriod, limitScope string) error {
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
	maxRedemptions, resetPeriod, limitScope = normalizeRewardLimit(maxRedemptions, resetPeriod, limitScope)
	_, err := s.db.Exec(ctx, `
		UPDATE rewards
		SET title = $1, description = $2, icon = $3, star_cost = $4,
		    max_redemptions = $5, reset_period = $6, limit_scope = $7
		WHERE id = $8 AND household_id = $9
	`, title, strings.TrimSpace(description), icon, starCost, maxRedemptions, resetPeriod, limitScope, rewardID, householdID)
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

func (s *Service) RedeemReward(ctx context.Context, householdID, rewardID, memberID string, now time.Time) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var title, resetPeriod, limitScope string
	var cost, maxRedemptions int
	err = tx.QueryRow(ctx, `
		SELECT title, star_cost, max_redemptions, reset_period, limit_scope
		FROM rewards
		WHERE id = $1 AND household_id = $2
		FOR UPDATE
	`, rewardID, householdID).Scan(&title, &cost, &maxRedemptions, &resetPeriod, &limitScope)
	if err != nil {
		return err
	}

	if maxRedemptions > 0 && resetPeriod != "unlimited" {
		since, bounded := periodWindowStart(now, resetPeriod)
		if bounded {
			var used int
			switch {
			case limitScope == "member" && since.IsZero():
				err = tx.QueryRow(ctx, `
					SELECT COUNT(*) FROM reward_redemptions
					WHERE reward_id = $1 AND member_id = $2 AND COALESCE(kind, 'redeem') = 'redeem'
				`, rewardID, memberID).Scan(&used)
			case limitScope == "member":
				err = tx.QueryRow(ctx, `
					SELECT COUNT(*) FROM reward_redemptions
					WHERE reward_id = $1 AND member_id = $2 AND COALESCE(kind, 'redeem') = 'redeem' AND redeemed_at >= $3
				`, rewardID, memberID, since.UTC()).Scan(&used)
			case since.IsZero():
				err = tx.QueryRow(ctx, `
					SELECT COUNT(*) FROM reward_redemptions
					WHERE reward_id = $1 AND COALESCE(kind, 'redeem') = 'redeem'
				`, rewardID).Scan(&used)
			default:
				err = tx.QueryRow(ctx, `
					SELECT COUNT(*) FROM reward_redemptions
					WHERE reward_id = $1 AND COALESCE(kind, 'redeem') = 'redeem' AND redeemed_at >= $2
				`, rewardID, since.UTC()).Scan(&used)
			}
			if err != nil {
				return err
			}
			if used >= maxRedemptions {
				switch resetPeriod {
				case "daily":
					if limitScope == "member" {
						return errors.New("already redeemed the daily limit for this reward")
					}
					return errors.New("already claimed for today — resets tomorrow")
				case "weekly":
					if limitScope == "member" {
						return errors.New("already redeemed the weekly limit for this reward")
					}
					return errors.New("already claimed for this week — resets Monday")
				case "monthly":
					if limitScope == "member" {
						return errors.New("already redeemed the monthly limit for this reward")
					}
					return errors.New("already claimed for this month")
				default:
					return errors.New("this limited reward has already been claimed")
				}
			}
		}
	}

	var balance int
	err = tx.QueryRow(ctx, `SELECT star_balance FROM family_members WHERE id = $1 AND household_id = $2 FOR UPDATE`, memberID, householdID).Scan(&balance)
	if err != nil {
		return err
	}
	if balance < cost {
		return errors.New("not enough points yet")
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
