package handlers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"famframe/internal/auth"
	"famframe/internal/lists"
	"famframe/internal/meals"
	"famframe/internal/web/templates"
)

func (s *Server) handleMeals(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	shell, loc := s.shellProps(r, "Meal Planner", "meals")

	now := time.Now().In(loc)
	weekStartDay := 0
	if shell.Household != nil && shell.Household.WeekStartDay == 1 {
		weekStartDay = 1
	}
	todayWeekStart := startOfWeek(now, weekStartDay)
	weekStart := todayWeekStart
	if ws := r.URL.Query().Get("week"); ws != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", ws, loc); err == nil {
			weekStart = startOfWeek(parsed, weekStartDay)
		}
	}

	days := make([]time.Time, 7)
	for i := 0; i < 7; i++ {
		days[i] = weekStart.AddDate(0, 0, i)
	}

	grid, _ := s.Meals.ListWeek(r.Context(), p.HouseholdID, weekStart)
	recipes, _ := s.Meals.ListRecipes(r.Context(), p.HouseholdID)

	data := templates.MealsData{
		Shell:     shell,
		WeekStart: weekStart,
		PrevWeek:  weekStart.AddDate(0, 0, -7).Format("2006-01-02"),
		NextWeek:  weekStart.AddDate(0, 0, 7).Format("2006-01-02"),
		TodayWeek: todayWeekStart.Format("2006-01-02"),
		TodayKey:  now.Format("2006-01-02"),
		Days:      days,
		Grid:      grid,
		Recipes:   recipes,
		CanAdmin:  p.CanAdmin(),
	}

	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.MealsBoard(data))
		return
	}
	s.render(w, r, templates.MealsPage(data))
}

func startOfWeek(t time.Time, startDay int) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	offset := (int(d.Weekday()) - startDay + 7) % 7
	return d.AddDate(0, 0, -offset)
}

func (s *Server) handleMealUpsert(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var recipeID *string
	if rid := strings.TrimSpace(r.FormValue("recipe_id")); rid != "" {
		recipeID = &rid
	}
	err := s.Meals.UpsertMeal(
		r.Context(), p.HouseholdID,
		r.FormValue("date"), r.FormValue("slot"),
		r.FormValue("title"), r.FormValue("notes"),
		recipeID,
	)
	target := "/meals?week=" + r.FormValue("week")
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) handleRecipeCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	rawIng := strings.Split(r.FormValue("ingredients"), "\n")
	err := s.Meals.CreateRecipe(
		r.Context(), p.HouseholdID,
		r.FormValue("title"), r.FormValue("category"),
		r.FormValue("notes"), r.FormValue("source_url"),
		rawIng,
	)
	target := "/meals?week=" + r.FormValue("week")
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	redirectWithFlash(w, r, target, "Recipe saved!", "")
}

func (s *Server) handleRecipeImportURL(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	target := "/meals?week=" + r.FormValue("week")
	rawURL := strings.TrimSpace(r.FormValue("recipe_url"))
	if rawURL == "" {
		redirectWithFlash(w, r, target, "", "Please paste a recipe URL to import.")
		return
	}
	imported, err := meals.ImportRecipeFromURL(r.Context(), rawURL)
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	if err := s.Meals.CreateRecipe(
		r.Context(), p.HouseholdID,
		imported.Title, imported.Category,
		imported.Notes, imported.SourceURL,
		imported.Ingredients,
	); err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	redirectWithFlash(w, r, target, fmt.Sprintf("Imported %q with %d ingredient(s)!", imported.Title, len(imported.Ingredients)), "")
}

func (s *Server) handleRecipeUpdate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	rawIng := strings.Split(r.FormValue("ingredients"), "\n")
	err := s.Meals.UpdateRecipe(
		r.Context(), p.HouseholdID, r.PathValue("id"),
		r.FormValue("title"), r.FormValue("category"),
		r.FormValue("notes"), r.FormValue("source_url"),
		rawIng,
	)
	target := "/meals?week=" + r.FormValue("week")
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	redirectWithFlash(w, r, target, "Recipe updated!", "")
}

func (s *Server) handleRecipeDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Meals.DeleteRecipe(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/meals?week="+r.FormValue("week"), http.StatusSeeOther)
}

func (s *Server) handleRecipeToGrocery(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	n, err := s.Meals.SendRecipeToGrocery(r.Context(), p.HouseholdID, r.PathValue("id"))
	target := "/meals?week=" + r.FormValue("week")
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	redirectWithFlash(w, r, target, fmt.Sprintf("Added %d ingredients to your Grocery List! 🛒", n), "")
}

// --- Shared Lists ---

func (s *Server) buildListsData(r *http.Request, activeListID string) templates.ListsData {
	p := auth.FromContext(r.Context())
	shell, loc := s.shellProps(r, "Shared Lists", "lists")
	allLists, _ := s.Lists.ListAll(r.Context(), p.HouseholdID)

	if activeListID == "" {
		activeListID = r.URL.Query().Get("list")
	}
	var active *lists.List
	for i := range allLists {
		if allLists[i].ID == activeListID {
			active = &allLists[i]
			break
		}
	}
	if active == nil && len(allLists) > 0 {
		active = &allLists[0]
	}

	var items []lists.Item
	var trips []lists.Trip
	var staples []lists.Staple
	if active != nil {
		items, _ = s.Lists.ListItems(r.Context(), p.HouseholdID, active.ID)
		if active.Kind == "grocery" {
			trips, _ = s.Lists.ListTrips(r.Context(), p.HouseholdID, active.ID, 10)
			staples, _ = s.Lists.ListFrequentStaples(r.Context(), p.HouseholdID, active.ID, 8)
		}
	}
	return templates.ListsData{
		Shell:      shell,
		Lists:      allLists,
		ActiveList: active,
		Items:      items,
		Trips:      trips,
		Staples:    staples,
		Loc:        loc,
		CanAdmin:   p.CanAdmin(),
	}
}

func (s *Server) handleLists(w http.ResponseWriter, r *http.Request) {
	data := s.buildListsData(r, "")
	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.ListsBoard(data))
		return
	}
	s.render(w, r, templates.ListsPage(data))
}

func (s *Server) handleListCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	kind := r.FormValue("kind")
	if kind == "" {
		kind = "grocery"
	}
	l, err := s.Lists.CreateList(r.Context(), p.HouseholdID, r.FormValue("name"), kind, r.FormValue("icon"), "#2F7D62")
	if err != nil {
		redirectWithFlash(w, r, "/lists", "", err.Error())
		return
	}
	http.Redirect(w, r, "/lists?list="+l.ID, http.StatusSeeOther)
}

func (s *Server) handleListUpdate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID := r.PathValue("id")
	if err := s.Lists.UpdateList(r.Context(), p.HouseholdID, listID, r.FormValue("name"), r.FormValue("kind"), r.FormValue("icon")); err != nil {
		redirectWithFlash(w, r, "/lists?list="+listID, "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/lists?list="+listID, "List updated!", "")
}

func (s *Server) handleListDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Lists.DeleteList(r.Context(), p.HouseholdID, r.PathValue("id"))
	redirectWithFlash(w, r, "/lists", "List removed.", "")
}

func (s *Server) handleListItemAdd(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID := r.PathValue("id")
	_ = s.Lists.AddItem(r.Context(), p.HouseholdID, listID, r.FormValue("text"), r.FormValue("quantity"), r.FormValue("category"))
	if r.Header.Get("HX-Request") == "true" {
		s.render(w, r, templates.ListsBoard(s.buildListsData(r, listID)))
		return
	}
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}

func (s *Server) handleListQuickAdd(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID := r.PathValue("id")
	_ = s.Lists.QuickAddIfMissing(r.Context(), p.HouseholdID, listID, r.FormValue("text"), r.FormValue("quantity"), r.FormValue("category"))
	if r.Header.Get("HX-Request") == "true" {
		s.render(w, r, templates.ListsBoard(s.buildListsData(r, listID)))
		return
	}
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}

func (s *Server) handleListItemToggle(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID, _ := s.Lists.ToggleItem(r.Context(), p.HouseholdID, r.PathValue("id"))
	if r.Header.Get("HX-Request") == "true" {
		s.render(w, r, templates.ListsBoard(s.buildListsData(r, listID)))
		return
	}
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}

func (s *Server) handleListItemQty(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	delta, _ := strconv.Atoi(r.URL.Query().Get("delta"))
	if delta == 0 {
		delta = 1
	}
	listID, _ := s.Lists.StepItemQuantity(r.Context(), p.HouseholdID, r.PathValue("id"), delta)
	if r.Header.Get("HX-Request") == "true" {
		s.render(w, r, templates.ListsBoard(s.buildListsData(r, listID)))
		return
	}
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}

func (s *Server) handleListItemDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID, _ := s.Lists.DeleteItem(r.Context(), p.HouseholdID, r.PathValue("id"))
	if r.Header.Get("HX-Request") == "true" {
		s.render(w, r, templates.ListsBoard(s.buildListsData(r, listID)))
		return
	}
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}

func (s *Server) handleListClearChecked(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID := r.PathValue("id")
	_ = s.Lists.ClearChecked(r.Context(), p.HouseholdID, listID)
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}

func (s *Server) handleListCompleteTrip(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID := r.PathValue("id")
	clearAll := r.FormValue("clear_all") == "1"
	trip, err := s.Lists.CompleteTrip(r.Context(), p.HouseholdID, listID, r.FormValue("label"), clearAll)
	if err != nil {
		redirectWithFlash(w, r, "/lists?list="+listID, "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/lists?list="+listID, fmt.Sprintf("Completed %s (%d items archived)!", trip.Label, trip.ItemCount), "")
}

func (s *Server) handleTripReaddAll(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID, added, err := s.Lists.ReaddWholeTrip(r.Context(), p.HouseholdID, r.PathValue("id"))
	if err != nil {
		redirectWithFlash(w, r, "/lists", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/lists?list="+listID, fmt.Sprintf("Added %d item(s) back to your list!", added), "")
}

func (s *Server) handleTripDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	listID, _ := s.Lists.DeleteTrip(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/lists?list="+listID, http.StatusSeeOther)
}
