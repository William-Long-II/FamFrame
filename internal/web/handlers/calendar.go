package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"famframe/internal/auth"
	"famframe/internal/calendar"
	"famframe/internal/web/templates"
)

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	shell, loc := s.shellProps(r, "Calendar", "calendar")

	view := r.URL.Query().Get("view")
	if view != "day" && view != "week" && view != "month" && view != "agenda" {
		view = "week"
	}
	memberFilter := r.URL.Query().Get("member")

	now := time.Now().In(loc)
	todayKey := now.Format("2006-01-02")
	anchor := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if ds := r.URL.Query().Get("date"); ds != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", ds, loc); err == nil {
			anchor = parsed
		}
	}

	weekStartDay := 0
	if shell.Household != nil && shell.Household.WeekStartDay == 1 {
		weekStartDay = 1
	}

	var rangeStart, rangeEnd time.Time
	var prevDate, nextDate, rangeLabel string
	var days []templates.CalendarDayColumn

	switch view {
	case "day":
		rangeStart = anchor
		rangeEnd = anchor.AddDate(0, 0, 1)
		prevDate = anchor.AddDate(0, 0, -1).Format("2006-01-02")
		nextDate = anchor.AddDate(0, 0, 1).Format("2006-01-02")
		rangeLabel = anchor.Format("Monday, January 2, 2006")
		days = []templates.CalendarDayColumn{{
			Date:    anchor,
			DateKey: anchor.Format("2006-01-02"),
			IsToday: anchor.Format("2006-01-02") == todayKey,
			InMonth: true,
		}}

	case "month":
		firstOfMonth := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, loc)
		offset := (int(firstOfMonth.Weekday()) - weekStartDay + 7) % 7
		gridStart := firstOfMonth.AddDate(0, 0, -offset)
		rangeStart = gridStart
		rangeEnd = gridStart.AddDate(0, 0, 42)
		prevDate = firstOfMonth.AddDate(0, -1, 0).Format("2006-01-02")
		nextDate = firstOfMonth.AddDate(0, 1, 0).Format("2006-01-02")
		rangeLabel = firstOfMonth.Format("January 2006")
		for i := 0; i < 42; i++ {
			d := gridStart.AddDate(0, 0, i)
			days = append(days, templates.CalendarDayColumn{
				Date:    d,
				DateKey: d.Format("2006-01-02"),
				IsToday: d.Format("2006-01-02") == todayKey,
				InMonth: d.Month() == anchor.Month(),
			})
		}

	case "agenda":
		rangeStart = anchor
		rangeEnd = anchor.AddDate(0, 0, 14)
		prevDate = anchor.AddDate(0, 0, -14).Format("2006-01-02")
		nextDate = anchor.AddDate(0, 0, 14).Format("2006-01-02")
		rangeLabel = fmt.Sprintf("%s – %s", rangeStart.Format("Jan 2"), rangeEnd.AddDate(0, 0, -1).Format("Jan 2, 2006"))
		for i := 0; i < 14; i++ {
			d := rangeStart.AddDate(0, 0, i)
			days = append(days, templates.CalendarDayColumn{
				Date:    d,
				DateKey: d.Format("2006-01-02"),
				IsToday: d.Format("2006-01-02") == todayKey,
				InMonth: true,
			})
		}

	default: // week (Sunday-Saturday or Monday-Sunday per household setting)
		offset := (int(anchor.Weekday()) - weekStartDay + 7) % 7
		weekStart := anchor.AddDate(0, 0, -offset)
		rangeStart = weekStart
		rangeEnd = weekStart.AddDate(0, 0, 7)
		prevDate = weekStart.AddDate(0, 0, -7).Format("2006-01-02")
		nextDate = weekStart.AddDate(0, 0, 7).Format("2006-01-02")
		rangeLabel = fmt.Sprintf("%s – %s", weekStart.Format("Jan 2"), weekStart.AddDate(0, 0, 6).Format("Jan 2, 2006"))
		for i := 0; i < 7; i++ {
			d := weekStart.AddDate(0, 0, i)
			days = append(days, templates.CalendarDayColumn{
				Date:    d,
				DateKey: d.Format("2006-01-02"),
				IsToday: d.Format("2006-01-02") == todayKey,
				InMonth: true,
			})
		}
	}

	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	conns, _ := s.Calendar.ListConnections(r.Context(), p.HouseholdID)
	events, _ := s.Calendar.ListEvents(r.Context(), p.HouseholdID, rangeStart.UTC(), rangeEnd.UTC(), memberFilter)

	// Place events onto every day column they overlap
	for i := range days {
		dayStart := days[i].Date
		dayEnd := dayStart.AddDate(0, 0, 1)
		for _, ev := range events {
			evStart := ev.StartAt.In(loc)
			evEnd := ev.EndAt.In(loc)
			if ev.AllDay {
				// All-day dates are stored at UTC midnight
				evStart = time.Date(ev.StartAt.Year(), ev.StartAt.Month(), ev.StartAt.Day(), 0, 0, 0, 0, loc)
				evEnd = time.Date(ev.EndAt.Year(), ev.EndAt.Month(), ev.EndAt.Day(), 0, 0, 0, 0, loc)
			}
			if evStart.Before(dayEnd) && evEnd.After(dayStart) {
				days[i].Events = append(days[i].Events, ev)
			}
		}
	}

	data := templates.CalendarData{
		Shell:        shell,
		View:         view,
		AnchorDate:   anchor,
		PrevDate:     prevDate,
		NextDate:     nextDate,
		TodayDate:    todayKey,
		RangeLabel:   rangeLabel,
		MemberFilter: memberFilter,
		Members:      mems,
		Days:         days,
		Events:       events,
		Connections:  conns,
		Loc:          loc,
	}

	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.CalendarBoard(data))
		return
	}
	s.render(w, r, templates.CalendarPage(data))
}

func (s *Server) handleEventNewModal(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "New Event", "calendar")
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	conns, _ := s.Calendar.ListConnections(r.Context(), p.HouseholdID)
	s.render(w, r, templates.EventModal(templates.EventModalData{
		IsEdit:      false,
		DefaultDate: r.URL.Query().Get("date"),
		Members:     mems,
		Connections: conns,
		Loc:         loc,
	}))
}

func (s *Server) handleEventEditModal(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Edit Event", "calendar")
	ev, err := s.Calendar.GetEvent(r.Context(), p.HouseholdID, r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	conns, _ := s.Calendar.ListConnections(r.Context(), p.HouseholdID)
	s.render(w, r, templates.EventModal(templates.EventModalData{
		IsEdit:      true,
		Event:       ev,
		Members:     mems,
		Connections: conns,
		Loc:         loc,
	}))
}

func (s *Server) parseEventForm(r *http.Request, loc *time.Location) calendar.EventInput {
	allDay := r.FormValue("all_day") == "1"
	startAt, err := time.ParseInLocation("2006-01-02T15:04", r.FormValue("start_at"), loc)
	if err != nil {
		startAt = time.Now().In(loc)
	}
	endAt, err := time.ParseInLocation("2006-01-02T15:04", r.FormValue("end_at"), loc)
	if err != nil {
		endAt = startAt.Add(time.Hour)
	}
	if allDay {
		startAt = time.Date(startAt.Year(), startAt.Month(), startAt.Day(), 0, 0, 0, 0, time.UTC)
		endAt = time.Date(endAt.Year(), endAt.Month(), endAt.Day(), 0, 0, 0, 0, time.UTC)
		if !endAt.After(startAt) {
			endAt = startAt.Add(24 * time.Hour)
		}
	} else {
		startAt = startAt.UTC()
		endAt = endAt.UTC()
	}

	var memberID *string
	if mid := strings.TrimSpace(r.FormValue("member_id")); mid != "" {
		memberID = &mid
	}
	var connID *string
	if cid := strings.TrimSpace(r.FormValue("connection_id")); cid != "" {
		connID = &cid
	}

	return calendar.EventInput{
		ConnectionID: connID,
		MemberID:     memberID,
		Title:        r.FormValue("title"),
		Description:  r.FormValue("description"),
		Location:     r.FormValue("location"),
		StartAt:      startAt,
		EndAt:        endAt,
		AllDay:       allDay,
		RRule:        strings.TrimSpace(r.FormValue("rrule")),
	}
}

func (s *Server) handleEventCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Calendar", "calendar")
	in := s.parseEventForm(r, loc)
	if _, err := s.Calendar.CreateEvent(r.Context(), p.HouseholdID, in); err != nil {
		redirectWithFlash(w, r, "/calendar", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/calendar", "Event added.", "")
}

func (s *Server) handleEventUpdate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, loc := s.shellProps(r, "Calendar", "calendar")
	in := s.parseEventForm(r, loc)
	if _, err := s.Calendar.UpdateEvent(r.Context(), p.HouseholdID, r.PathValue("id"), in); err != nil {
		redirectWithFlash(w, r, "/calendar", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/calendar", "Event updated.", "")
}

func (s *Server) handleEventDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Calendar.DeleteEvent(r.Context(), p.HouseholdID, r.PathValue("id")); err != nil {
		redirectWithFlash(w, r, "/calendar", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/calendar", "Event deleted.", "")
}
