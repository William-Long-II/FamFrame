package meals

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"famframe/internal/lists"
	"famframe/internal/sse"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Recipe struct {
	ID          string
	HouseholdID string
	Title       string
	Category    string // "breakfast", "lunch", "dinner", "snack"
	Notes       string
	SourceURL   string
	Ingredients []string
}

type MealPlan struct {
	ID          string
	HouseholdID string
	MealDate    time.Time
	Slot        string // "breakfast", "lunch", "dinner", "snack"
	RecipeID    *string
	Title       string
	Notes       string
	Ingredients []string
}

type Service struct {
	db     *pgxpool.Pool
	broker *sse.Broker
}

func NewService(db *pgxpool.Pool, broker *sse.Broker) *Service {
	return &Service{db: db, broker: broker}
}

func (s *Service) ListWeek(ctx context.Context, householdID string, weekStart time.Time) (map[string]MealPlan, error) {
	startStr := weekStart.Format("2006-01-02")
	endStr := weekStart.AddDate(0, 0, 6).Format("2006-01-02")

	rows, err := s.db.Query(ctx, `
		SELECT mp.id, mp.household_id, mp.meal_date, mp.slot, mp.recipe_id, mp.title, mp.notes,
		       COALESCE(r.ingredients, '[]'::jsonb)
		FROM meal_plans mp
		LEFT JOIN recipes r ON r.id = mp.recipe_id
		WHERE mp.household_id = $1 AND mp.meal_date >= $2::date AND mp.meal_date <= $3::date
	`, householdID, startStr, endStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	grid := make(map[string]MealPlan)
	for rows.Next() {
		var m MealPlan
		var ingJSON []byte
		if err := rows.Scan(&m.ID, &m.HouseholdID, &m.MealDate, &m.Slot, &m.RecipeID, &m.Title, &m.Notes, &ingJSON); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(ingJSON, &m.Ingredients)
		key := m.MealDate.Format("2006-01-02") + "|" + m.Slot
		grid[key] = m
	}
	return grid, rows.Err()
}

func (s *Service) UpsertMeal(ctx context.Context, householdID string, dateStr, slot, title, notes string, recipeID *string) error {
	title = strings.TrimSpace(title)
	if recipeID != nil && *recipeID != "" && title == "" {
		_ = s.db.QueryRow(ctx, `SELECT title FROM recipes WHERE id = $1 AND household_id = $2`, *recipeID, householdID).Scan(&title)
	}
	if title == "" {
		// Empty title clears the meal slot
		_, err := s.db.Exec(ctx, `DELETE FROM meal_plans WHERE household_id = $1 AND meal_date = $2::date AND slot = $3`, householdID, dateStr, slot)
		if err == nil && s.broker != nil {
			s.broker.Publish(householdID, "meals", "refresh")
		}
		return err
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO meal_plans (household_id, meal_date, slot, recipe_id, title, notes)
		VALUES ($1, $2::date, $3, $4, $5, $6)
		ON CONFLICT (household_id, meal_date, slot)
		DO UPDATE SET recipe_id = EXCLUDED.recipe_id, title = EXCLUDED.title, notes = EXCLUDED.notes
	`, householdID, dateStr, slot, recipeID, title, strings.TrimSpace(notes))
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "meals", "refresh")
	}
	return err
}

func (s *Service) DeleteMeal(ctx context.Context, householdID, mealID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM meal_plans WHERE id = $1 AND household_id = $2`, mealID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "meals", "refresh")
	}
	return err
}

func (s *Service) ListRecipes(ctx context.Context, householdID string) ([]Recipe, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, title, category, notes, source_url, ingredients
		FROM recipes
		WHERE household_id = $1
		ORDER BY category ASC, title ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Recipe
	for rows.Next() {
		var r Recipe
		var ingJSON []byte
		if err := rows.Scan(&r.ID, &r.HouseholdID, &r.Title, &r.Category, &r.Notes, &r.SourceURL, &ingJSON); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(ingJSON, &r.Ingredients)
		list = append(list, r)
	}
	return list, rows.Err()
}

func (s *Service) CreateRecipe(ctx context.Context, householdID, title, category, notes, sourceURL string, ingredients []string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("recipe title is required")
	}
	clean := make([]string, 0, len(ingredients))
	for _, ing := range ingredients {
		if t := strings.TrimSpace(ing); t != "" {
			clean = append(clean, t)
		}
	}
	ingJSON, _ := json.Marshal(clean)
	_, err := s.db.Exec(ctx, `
		INSERT INTO recipes (household_id, title, category, notes, source_url, ingredients)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, householdID, title, category, strings.TrimSpace(notes), strings.TrimSpace(sourceURL), ingJSON)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "meals", "refresh")
	}
	return err
}

func (s *Service) UpdateRecipe(ctx context.Context, householdID, recipeID, title, category, notes, sourceURL string, ingredients []string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("recipe title is required")
	}
	clean := make([]string, 0, len(ingredients))
	for _, ing := range ingredients {
		if t := strings.TrimSpace(ing); t != "" {
			clean = append(clean, t)
		}
	}
	ingJSON, _ := json.Marshal(clean)
	_, err := s.db.Exec(ctx, `
		UPDATE recipes
		SET title = $1, category = $2, notes = $3, source_url = $4, ingredients = $5
		WHERE id = $6 AND household_id = $7
	`, title, category, strings.TrimSpace(notes), strings.TrimSpace(sourceURL), ingJSON, recipeID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "meals", "refresh")
	}
	return err
}

func (s *Service) DeleteRecipe(ctx context.Context, householdID, recipeID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM recipes WHERE id = $1 AND household_id = $2`, recipeID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "meals", "refresh")
	}
	return err
}

// SendRecipeToGrocery adds all ingredients from a recipe to the household's primary Grocery list.
func (s *Service) SendRecipeToGrocery(ctx context.Context, householdID, recipeID string) (int, error) {
	var ingJSON []byte
	if err := s.db.QueryRow(ctx, `SELECT ingredients FROM recipes WHERE id = $1 AND household_id = $2`, recipeID, householdID).Scan(&ingJSON); err != nil {
		return 0, err
	}
	var ingredients []string
	_ = json.Unmarshal(ingJSON, &ingredients)
	if len(ingredients) == 0 {
		return 0, nil
	}

	var listID string
	err := s.db.QueryRow(ctx, `
		SELECT id FROM lists WHERE household_id = $1 AND kind = 'grocery' ORDER BY sort_order ASC LIMIT 1
	`, householdID).Scan(&listID)
	if err != nil {
		// Create a Grocery list if deleted
		err = s.db.QueryRow(ctx, `
			INSERT INTO lists (household_id, name, kind, icon, color)
			VALUES ($1, 'Grocery List', 'grocery', '🛒', '#3D8B6E')
			RETURNING id
		`, householdID).Scan(&listID)
		if err != nil {
			return 0, err
		}
	}

	added := 0
	for _, ing := range ingredients {
		ing = strings.TrimSpace(ing)
		if ing == "" {
			continue
		}
		qty, name := lists.ParseIngredientLine(ing)
		if name == "" {
			name = ing
		}
		var existingID, existingQty string
		err := s.db.QueryRow(ctx, `
			SELECT id, quantity FROM list_items
			WHERE list_id = $1 AND checked = false AND LOWER(TRIM(text)) = LOWER($2)
			LIMIT 1
		`, listID, name).Scan(&existingID, &existingQty)
		if err == nil {
			merged := lists.CombineQuantities(existingQty, qty)
			if _, err := s.db.Exec(ctx, `UPDATE list_items SET quantity = $1 WHERE id = $2`, merged, existingID); err == nil {
				added++
			}
		} else {
			if _, err := s.db.Exec(ctx, `
				INSERT INTO list_items (list_id, text, quantity, category)
				VALUES ($1, $2, $3, 'From Meals')
			`, listID, name, qty); err == nil {
				added++
			}
		}
	}
	if added > 0 && s.broker != nil {
		s.broker.Publish(householdID, "lists", "refresh")
	}
	return added, nil
}
