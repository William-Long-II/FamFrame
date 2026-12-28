package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"famframe/internal/auth"
	"famframe/internal/web/templates"
)

func (s *Server) handleOnboarding(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	step, _ := strconv.Atoi(r.URL.Query().Get("step"))
	if step < 1 || step > 4 {
		step = 1
	}

	shell, _ := s.shellProps(r, "Quick Setup", "settings")
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	conns, _ := s.Calendar.ListConnections(r.Context(), p.HouseholdID)
	kiosks, _ := s.Auth.ListKioskDevices(r.Context(), p.HouseholdID)
	choreCount := s.Chores.CountActive(r.Context(), p.HouseholdID)

	kidCount := 0
	for _, m := range mems {
		if m.Role == "kid" {
			kidCount++
		}
	}

	var pairing *auth.PairingCode
	var pairingURL string
	if step == 4 {
		if qCode := strings.TrimSpace(r.URL.Query().Get("pair_code")); qCode != "" {
			if active, err := s.Auth.GetActivePairingCode(r.Context(), p.HouseholdID, qCode); err == nil && active != nil {
				pairing = active
			}
		}
		if pairing == nil && len(kiosks) == 0 {
			if pc, err := s.Auth.CreatePairingCode(r.Context(), p.HouseholdID, "Kitchen Wall Frame"); err == nil {
				pairing = pc
			}
		}
		if pairing != nil {
			pairingURL = s.Cfg.BaseURL + "/pair?code=" + url.QueryEscape(pairing.Code)
		}
	}

	s.render(w, r, templates.OnboardingPage(templates.OnboardingData{
		Shell:          shell,
		Step:           step,
		Members:        mems,
		Connections:    conns,
		KioskDevices:   kiosks,
		KidCount:       kidCount,
		HasChores:      choreCount > 0,
		NewPairingCode: pairing,
		PairingURL:     pairingURL,
		BaseURL:        s.Cfg.BaseURL,
	}))
}

func (s *Server) handleOnboardingStep1(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	cur, err := s.Auth.GetHousehold(r.Context(), p.HouseholdID)
	if err != nil {
		redirectWithFlash(w, r, "/onboarding?step=1", "", err.Error())
		return
	}

	if v := strings.TrimSpace(r.FormValue("name")); v != "" {
		cur.Name = v
	}
	if v := strings.TrimSpace(r.FormValue("timezone")); v != "" {
		cur.Timezone = v
	}
	if v := strings.TrimSpace(r.FormValue("temp_unit")); v == "celsius" || v == "fahrenheit" {
		cur.TempUnit = v
	}
	cur.Clock24h = r.FormValue("clock_24h") == "1"
	if r.FormValue("week_start_day") == "1" {
		cur.WeekStartDay = 1
	} else {
		cur.WeekStartDay = 0
	}
	if v := strings.TrimSpace(r.FormValue("accent_color")); v != "" {
		cur.AccentColor = v
	}
	if v := strings.TrimSpace(r.FormValue("default_view")); v == "today" || v == "calendar" {
		cur.DefaultView = v
	}

	newCity := strings.TrimSpace(r.FormValue("weather_city"))
	if newCity == "" {
		cur.WeatherCity = ""
		cur.WeatherLat = 0
		cur.WeatherLon = 0
	} else if !strings.EqualFold(newCity, cur.WeatherCity) || (cur.WeatherLat == 0 && cur.WeatherLon == 0) {
		if geo, err := s.Weather.GeocodeCity(r.Context(), newCity); err == nil {
			cur.WeatherCity = geo.Name
			if geo.Admin1 != "" {
				cur.WeatherCity = geo.Name + ", " + geo.Admin1
			}
			cur.WeatherLat = geo.Latitude
			cur.WeatherLon = geo.Longitude
		} else {
			cur.WeatherCity = newCity
		}
	}

	if err := s.Auth.UpdateHouseholdSettings(r.Context(), *cur); err != nil {
		redirectWithFlash(w, r, "/onboarding?step=1", "", err.Error())
		return
	}
	s.Broker.Publish(p.HouseholdID, "settings", "refresh")
	http.Redirect(w, r, "/onboarding?step=2", http.StatusSeeOther)
}

func (s *Server) handleOnboardingMemberAdd(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if _, err := s.Members.Create(
		r.Context(), p.HouseholdID,
		r.FormValue("name"), r.FormValue("color"),
		r.FormValue("avatar_emoji"), r.FormValue("role"),
	); err != nil {
		redirectWithFlash(w, r, "/onboarding?step=2", "", err.Error())
		return
	}
	s.Broker.Publish(p.HouseholdID, "chores", "refresh")
	s.Broker.Publish(p.HouseholdID, "calendar", "refresh")
	redirectWithFlash(w, r, "/onboarding?step=2", "Added family member!", "")
}

func (s *Server) handleOnboardingMemberDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Members.Delete(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/onboarding?step=2", http.StatusSeeOther)
}

func (s *Server) handleOnboardingStep2(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if r.FormValue("seed_starters") == "1" {
		mems, _ := s.Members.List(r.Context(), p.HouseholdID)
		var targetIDs []string
		for _, m := range mems {
			if m.Role == "kid" {
				targetIDs = append(targetIDs, m.ID)
			}
		}
		if len(targetIDs) == 0 && len(mems) > 0 {
			targetIDs = append(targetIDs, mems[0].ID)
		}
		if n, err := s.Chores.SeedStarters(r.Context(), p.HouseholdID, targetIDs); err == nil && n > 0 {
			redirectWithFlash(w, r, "/onboarding?step=3", fmt.Sprintf("Added %d starter chores & sample rewards!", n), "")
			return
		}
	}
	http.Redirect(w, r, "/onboarding?step=3", http.StatusSeeOther)
}

func (s *Server) handleOnboardingAddICS(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var memberID *string
	if mid := strings.TrimSpace(r.FormValue("member_id")); mid != "" {
		memberID = &mid
	}
	if _, err := s.Calendar.AddICSConnection(
		r.Context(), p.HouseholdID, memberID,
		r.FormValue("name"), r.FormValue("ics_url"), r.FormValue("color"),
	); err != nil {
		redirectWithFlash(w, r, "/onboarding?step=3", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/onboarding?step=3", "Calendar connected and syncing!", "")
}

func (s *Server) handleOnboardingPairCode(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	code, err := s.Auth.CreatePairingCode(r.Context(), p.HouseholdID, r.FormValue("device_name"))
	if err != nil {
		redirectWithFlash(w, r, "/onboarding?step=4", "", err.Error())
		return
	}
	http.Redirect(w, r, "/onboarding?step=4&pair_code="+url.QueryEscape(code.Code), http.StatusSeeOther)
}

func (s *Server) handleOnboardingComplete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Auth.SetOnboardingCompleted(r.Context(), p.HouseholdID, true)
	target := "/today"
	if h, err := s.Auth.GetHousehold(r.Context(), p.HouseholdID); err == nil && h.DefaultView == "calendar" {
		target = "/calendar"
	}
	redirectWithFlash(w, r, target, "Your FamFrame hub is ready! Welcome home.", "")
}
