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
	rewards, _ := s.Chores.ListRewards(r.Context(), p.HouseholdID)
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

func (s *Server) handleChoreCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Chores", "chores")
	stars, _ := strconv.Atoi(r.FormValue("stars"))
	recurrence := r.FormValue("recurrence")
	dateStr := r.FormValue("date")
	var dueDate *time.Time
	if recurrence == "once" {
		if d, err := time.ParseInLocation("2006-01-02", dateStr, loc); err == nil {
			dueDate = &d
		}
	}
	err := s.Chores.Create(
		r.Context(), p.HouseholdID,
		r.FormValue("member_id"), r.FormValue("title"), r.FormValue("icon"),
		r.FormValue("time_of_day"), recurrence, stars, nil, dueDate,
	)
	target := "/chores?date=" + dateStr
	if err != nil {
		redirectWithFlash(w, r, target, "", err.Error())
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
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
	if err := s.Chores.CreateReward(r.Context(), p.HouseholdID, r.FormValue("title"), r.FormValue("description"), r.FormValue("icon"), cost); err != nil {
		redirectWithFlash(w, r, "/chores?tab=rewards", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/chores?tab=rewards", "Reward added to store!", "")
}

func (s *Server) handleRewardRedeem(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Chores.RedeemReward(r.Context(), p.HouseholdID, r.PathValue("id"), r.FormValue("member_id")); err != nil {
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
