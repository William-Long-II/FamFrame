package handlers

import (
	"net/http"
	"strings"
	"time"

	"famframe/internal/auth"
	"famframe/internal/calendar"
	"famframe/internal/chores"
	"famframe/internal/lists"
	"famframe/internal/location"
	"famframe/internal/meals"
	"famframe/internal/notes"
	"famframe/internal/web/templates"
)

func (s *Server) handleHomeRedirect(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	target := "/today"
	if h, err := s.Auth.GetHousehold(r.Context(), p.HouseholdID); err == nil {
		if !h.OnboardingCompleted && p.CanAdmin() && !p.IsKiosk {
			http.Redirect(w, r, "/onboarding?step=1", http.StatusSeeOther)
			return
		}
		if h.DefaultView == "calendar" {
			target = "/calendar"
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) buildTodayData(r *http.Request) templates.TodayData {
	p := auth.FromContext(r.Context())
	shell, loc := s.shellProps(r, "Today", "today")

	now := time.Now().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrowStart := todayStart.AddDate(0, 0, 1)
	dayAfter := todayStart.AddDate(0, 0, 2)

	// Events for today & tomorrow
	allEvents, _ := s.Calendar.ListEvents(r.Context(), p.HouseholdID, todayStart.UTC(), dayAfter.UTC(), "")
	var todayEvents, tomorrowEvents []calendar.Event
	for _, ev := range allEvents {
		evStart := ev.StartAt.In(loc)
		evEnd := ev.EndAt.In(loc)
		if ev.AllDay {
			evStart = time.Date(ev.StartAt.Year(), ev.StartAt.Month(), ev.StartAt.Day(), 0, 0, 0, 0, loc)
			evEnd = time.Date(ev.EndAt.Year(), ev.EndAt.Month(), ev.EndAt.Day(), 0, 0, 0, 0, loc)
		}
		if evStart.Before(tomorrowStart) && evEnd.After(todayStart) {
			todayEvents = append(todayEvents, ev)
		}
		if evStart.Before(dayAfter) && evEnd.After(tomorrowStart) {
			tomorrowEvents = append(tomorrowEvents, ev)
		}
	}

	// Chores progress for today
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	dayChores, _ := s.Chores.ListForDate(r.Context(), p.HouseholdID, todayStart)
	byMember := make(map[string][]chores.Chore)
	for _, c := range dayChores {
		byMember[c.MemberID] = append(byMember[c.MemberID], c)
	}
	choreCols := make([]templates.MemberChoreColumn, 0, len(mems))
	for _, m := range mems {
		mc := byMember[m.ID]
		done := 0
		for _, c := range mc {
			if c.Completed {
				done++
			}
		}
		choreCols = append(choreCols, templates.MemberChoreColumn{
			Member:    m,
			Chores:    mc,
			DoneCount: done,
		})
	}

	// Today's meals
	weekStartDay := 0
	if shell.Household != nil && shell.Household.WeekStartDay == 1 {
		weekStartDay = 1
	}
	weekStart := startOfWeek(now, weekStartDay)
	mealGrid, _ := s.Meals.ListWeek(r.Context(), p.HouseholdID, weekStart)
	todayKey := todayStart.Format("2006-01-02")
	todayMeals := make(map[string]meals.MealPlan)
	for _, slot := range []string{"breakfast", "lunch", "dinner", "snack"} {
		if mp, ok := mealGrid[todayKey+"|"+slot]; ok {
			todayMeals[slot] = mp
		}
	}

	// Primary grocery list snapshot
	allLists, _ := s.Lists.ListAll(r.Context(), p.HouseholdID)
	var primaryGrocery *lists.List
	for i := range allLists {
		if allLists[i].Kind == "grocery" {
			primaryGrocery = &allLists[i]
			break
		}
	}
	if primaryGrocery == nil && len(allLists) > 0 {
		primaryGrocery = &allLists[0]
	}
	var groceryItems []lists.Item
	if primaryGrocery != nil {
		rawItems, _ := s.Lists.ListItems(r.Context(), p.HouseholdID, primaryGrocery.ID)
		for _, it := range rawItems {
			if !it.Checked {
				groceryItems = append(groceryItems, it)
			}
		}
	}

	// Family locations (only those with a reported location)
	var locatedMembers []location.MemberLocation
	if s.Location != nil {
		allLocs, _ := s.Location.ListMemberLocations(r.Context(), p.HouseholdID)
		for _, ml := range allLocs {
			if ml.HasLocation {
				locatedMembers = append(locatedMembers, ml)
			}
		}
	}

	// Pinned Fridge Notes & Event Countdowns
	var countdowns, stickyNotes []notes.Note
	if s.Notes != nil {
		allNotes, _ := s.Notes.List(r.Context(), p.HouseholdID)
		for _, n := range allNotes {
			if n.Kind == "countdown" {
				countdowns = append(countdowns, n)
			} else {
				stickyNotes = append(stickyNotes, n)
			}
		}
	}

	greeting := "Good evening"
	if now.Hour() < 12 {
		greeting = "Good morning"
	} else if now.Hour() < 17 {
		greeting = "Good afternoon"
	}

	return templates.TodayData{
		Shell:          shell,
		Greeting:       greeting,
		Now:            now,
		DateKey:        todayKey,
		Loc:            loc,
		TodayEvents:    todayEvents,
		TomorrowEvents: tomorrowEvents,
		ChoreColumns:   choreCols,
		TodayMeals:     todayMeals,
		GroceryList:    primaryGrocery,
		GroceryItems:   groceryItems,
		LocatedMembers: locatedMembers,
		Countdowns:     countdowns,
		StickyNotes:    stickyNotes,
		CanAdmin:       p.CanAdmin(),
	}
}

func (s *Server) handleToday(w http.ResponseWriter, r *http.Request) {
	data := s.buildTodayData(r)
	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.TodayBoard(data))
		return
	}
	s.render(w, r, templates.TodayPage(data))
}

func (s *Server) handleNoteCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Today", "today")
	kind := strings.TrimSpace(r.FormValue("kind"))
	var targetDate *time.Time
	if ds := strings.TrimSpace(r.FormValue("target_date")); ds != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", ds, loc); err == nil {
			targetDate = &parsed
		}
	}
	if err := s.Notes.Create(
		r.Context(), p.HouseholdID,
		kind, r.FormValue("title"), r.FormValue("body"),
		r.FormValue("icon"), r.FormValue("color"), targetDate,
	); err != nil {
		redirectWithFlash(w, r, "/today", "", err.Error())
		return
	}
	msg := "Fridge note pinned!"
	if kind == "countdown" {
		msg = "Countdown added!"
	}
	redirectWithFlash(w, r, "/today", msg, "")
}

func (s *Server) handleNoteDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Notes.Delete(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/today", http.StatusSeeOther)
}
