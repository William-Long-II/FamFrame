package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"famframe/internal/auth"
	"famframe/internal/web/templates"

	qrcode "github.com/skip2/go-qrcode"
)

func (s *Server) buildMapData(r *http.Request) templates.MapData {
	p := auth.FromContext(r.Context())
	shell, loc := s.shellProps(r, "Family Map & Bus", "map")

	locs, _ := s.Location.ListMemberLocations(r.Context(), p.HouseholdID)
	places, _ := s.Location.ListPlaces(r.Context(), p.HouseholdID)
	busEvents, _ := s.Location.ListBusEvents(r.Context(), p.HouseholdID, time.Now().Add(-24*time.Hour), 20)
	busToken, _ := s.Location.EnsureBusWebhookToken(r.Context(), p.HouseholdID)

	defaultLat, defaultLon := 39.8283, -98.5795 // Continental US center fallback
	defaultZoom := 4
	if shell.Household != nil && (shell.Household.WeatherLat != 0 || shell.Household.WeatherLon != 0) {
		defaultLat = shell.Household.WeatherLat
		defaultLon = shell.Household.WeatherLon
		defaultZoom = 12
	}

	return templates.MapData{
		Shell:           shell,
		Members:         locs,
		Places:          places,
		BusEvents:       busEvents,
		BusWebhookToken: busToken,
		BaseURL:         s.Cfg.BaseURL,
		Loc:             loc,
		Now:             time.Now().In(loc),
		DefaultLat:      defaultLat,
		DefaultLon:      defaultLon,
		DefaultZoom:     defaultZoom,
		CanAdmin:        p.CanAdmin(),
	}
}

func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
	data := s.buildMapData(r)
	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.MapStatusPanels(data))
		return
	}
	s.render(w, r, templates.MapPage(data))
}

func (s *Server) handleBusBannerPartial(w http.ResponseWriter, r *http.Request) {
	shell, _ := s.shellProps(r, "", "")
	s.render(w, r, templates.BusAlertBanner(shell))
}

func (s *Server) handleMapCheckIn(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(r.FormValue("lat")), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(r.FormValue("lon")), 64)
	acc, _ := strconv.ParseFloat(strings.TrimSpace(r.FormValue("accuracy")), 64)
	memberID := strings.TrimSpace(r.FormValue("member_id"))
	if err1 != nil || err2 != nil || memberID == "" {
		redirectWithFlash(w, r, "/map", "", "Could not read GPS coordinates from your browser.")
		return
	}
	if err := s.Location.ReportByMemberID(r.Context(), p.HouseholdID, memberID, lat, lon, acc, -1, 0, "web"); err != nil {
		redirectWithFlash(w, r, "/map", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/map", "Location updated!", "")
}

func (s *Server) handlePlaceCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	name := strings.TrimSpace(r.FormValue("name"))
	icon := strings.TrimSpace(r.FormValue("icon"))
	radius, _ := strconv.Atoi(r.FormValue("radius_m"))

	latStr := strings.TrimSpace(r.FormValue("lat"))
	lonStr := strings.TrimSpace(r.FormValue("lon"))
	addr := strings.TrimSpace(r.FormValue("address"))

	var lat, lon float64
	var err error
	if latStr != "" && lonStr != "" {
		var err1, err2 error
		lat, err1 = strconv.ParseFloat(latStr, 64)
		lon, err2 = strconv.ParseFloat(lonStr, 64)
		if err1 != nil || err2 != nil {
			redirectWithFlash(w, r, "/map", "", "Invalid latitude/longitude.")
			return
		}
	} else {
		lat, lon, err = s.Location.GeocodeAddress(r.Context(), addr)
		if err != nil {
			redirectWithFlash(w, r, "/map", "", err.Error())
			return
		}
	}

	if err := s.Location.CreatePlace(r.Context(), p.HouseholdID, name, icon, lat, lon, radius); err != nil {
		redirectWithFlash(w, r, "/map", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/map", "Saved place added!", "")
}

func (s *Server) handlePlaceDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Location.DeletePlace(r.Context(), p.HouseholdID, r.PathValue("id"))
	redirectWithFlash(w, r, "/map", "Saved place removed.", "")
}

func (s *Server) handleBusTest(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = "Where's The Bus"
	}
	body := strings.TrimSpace(r.FormValue("body"))
	if _, err := s.Location.RecordBusNotification(r.Context(), p.HouseholdID, title, body); err != nil {
		redirectWithFlash(w, r, "/map", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/map", "Bus alert received and parsed!", "")
}

func (s *Server) handleBusEventDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Location.DeleteBusEvent(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/map", http.StatusSeeOther)
}

func (s *Server) handleBusClear(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Location.ClearBusEvents(r.Context(), p.HouseholdID)
	redirectWithFlash(w, r, "/map", "Cleared bus alerts.", "")
}

func (s *Server) handleBusRotateToken(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if _, err := s.Location.RotateBusWebhookToken(r.Context(), p.HouseholdID); err != nil {
		redirectWithFlash(w, r, "/map", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/map", "Generated new bus webhook URL.", "")
}

func (s *Server) handleMemberBusAliases(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Location.UpdateMemberBusAliases(r.Context(), p.HouseholdID, r.PathValue("id"), r.FormValue("bus_aliases")); err != nil {
		redirectWithFlash(w, r, "/map", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/map", "Bus aliases saved.", "")
}

func (s *Server) handleMemberRotateLocationToken(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if _, err := s.Location.RotateMemberToken(r.Context(), p.HouseholdID, r.PathValue("id")); err != nil {
		redirectWithFlash(w, r, "/map", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/map", "Generated new OwnTracks/webhook URL for member.", "")
}

func (s *Server) handleMemberLocationQR(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_, tok, err := s.Location.GetMemberToken(r.Context(), p.HouseholdID, r.PathValue("id"))
	if err != nil || tok == "" {
		http.NotFound(w, r)
		return
	}
	endpoint := s.Cfg.BaseURL + "/api/location/owntracks/" + tok
	pngBytes, err := qrcode.Encode(endpoint, qrcode.Medium, 220)
	if err != nil {
		http.Error(w, "qr failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pngBytes)
}

// --- Public Token-Authenticated Webhooks ---

// handleOwnTracksWebhook accepts OwnTracks HTTP mode POST payloads:
// {"_type":"location","lat":28.53,"lon":-81.37,"acc":10,"batt":85,"vel":3}
func (s *Server) handleOwnTracksWebhook(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	var payload struct {
		Type string  `json:"_type"`
		Lat  float64 `json:"lat"`
		Lon  float64 `json:"lon"`
		Acc  float64 `json:"acc"`
		Batt *int    `json:"batt"`
		Vel  float64 `json:"vel"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if payload.Type != "" && payload.Type != "location" {
		// OwnTracks sends non-location messages (e.g. "transition", "status"); acknowledge cleanly.
		_, _ = w.Write([]byte("[]"))
		return
	}
	batt := -1
	if payload.Batt != nil {
		batt = *payload.Batt
	}
	if err := s.Location.ReportByToken(r.Context(), token, payload.Lat, payload.Lon, payload.Acc, batt, payload.Vel, "owntracks"); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	_, _ = w.Write([]byte("[]"))
}

// handleGenericLocationWebhook accepts JSON or form POSTs from Tasker, MacroDroid, Home Assistant, or Shortcuts.
func (s *Server) handleGenericLocationWebhook(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	var lat, lon, acc, speed float64
	batt := -1
	var hasCoords bool

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		var m map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&m); err == nil {
			lat, hasCoords = jsonFloat(m, "lat", "latitude")
			var okLon bool
			lon, okLon = jsonFloat(m, "lon", "lng", "longitude")
			hasCoords = hasCoords && okLon
			acc, _ = jsonFloat(m, "acc", "accuracy")
			speed, _ = jsonFloat(m, "vel", "speed")
			if b, ok := jsonFloat(m, "batt", "battery"); ok {
				batt = int(b)
			}
		}
	} else {
		_ = r.ParseForm()
		latS := firstNonEmpty(r.FormValue("lat"), r.FormValue("latitude"))
		lonS := firstNonEmpty(r.FormValue("lon"), r.FormValue("lng"), r.FormValue("longitude"))
		var err1, err2 error
		lat, err1 = strconv.ParseFloat(latS, 64)
		lon, err2 = strconv.ParseFloat(lonS, 64)
		hasCoords = err1 == nil && err2 == nil && latS != "" && lonS != ""
		acc, _ = strconv.ParseFloat(firstNonEmpty(r.FormValue("acc"), r.FormValue("accuracy")), 64)
		if bs := firstNonEmpty(r.FormValue("batt"), r.FormValue("battery")); bs != "" {
			if bv, err := strconv.Atoi(bs); err == nil {
				batt = bv
			}
		}
	}

	if !hasCoords {
		http.Error(w, "lat and lon are required", http.StatusBadRequest)
		return
	}
	if err := s.Location.ReportByToken(r.Context(), token, lat, lon, acc, batt, speed, "webhook"); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// handleBusWebhook accepts Android forwarded Where'sTheBus / school bus notifications (JSON, form, or plain text).
func (s *Server) handleBusWebhook(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	var title, msg string

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	switch {
	case strings.Contains(ct, "application/json"):
		var m map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&m); err == nil {
			title = jsonString(m, "title", "app", "sender")
			msg = jsonString(m, "body", "text", "message", "content")
		}
	case strings.Contains(ct, "application/x-www-form-urlencoded"), strings.Contains(ct, "multipart/form-data"):
		_ = r.ParseForm()
		title = firstNonEmpty(r.FormValue("title"), r.FormValue("app"), r.FormValue("sender"))
		msg = firstNonEmpty(r.FormValue("body"), r.FormValue("text"), r.FormValue("message"))
	default:
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		raw := strings.TrimSpace(string(b))
		// Also try JSON even if Content-Type wasn't set by MacroDroid/Tasker
		if strings.HasPrefix(raw, "{") {
			var m map[string]any
			if err := json.Unmarshal([]byte(raw), &m); err == nil {
				title = jsonString(m, "title", "app", "sender")
				msg = jsonString(m, "body", "text", "message", "content")
			}
		}
		if msg == "" && title == "" {
			msg = raw
		}
	}

	ev, err := s.Location.IngestBusWebhookByToken(r.Context(), token, title, msg)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "invalid") {
			code = http.StatusUnauthorized
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":     true,
		"id":     ev.ID,
		"member": ev.MemberName,
		"status": ev.Status,
		"bus":    ev.BusLabel,
	})
}

func jsonFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch t := v.(type) {
			case float64:
				return t, true
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
					return f, true
				}
			}
		}
	}
	return 0, false
}

func jsonString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
