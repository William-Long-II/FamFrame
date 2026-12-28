package handlers

import (
	"net/http"
	"strconv"
	"time"

	"famframe/internal/auth"
	"famframe/internal/chores"
	"famframe/internal/web/templates"
)

func (s *Server) buildChoresData(r *http.Request) templates.ChoresData {
	p := auth.FromContext(r.Context())
	shell, loc := s.shellProps(r, "Chores & Rewards", "chores")

	tab := r.URL.Query().Get("tab")
	if tab != "rewards" {
		tab = "board"
	}

	now := time.Now().In(loc)
	todayKey := now.Format("2006-01-02")
	date := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if ds := r.URL.Query().Get("date"); ds != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", ds, loc); err == nil {
			date = parsed
		}
	}

	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	dayChores, _ := s.Chores.ListForDate(r.Context(), p.HouseholdID, date)
	rewards, _ := s.Chores.ListRewards(r.Context(), p.HouseholdID, now)
	redemptions, _ := s.Chores.ListRedemptions(r.Context(), p.HouseholdID, 15)

	byMember := make(map[string][]chores.Chore)
	for _, c := range dayChores {
		byMember[c.MemberID] = append(byMember[c.MemberID], c)
	}

	cols := make([]templates.MemberChoreColumn, 0, len(mems))
	var emptyCols []templates.MemberChoreColumn
	for _, m := range mems {
		mc := byMember[m.ID]
		done := 0
		for _, c := range mc {
			if c.Completed {
				done++
			}
		}
		col := templates.MemberChoreColumn{
			Member:    m,
			Chores:    mc,
			DoneCount: done,
		}
		if len(mc) > 0 {
			cols = append(cols, col)
		} else {
			emptyCols = append(emptyCols, col)
		}
	}
	cols = append(cols, emptyCols...)

	return templates.ChoresData{
		Shell:       shell,
		Tab:         tab,
		Date:        date,
		DateKey:     date.Format("2006-01-02"),
		PrevDate:    date.AddDate(0, 0, -1).Format("2006-01-02"),
		NextDate:    date.AddDate(0, 0, 1).Format("2006-01-02"),
		TodayDate:   todayKey,
		Columns:     cols,
		Members:     mems,
		Rewards:     rewards,
		Redemptions: redemptions,
		CanAdmin:    p.CanAdmin(),
	}
}

func (s *Server) handleChores(w http.ResponseWriter, r *http.Request) {
	data := s.buildChoresData(r)
	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.ChoresBoard(data))
		return
	}
	s.render(w, r, templates.ChoresPage(data))
}

func parseDaysOfWeek(r *http.Request) []int16 {
	_ = r.ParseForm()
	var days []int16
	for _, s := range r.Form["days_of_week"] {
		if d, err := strconv.Atoi(s); err == nil && d >= 0 && d <= 6 {
			days = append(days, int16(d))
		}
	}
	return days
}

func (s *Server) handleChoreCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Chores", "chores")
	stars, _ := strconv.Atoi(r.FormValue("stars"))
	recurrence := r.FormValue("recurrence")
	dateStr := r.FormValue("date")
	days := parseDaysOfWeek(r)
	var dueDate *time.Time
	if recurrence == "once" {
		if d, err := time.ParseInLocation("2006-01-02", dateStr, loc); err == nil {
			dueDate = &d
		}
	}
	err := s.Chores.Create(
		r.Context(), p.HouseholdID,
		r.FormValue("member_id"), r.FormValue("title"), r.FormValue("icon"),
		r.FormValue("time_of_day"), recurrence, stars, days, dueDate,
	)
	target := "/chores?date=" + dateStr
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) handleChoreUpdate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Chores", "chores")
	stars, _ := strconv.Atoi(r.FormValue("stars"))
	recurrence := r.FormValue("recurrence")
	dateStr := r.FormValue("date")
	days := parseDaysOfWeek(r)
	var dueDate *time.Time
	if recurrence == "once" {
		if d, err := time.ParseInLocation("2006-01-02", dateStr, loc); err == nil {
			dueDate = &d
		}
	}
	err := s.Chores.Update(
		r.Context(), p.HouseholdID, r.PathValue("id"),
		r.FormValue("member_id"), r.FormValue("title"), r.FormValue("icon"),
		r.FormValue("time_of_day"), recurrence, stars, days, dueDate,
	)
	target := "/chores?date=" + dateStr
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	redirectWithFlash(w, r, target, "Chore updated.", "")
}

func (s *Server) handleChoreToggle(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Chores", "chores")
	date := time.Now().In(loc)
	if ds := r.URL.Query().Get("date"); ds != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", ds, loc); err == nil {
			date = parsed
		}
	}
	_, _, _ = s.Chores.ToggleCompletion(r.Context(), p.HouseholdID, r.PathValue("id"), date)
	if r.Header.Get("HX-Request") == "true" {
		data := s.buildChoresData(r)
		s.render(w, r, templates.ChoresBoard(data))
		return
	}
	http.Redirect(w, r, "/chores?date="+date.Format("2006-01-02"), http.StatusSeeOther)
}

func (s *Server) handleChoreDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Chores.Delete(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/chores?date="+r.URL.Query().Get("date"), http.StatusSeeOther)
}

func (s *Server) handleRewardCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	cost, _ := strconv.Atoi(r.FormValue("star_cost"))
	maxRed, _ := strconv.Atoi(r.FormValue("max_redemptions"))
	if err := s.Chores.CreateReward(
		r.Context(), p.HouseholdID,
		r.FormValue("title"), r.FormValue("description"), r.FormValue("icon"),
		cost, maxRed, r.FormValue("reset_period"), r.FormValue("limit_scope"),
	); err != nil {
		redirectWithFlash(w, r, "/chores?tab=rewards", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/chores?tab=rewards", "Reward added to store!", "")
}

func (s *Server) handleRewardUpdate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	cost, _ := strconv.Atoi(r.FormValue("star_cost"))
	maxRed, _ := strconv.Atoi(r.FormValue("max_redemptions"))
	if err := s.Chores.UpdateReward(
		r.Context(), p.HouseholdID, r.PathValue("id"),
		r.FormValue("title"), r.FormValue("description"), r.FormValue("icon"),
		cost, maxRed, r.FormValue("reset_period"), r.FormValue("limit_scope"),
	); err != nil {
		redirectWithFlash(w, r, "/chores?tab=rewards", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/chores?tab=rewards", "Reward updated!", "")
}

func (s *Server) handleStarsAdjust(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	amount, _ := strconv.Atoi(r.FormValue("amount"))
	if amount <= 0 {
		amount = 1
	}
	delta := amount
	if r.FormValue("direction") == "deduct" {
		delta = -amount
	}
	tab := r.FormValue("tab")
	if tab != "rewards" {
		tab = "board"
	}
	target := "/chores?tab=" + tab
	if ds := r.FormValue("date"); ds != "" {
		target += "&date=" + ds
	}
	if err := s.Chores.AdjustStars(r.Context(), p.HouseholdID, r.FormValue("member_id"), delta, r.FormValue("reason")); err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	redirectWithFlash(w, r, target, "Balance updated!", "")
}

func (s *Server) handleRewardRedeem(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Chores", "chores")
	if err := s.Chores.RedeemReward(r.Context(), p.HouseholdID, r.PathValue("id"), r.FormValue("member_id"), time.Now().In(loc)); err != nil {
		redirectWithFlash(w, r, "/chores?tab=rewards", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/chores?tab=rewards", "Reward redeemed! 🎉", "")
}

func (s *Server) handleRewardDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Chores.DeleteReward(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/chores?tab=rewards", http.StatusSeeOther)
}
