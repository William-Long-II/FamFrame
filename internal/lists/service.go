package lists

import (
	"context"
	"errors"
	"strings"
	"time"

	"famframe/internal/sse"

	"github.com/jackc/pgx/v5/pgxpool"
)

type List struct {
	ID          string
	HouseholdID string
	Name        string
	Kind        string // "grocery", "todo", "packing", "custom"
	Icon        string
	Color       string
	Unchecked   int
}

type Item struct {
	ID       string
	ListID   string
	Text     string
	Quantity string
	Category string
	Checked  bool
}

type TripItem struct {
	ID       string
	Text     string
	Quantity string
	Category string
}

type Trip struct {
	ID          string
	ListID      string
	Label       string
	ItemCount   int
	CompletedAt time.Time
	Items       []TripItem
}

type Staple struct {
	Text     string
	Category string
	Count    int
}

type Service struct {
	db     *pgxpool.Pool
	broker *sse.Broker
}

func NewService(db *pgxpool.Pool, broker *sse.Broker) *Service {
	return &Service{db: db, broker: broker}
}

func (s *Service) ListAll(ctx context.Context, householdID string) ([]List, error) {
	rows, err := s.db.Query(ctx, `
		SELECT l.id, l.household_id, l.name, l.kind, l.icon, l.color,
		       COUNT(i.id) FILTER (WHERE i.checked = false) AS unchecked
		FROM lists l
		LEFT JOIN list_items i ON i.list_id = l.id
		WHERE l.household_id = $1
		GROUP BY l.id
		ORDER BY l.sort_order ASC, l.created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []List
	for rows.Next() {
		var l List
		if err := rows.Scan(&l.ID, &l.HouseholdID, &l.Name, &l.Kind, &l.Icon, &l.Color, &l.Unchecked); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Service) CreateList(ctx context.Context, householdID, name, kind, icon, color string) (*List, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("list name is required")
	}
	if kind != "grocery" && kind != "todo" && kind != "packing" && kind != "custom" {
		kind = "custom"
	}
	if icon == "" {
		switch kind {
		case "grocery":
			icon = "🛒"
		case "todo":
			icon = "✅"
		case "packing":
			icon = "🧳"
		default:
			icon = "📝"
		}
	}
	if color == "" {
		color = "#2F7D62"
	}
	var l List
	err := s.db.QueryRow(ctx, `
		INSERT INTO lists (household_id, name, kind, icon, color, sort_order)
		VALUES ($1, $2, $3, $4, $5, COALESCE((SELECT MAX(sort_order)+1 FROM lists WHERE household_id = $1), 0))
		RETURNING id, household_id, name, kind, icon, color
	`, householdID, name, kind, icon, color).Scan(&l.ID, &l.HouseholdID, &l.Name, &l.Kind, &l.Icon, &l.Color)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return &l, err
}

func (s *Service) UpdateList(ctx context.Context, householdID, listID, name, kind, icon string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("list name is required")
	}
	if kind != "grocery" && kind != "todo" && kind != "packing" && kind != "custom" {
		kind = "custom"
	}
	if strings.TrimSpace(icon) == "" {
		icon = "📝"
	}
	_, err := s.db.Exec(ctx, `
		UPDATE lists SET name = $1, kind = $2, icon = $3
		WHERE id = $4 AND household_id = $5
	`, name, kind, strings.TrimSpace(icon), listID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return err
}

func (s *Service) DeleteList(ctx context.Context, householdID, listID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM lists WHERE id = $1 AND household_id = $2`, listID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return err
}

func (s *Service) ListItems(ctx context.Context, householdID, listID string) ([]Item, error) {
	rows, err := s.db.Query(ctx, `
		SELECT i.id, i.list_id, i.text, i.quantity, i.category, i.checked
		FROM list_items i
		JOIN lists l ON l.id = i.list_id
		WHERE i.list_id = $1 AND l.household_id = $2
		ORDER BY i.checked ASC, i.category ASC, i.created_at DESC
	`, listID, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.ListID, &it.Text, &it.Quantity, &it.Category, &it.Checked); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s *Service) AddItem(ctx context.Context, householdID, listID, text, quantity, category string) error {
	text = strings.TrimSpace(text)
	quantity = strings.TrimSpace(quantity)
	category = strings.TrimSpace(category)
	if text == "" {
		return errors.New("item text is required")
	}
	if quantity == "" {
		if parsedQty, parsedName := ParseIngredientLine(text); parsedQty != "" {
			quantity = parsedQty
			text = parsedName
		}
	}
	var ok bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lists WHERE id = $1 AND household_id = $2)`, listID, householdID).Scan(&ok); err != nil || !ok {
		return errors.New("list not found")
	}

	// If an identical unchecked item already exists, combine quantities cleanly instead of duplicating.
	var existingID, existingQty string
	err := s.db.QueryRow(ctx, `
		SELECT id, quantity FROM list_items
		WHERE list_id = $1 AND checked = false AND LOWER(TRIM(text)) = LOWER($2)
		LIMIT 1
	`, listID, text).Scan(&existingID, &existingQty)
	if err == nil {
		merged := CombineQuantities(existingQty, quantity)
		_, err = s.db.Exec(ctx, `UPDATE list_items SET quantity = $1 WHERE id = $2`, merged, existingID)
	} else {
		_, err = s.db.Exec(ctx, `
			INSERT INTO list_items (list_id, text, quantity, category)
			VALUES ($1, $2, $3, $4)
		`, listID, text, quantity, category)
	}
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return err
}

// QuickAddIfMissing adds an item to the active list unless an identical unchecked item is already present.
func (s *Service) QuickAddIfMissing(ctx context.Context, householdID, listID, text, quantity, category string) error {
	text = strings.TrimSpace(text)
	quantity = strings.TrimSpace(quantity)
	if text == "" {
		return nil
	}
	var ok bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lists WHERE id = $1 AND household_id = $2)`, listID, householdID).Scan(&ok); err != nil || !ok {
		return errors.New("list not found")
	}
	var exists bool
	_ = s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM list_items
			WHERE list_id = $1 AND checked = false AND LOWER(TRIM(text)) = LOWER($2)
		)
	`, listID, text).Scan(&exists)
	if exists {
		return nil
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO list_items (list_id, text, quantity, category)
		VALUES ($1, $2, $3, $4)
	`, listID, text, quantity, strings.TrimSpace(category))
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return err
}

// StepItemQuantity increments (+1) or decrements (-1) an item's quantity.
func (s *Service) StepItemQuantity(ctx context.Context, householdID, itemID string, delta int) (string, error) {
	var listID, curQty string
	err := s.db.QueryRow(ctx, `
		SELECT i.list_id, i.quantity
		FROM list_items i
		JOIN lists l ON l.id = i.list_id
		WHERE i.id = $1 AND l.household_id = $2
	`, itemID, householdID).Scan(&listID, &curQty)
	if err != nil {
		return "", err
	}
	nextQty := StepQuantity(curQty, delta)
	_, err = s.db.Exec(ctx, `UPDATE list_items SET quantity = $1 WHERE id = $2`, nextQty, itemID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return listID, err
}

func (s *Service) ToggleItem(ctx context.Context, householdID, itemID string) (string, error) {
	var listID string
	err := s.db.QueryRow(ctx, `
		UPDATE list_items i
		SET checked = NOT i.checked
		FROM lists l
		WHERE i.id = $1 AND l.id = i.list_id AND l.household_id = $2
		RETURNING i.list_id
	`, itemID, householdID).Scan(&listID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return listID, err
}

func (s *Service) DeleteItem(ctx context.Context, householdID, itemID string) (string, error) {
	var listID string
	err := s.db.QueryRow(ctx, `
		DELETE FROM list_items i
		USING lists l
		WHERE i.id = $1 AND l.id = i.list_id AND l.household_id = $2
		RETURNING i.list_id
	`, itemID, householdID).Scan(&listID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return listID, err
}

func (s *Service) ClearChecked(ctx context.Context, householdID, listID string) error {
	_, err := s.db.Exec(ctx, `
		DELETE FROM list_items i
		USING lists l
		WHERE i.list_id = $1 AND i.checked = true AND l.id = i.list_id AND l.household_id = $2
	`, listID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return err
}

// CompleteTrip archives checked items (or all items if clearAll is true) into a dated shopping_trips snapshot
// and clears those archived items from the active list while keeping unchecked items for the next trip.
func (s *Service) CompleteTrip(ctx context.Context, householdID, listID, label string, clearAll bool) (*Trip, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var listName string
	if err := tx.QueryRow(ctx, `SELECT name FROM lists WHERE id = $1 AND household_id = $2`, listID, householdID).Scan(&listName); err != nil {
		return nil, errors.New("list not found")
	}

	label = strings.TrimSpace(label)
	if label == "" {
		label = listName + " Trip"
	}

	selectQuery := `SELECT id, text, quantity, category FROM list_items WHERE list_id = $1 AND checked = true ORDER BY category ASC, created_at ASC`
	if clearAll {
		selectQuery = `SELECT id, text, quantity, category FROM list_items WHERE list_id = $1 ORDER BY category ASC, created_at ASC`
	}

	rows, err := tx.Query(ctx, selectQuery, listID)
	if err != nil {
		return nil, err
	}
	type rowItem struct {
		id, text, quantity, category string
	}
	var toArchive []rowItem
	for rows.Next() {
		var r rowItem
		if err := rows.Scan(&r.id, &r.text, &r.quantity, &r.category); err != nil {
			rows.Close()
			return nil, err
		}
		toArchive = append(toArchive, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(toArchive) == 0 {
		return nil, errors.New("check off at least one item first, or choose 'Also clear unchecked items'")
	}

	var trip Trip
	err = tx.QueryRow(ctx, `
		INSERT INTO shopping_trips (household_id, list_id, label, item_count)
		VALUES ($1, $2, $3, $4)
		RETURNING id, list_id, label, item_count, completed_at
	`, householdID, listID, label, len(toArchive)).Scan(&trip.ID, &trip.ListID, &trip.Label, &trip.ItemCount, &trip.CompletedAt)
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(toArchive))
	for _, it := range toArchive {
		ids = append(ids, it.id)
		if _, err := tx.Exec(ctx, `
			INSERT INTO shopping_trip_items (trip_id, text, quantity, category)
			VALUES ($1, $2, $3, $4)
		`, trip.ID, it.text, it.quantity, it.category); err != nil {
			return nil, err
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM list_items WHERE id = ANY($1)`, ids); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return &trip, nil
}

// ListTrips returns recent completed shopping trips with their archived items for a list.
func (s *Service) ListTrips(ctx context.Context, householdID, listID string, limit int) ([]Trip, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, list_id, label, item_count, completed_at
		FROM shopping_trips
		WHERE household_id = $1 AND list_id = $2
		ORDER BY completed_at DESC
		LIMIT $3
	`, householdID, listID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trips []Trip
	tripIDs := make([]string, 0)
	indexByID := make(map[string]int)

	for rows.Next() {
		var t Trip
		if err := rows.Scan(&t.ID, &t.ListID, &t.Label, &t.ItemCount, &t.CompletedAt); err != nil {
			return nil, err
		}
		indexByID[t.ID] = len(trips)
		tripIDs = append(tripIDs, t.ID)
		trips = append(trips, t)
	}
	if err := rows.Err(); err != nil || len(tripIDs) == 0 {
		return trips, err
	}

	itemRows, err := s.db.Query(ctx, `
		SELECT id, trip_id, text, quantity, category
		FROM shopping_trip_items
		WHERE trip_id = ANY($1)
		ORDER BY category ASC, text ASC
	`, tripIDs)
	if err != nil {
		return trips, err
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var ti TripItem
		var tid string
		if err := itemRows.Scan(&ti.ID, &tid, &ti.Text, &ti.Quantity, &ti.Category); err != nil {
			return trips, err
		}
		if idx, ok := indexByID[tid]; ok {
			trips[idx].Items = append(trips[idx].Items, ti)
		}
	}
	return trips, itemRows.Err()
}

// ReaddWholeTrip copies all items from a past trip back onto its active list (skipping items already unchecked).
func (s *Service) ReaddWholeTrip(ctx context.Context, householdID, tripID string) (string, int, error) {
	var listID string
	if err := s.db.QueryRow(ctx, `SELECT list_id FROM shopping_trips WHERE id = $1 AND household_id = $2`, tripID, householdID).Scan(&listID); err != nil {
		return "", 0, errors.New("trip not found")
	}

	rows, err := s.db.Query(ctx, `SELECT text, quantity, category FROM shopping_trip_items WHERE trip_id = $1`, tripID)
	if err != nil {
		return listID, 0, err
	}
	type pair struct{ text, qty, cat string }
	var items []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.text, &p.qty, &p.cat); err == nil {
			items = append(items, p)
		}
	}
	rows.Close()

	added := 0
	for _, it := range items {
		var exists bool
		_ = s.db.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM list_items
				WHERE list_id = $1 AND checked = false AND LOWER(TRIM(text)) = LOWER($2)
			)
		`, listID, it.text).Scan(&exists)
		if exists {
			continue
		}
		if _, err := s.db.Exec(ctx, `INSERT INTO list_items (list_id, text, quantity, category) VALUES ($1, $2, $3, $4)`, listID, it.text, it.qty, it.cat); err == nil {
			added++
		}
	}
	if added > 0 && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return listID, added, nil
}

func (s *Service) DeleteTrip(ctx context.Context, householdID, tripID string) (string, error) {
	var listID string
	err := s.db.QueryRow(ctx, `
		DELETE FROM shopping_trips
		WHERE id = $1 AND household_id = $2
		RETURNING list_id
	`, tripID, householdID).Scan(&listID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return listID, err
}

// ListFrequentStaples returns frequently purchased items from past shopping trips that aren't currently unchecked on the active list.
func (s *Service) ListFrequentStaples(ctx context.Context, householdID, listID string, limit int) ([]Staple, error) {
	if limit <= 0 {
		limit = 8
	}
	rows, err := s.db.Query(ctx, `
		SELECT MIN(sti.text) AS label,
		       COALESCE(MAX(NULLIF(sti.category, '')), '') AS category,
		       COUNT(*) AS freq
		FROM shopping_trip_items sti
		JOIN shopping_trips st ON st.id = sti.trip_id
		WHERE st.household_id = $1
		  AND NOT EXISTS (
			SELECT 1 FROM list_items li
			WHERE li.list_id = $2 AND li.checked = false
			  AND LOWER(TRIM(li.text)) = LOWER(TRIM(sti.text))
		  )
		GROUP BY LOWER(TRIM(sti.text))
		ORDER BY freq DESC, MAX(st.completed_at) DESC
		LIMIT $3
	`, householdID, listID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var staples []Staple
	for rows.Next() {
		var st Staple
		if err := rows.Scan(&st.Text, &st.Category, &st.Count); err != nil {
			return nil, err
		}
		staples = append(staples, st)
	}
	return staples, rows.Err()
}
