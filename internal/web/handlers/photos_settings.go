package handlers

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"famframe/internal/auth"
	"famframe/internal/calendar"
	"famframe/internal/crypto"
	"famframe/internal/photos"
	"famframe/internal/version"
	"famframe/internal/web/templates"

	qrcode "github.com/skip2/go-qrcode"
)

const oauthStateCookie = "ff_oauth_state"

// --- Photos ---

func (s *Server) handlePhotos(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	shell, _ := s.shellProps(r, "Photo Frame", "photos")
	albumID := r.URL.Query().Get("album")
	albums, _ := s.Photos.ListAlbums(r.Context(), p.HouseholdID)
	photoList, _ := s.Photos.ListPhotos(r.Context(), p.HouseholdID, albumID)
	syncCfg := s.Photos.GetSyncConfig(r.Context(), p.HouseholdID)

	data := templates.PhotosData{
		Shell:         shell,
		Albums:        albums,
		ActiveAlbumID: albumID,
		Photos:        photoList,
		Sync:          syncCfg,
		CanAdmin:      p.CanAdmin(),
	}
	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, templates.PhotosBoard(data))
		return
	}
	s.render(w, r, templates.PhotosPage(data))
}

func (s *Server) handleAlbumCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Photos.CreateAlbum(r.Context(), p.HouseholdID, r.FormValue("name")); err != nil {
		redirectWithFlash(w, r, "/photos", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/photos", "Album created!", "")
}

func (s *Server) handleAlbumToggleScreensaver(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Photos.ToggleAlbumScreensaver(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/photos", http.StatusSeeOther)
}

func (s *Server) handlePhotoUpload(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := r.ParseMultipartForm(48 << 20); err != nil {
		redirectWithFlash(w, r, "/photos", "", "Upload too large or invalid form.")
		return
	}
	var albumID *string
	if aid := strings.TrimSpace(r.FormValue("album_id")); aid != "" {
		albumID = &aid
	}
	caption := r.FormValue("caption")

	files := r.MultipartForm.File["photos"]
	uploaded := 0
	duplicates := 0
	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			continue
		}
		_, err = s.Photos.Upload(r.Context(), p.HouseholdID, albumID, caption, f)
		f.Close()
		if err == nil {
			uploaded++
		} else if errors.Is(err, photos.ErrDuplicatePhoto) {
			duplicates++
		}
	}
	if uploaded == 0 && duplicates > 0 {
		redirectWithFlash(w, r, "/photos", fmt.Sprintf("Skipped %d duplicate photo(s) already in your family frame.", duplicates), "")
		return
	}
	if uploaded == 0 {
		redirectWithFlash(w, r, "/photos", "", "No valid photos were uploaded (use JPEG, PNG, WebP, or GIF).")
		return
	}
	if duplicates > 0 {
		redirectWithFlash(w, r, "/photos", fmt.Sprintf("Uploaded %d photo(s) (%d duplicate(s) skipped).", uploaded, duplicates), "")
		return
	}
	redirectWithFlash(w, r, "/photos", fmt.Sprintf("Uploaded %d photo(s) to your family frame!", uploaded), "")
}

func (s *Server) handlePhotoRotate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Photos.Rotate90(r.Context(), p.HouseholdID, r.PathValue("id")); err != nil {
		redirectWithFlash(w, r, "/photos", "", "Could not rotate photo: "+err.Error())
		return
	}
	http.Redirect(w, r, "/photos", http.StatusSeeOther)
}

func (s *Server) handlePhotoFrameSettings(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	cur, err := s.Auth.GetHousehold(r.Context(), p.HouseholdID)
	if err != nil {
		redirectWithFlash(w, r, "/photos", "", err.Error())
		return
	}
	if v, err := strconv.Atoi(r.FormValue("screensaver_interval_sec")); err == nil && v >= 5 && v <= 300 {
		cur.ScreensaverIntervalSec = v
	}
	if v, err := strconv.Atoi(r.FormValue("screensaver_minutes")); err == nil && v >= 0 && v <= 120 {
		cur.ScreensaverMinutes = v
	}
	if v := strings.TrimSpace(r.FormValue("screensaver_order")); v == "random" || v == "newest" || v == "oldest" {
		cur.ScreensaverOrder = v
	}
	if v := strings.TrimSpace(r.FormValue("screensaver_fit")); v == "blur_fit" || v == "cover" || v == "contain" {
		cur.ScreensaverFit = v
	}
	if err := s.Auth.UpdateHouseholdSettings(r.Context(), *cur); err != nil {
		redirectWithFlash(w, r, "/photos", "", err.Error())
		return
	}
	s.Broker.Publish(p.HouseholdID, "settings", "refresh")
	redirectWithFlash(w, r, "/photos", "Slideshow settings saved!", "")
}

func (s *Server) handleSaveImmichConfig(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Photos.SaveImmichConfig(
		r.Context(), p.HouseholdID,
		r.FormValue("immich_url"), r.FormValue("immich_api_key"), r.FormValue("immich_album_id"),
	); err != nil {
		redirectWithFlash(w, r, "/photos", "", err.Error())
		return
	}
	if strings.TrimSpace(r.FormValue("immich_url")) == "" {
		redirectWithFlash(w, r, "/photos", "Immich sync disconnected.", "")
		return
	}
	n, err := s.Photos.SyncImmich(r.Context(), p.HouseholdID)
	if err != nil {
		redirectWithFlash(w, r, "/photos", "", "Saved Immich settings, but sync failed: "+err.Error())
		return
	}
	redirectWithFlash(w, r, "/photos", fmt.Sprintf("Immich connected! Imported %d new photo(s) (auto-syncs every 15 min).", n), "")
}

func (s *Server) handlePhotosSyncNow(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	n, err := s.Photos.SyncAllSources(r.Context(), p.HouseholdID)
	if err != nil {
		redirectWithFlash(w, r, "/photos", "", "Photo sync error: "+err.Error())
		return
	}
	if n == 0 {
		redirectWithFlash(w, r, "/photos", "Photo sync complete — everything is up to date!", "")
		return
	}
	redirectWithFlash(w, r, "/photos", fmt.Sprintf("Imported %d new photo(s)!", n), "")
}

func (s *Server) handlePhotoDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Photos.Delete(r.Context(), p.HouseholdID, r.PathValue("id"))
	http.Redirect(w, r, "/photos", http.StatusSeeOther)
}

func (s *Server) handlePhotoFile(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	fullPath, err := s.Photos.FilePath(p.HouseholdID, r.PathValue("filename"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, fullPath)
}

// --- Settings ---

func normalizeSettingsTab(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "family", "calendars", "display", "kiosk", "security":
		return strings.ToLower(strings.TrimSpace(t))
	default:
		return ""
	}
}

func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, pairing *auth.PairingCode) {
	p := auth.FromContext(r.Context())
	shell, _ := s.shellProps(r, "Settings", "settings")
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	conns, _ := s.Calendar.ListConnections(r.Context(), p.HouseholdID)
	kiosks, _ := s.Auth.ListKioskDevices(r.Context(), p.HouseholdID)
	users, _ := s.Auth.ListUsers(r.Context(), p.HouseholdID)

	if pairing == nil {
		if qCode := strings.TrimSpace(r.URL.Query().Get("pair_code")); qCode != "" {
			if active, err := s.Auth.GetActivePairingCode(r.Context(), p.HouseholdID, qCode); err == nil && active != nil {
				pairing = active
			}
		}
	}

	activeTab := normalizeSettingsTab(r.URL.Query().Get("tab"))
	if activeTab == "" {
		if pairing != nil || strings.TrimSpace(r.URL.Query().Get("pair_code")) != "" {
			activeTab = "kiosk"
		} else {
			activeTab = "family"
		}
	}

	var pairingURL string
	if pairing != nil {
		pairingURL = s.Cfg.BaseURL + "/pair?code=" + url.QueryEscape(pairing.Code)
	}

	var upd version.UpdateInfo
	if s.Updates != nil {
		upd = s.Updates.Get(r.Context(), false)
	} else {
		upd = version.UpdateInfo{Current: version.Version, ReleaseURL: version.RepoURL + "/releases"}
	}

	oauthStatus := s.Calendar.OAuthStatus(r.Context(), p.HouseholdID)
	oidcStatus := s.Auth.GetOIDCStatus(r.Context(), p.HouseholdID)

	s.render(w, r, templates.SettingsPage(templates.SettingsData{
		Shell:             shell,
		ActiveTab:         activeTab,
		Members:           mems,
		Connections:       conns,
		KioskDevices:      kiosks,
		Users:             users,
		UpdateInfo:        upd,
		OAuth:             oauthStatus,
		OIDC:              oidcStatus,
		NewPairingCode:    pairing,
		PairingURL:        pairingURL,
		GoogleConfigured:  oauthStatus.GoogleConfigured,
		OutlookConfigured: oauthStatus.OutlookConfigured,
		BaseURL:           s.Cfg.BaseURL,
	}))
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	s.renderSettings(w, r, nil)
}

func (s *Server) handleUpdateHousehold(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	cur, err := s.Auth.GetHousehold(r.Context(), p.HouseholdID)
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=display", "", err.Error())
		return
	}

	cur.Name = strings.TrimSpace(r.FormValue("name"))
	cur.Timezone = r.FormValue("timezone")
	cur.TempUnit = r.FormValue("temp_unit")
	if v, err := strconv.Atoi(r.FormValue("screensaver_minutes")); err == nil && v >= 0 {
		cur.ScreensaverMinutes = v
	}
	if v, err := strconv.Atoi(r.FormValue("screensaver_interval_sec")); err == nil && v >= 5 {
		cur.ScreensaverIntervalSec = v
	}
	cur.SleepEnabled = r.FormValue("sleep_enabled") == "1"
	if v := r.FormValue("sleep_start"); v != "" {
		cur.SleepStart = v
	}
	if v := r.FormValue("sleep_end"); v != "" {
		cur.SleepEnd = v
	}
	if v := strings.TrimSpace(r.FormValue("accent_color")); v != "" {
		cur.AccentColor = v
	}
	cur.Clock24h = r.FormValue("clock_24h") == "1"
	if v := strings.TrimSpace(r.FormValue("reward_unit")); v != "" {
		cur.RewardUnit = v
	}
	if v := strings.TrimSpace(r.FormValue("reward_icon")); v != "" {
		cur.RewardIcon = v
	}
	if v := strings.TrimSpace(r.FormValue("default_view")); v == "today" || v == "calendar" {
		cur.DefaultView = v
	}
	if v := strings.TrimSpace(r.FormValue("screensaver_fit")); v == "blur_fit" || v == "cover" || v == "contain" {
		cur.ScreensaverFit = v
	}
	if v := strings.TrimSpace(r.FormValue("screensaver_order")); v == "random" || v == "newest" || v == "oldest" {
		cur.ScreensaverOrder = v
	}
	if r.FormValue("week_start_day") == "1" {
		cur.WeekStartDay = 1
	} else {
		cur.WeekStartDay = 0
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
		redirectWithFlash(w, r, "/settings?tab=display", "", err.Error())
		return
	}
	s.Broker.Publish(p.HouseholdID, "settings", "refresh")
	redirectWithFlash(w, r, "/settings?tab=display", "Household & display settings saved!", "")
}

func (s *Server) handleUpdatePIN(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Auth.UpdateParentPIN(r.Context(), p.HouseholdID, r.FormValue("pin")); err != nil {
		redirectWithFlash(w, r, "/settings?tab=kiosk", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=kiosk", "Parent PIN updated.", "")
}

func (s *Server) handleMemberCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if _, err := s.Members.Create(
		r.Context(), p.HouseholdID,
		r.FormValue("name"), r.FormValue("color"),
		r.FormValue("avatar_emoji"), r.FormValue("role"),
	); err != nil {
		redirectWithFlash(w, r, "/settings?tab=family", "", err.Error())
		return
	}
	s.Broker.Publish(p.HouseholdID, "chores", "refresh")
	s.Broker.Publish(p.HouseholdID, "calendar", "refresh")
	redirectWithFlash(w, r, "/settings?tab=family", "Family member added!", "")
}

func (s *Server) handleMemberUpdate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Members.Update(
		r.Context(), p.HouseholdID, r.PathValue("id"),
		r.FormValue("name"), r.FormValue("color"),
		r.FormValue("avatar_emoji"), r.FormValue("role"),
	); err != nil {
		redirectWithFlash(w, r, "/settings?tab=family", "", err.Error())
		return
	}
	s.Broker.Publish(p.HouseholdID, "chores", "refresh")
	s.Broker.Publish(p.HouseholdID, "calendar", "refresh")
	redirectWithFlash(w, r, "/settings?tab=family", "Family member updated!", "")
}

func (s *Server) handleMemberDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Members.Delete(r.Context(), p.HouseholdID, r.PathValue("id"))
	redirectWithFlash(w, r, "/settings?tab=family", "Family member removed.", "")
}

func (s *Server) handleCreatePairCode(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	code, err := s.Auth.CreatePairingCode(r.Context(), p.HouseholdID, r.FormValue("device_name"))
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=kiosk", "", err.Error())
		return
	}
	http.Redirect(w, r, "/settings?tab=kiosk&pair_code="+url.QueryEscape(code.Code), http.StatusSeeOther)
}

func (s *Server) handleKioskQR(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	code := strings.TrimSpace(r.PathValue("code"))
	active, err := s.Auth.GetActivePairingCode(r.Context(), p.HouseholdID, code)
	if err != nil || active == nil {
		http.NotFound(w, r)
		return
	}
	pairURL := s.Cfg.BaseURL + "/pair?code=" + url.QueryEscape(active.Code)
	pngBytes, err := qrcode.Encode(pairURL, qrcode.Medium, 240)
	if err != nil {
		http.Error(w, "qr generation failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pngBytes)
}

func (s *Server) handleRevokeKiosk(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Auth.RevokeKioskDevice(r.Context(), p.HouseholdID, r.PathValue("id"))
	redirectWithFlash(w, r, "/settings?tab=kiosk", "Wall display revoked.", "")
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Auth.CreateAdultUser(
		r.Context(), p.HouseholdID,
		r.FormValue("name"), r.FormValue("email"),
		r.FormValue("password"), r.FormValue("role"),
	); err != nil {
		redirectWithFlash(w, r, "/settings?tab=family", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=family", "Login account created!", "")
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Auth.DeleteUser(r.Context(), p.HouseholdID, r.PathValue("id"), p.UserID); err != nil {
		redirectWithFlash(w, r, "/settings?tab=family", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=family", "Login account removed.", "")
}

func (s *Server) handleUserResetPassword(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Auth.ResetUserPassword(r.Context(), p.HouseholdID, r.PathValue("id"), r.FormValue("password")); err != nil {
		redirectWithFlash(w, r, "/settings?tab=family", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=family", "Password updated! That account will need to sign in with the new password.", "")
}

func (s *Server) handleSaveOAuthCredentials(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	provider := strings.TrimSpace(r.FormValue("provider"))
	if err := s.Calendar.SaveOAuthCredentials(
		r.Context(), p.HouseholdID, provider,
		r.FormValue("client_id"), r.FormValue("client_secret"), r.FormValue("tenant_id"),
	); err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	label := "Google"
	if provider == "outlook" {
		label = "Microsoft Outlook"
	}
	redirectWithFlash(w, r, "/settings?tab=calendars", label+" two-way sync credentials saved! You can now click Connect.", "")
}

func (s *Server) handleExportBackup(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	ctx := r.Context()
	h, _ := s.Auth.GetHousehold(ctx, p.HouseholdID)
	mems, _ := s.Members.List(ctx, p.HouseholdID)
	now := time.Now()
	events, _ := s.Calendar.ListEvents(ctx, p.HouseholdID, now.AddDate(-1, 0, 0), now.AddDate(2, 0, 0), "")
	dayChores, _ := s.Chores.ListForDate(ctx, p.HouseholdID, now)
	rewards, _ := s.Chores.ListRewards(ctx, p.HouseholdID, now)
	recipes, _ := s.Meals.ListRecipes(ctx, p.HouseholdID)
	allLists, _ := s.Lists.ListAll(ctx, p.HouseholdID)
	listItems := make(map[string]any, len(allLists))
	for _, l := range allLists {
		its, _ := s.Lists.ListItems(ctx, p.HouseholdID, l.ID)
		listItems[l.Name] = its
	}
	places, _ := s.Location.ListPlaces(ctx, p.HouseholdID)
	familyNotes, _ := s.Notes.List(ctx, p.HouseholdID)

	payload := map[string]any{
		"exported_at": now.UTC().Format(time.RFC3339),
		"version":     version.Version,
		"household":   h,
		"members":     mems,
		"events":      events,
		"chores":      dayChores,
		"rewards":     rewards,
		"recipes":     recipes,
		"lists":       allLists,
		"list_items":  listItems,
		"places":      places,
		"notes":       familyNotes,
	}

	filename := "famframe-backup-" + now.Format("2006-01-02") + ".json"
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
}

func (s *Server) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	if s.Updates == nil {
		http.Redirect(w, r, "/settings?tab=security", http.StatusSeeOther)
		return
	}
	info := s.Updates.Get(r.Context(), true)
	if info.UpdateAvailable {
		redirectWithFlash(w, r, "/settings?tab=security", "New version available: "+info.Latest+"!", "")
		return
	}
	if info.Latest != "" {
		redirectWithFlash(w, r, "/settings?tab=security", "You are on the latest release ("+info.Current+").", "")
		return
	}
	redirectWithFlash(w, r, "/settings?tab=security", "Checked for updates (current: "+info.Current+").", "")
}

// --- Calendar Sync Handlers ---

func (s *Server) handleAddICS(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var memberID *string
	if mid := strings.TrimSpace(r.FormValue("member_id")); mid != "" {
		memberID = &mid
	}
	if _, err := s.Calendar.AddICSConnection(
		r.Context(), p.HouseholdID, memberID,
		r.FormValue("name"), r.FormValue("ics_url"), r.FormValue("color"),
	); err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=calendars", ".ics calendar feed connected — syncing events now!", "")
}

func (s *Server) handleUpdateCalendar(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var memberID *string
	if mid := strings.TrimSpace(r.FormValue("member_id")); mid != "" {
		memberID = &mid
	}
	color := strings.TrimSpace(r.FormValue("color"))
	enabled := r.FormValue("enabled") != "0"
	if err := s.Calendar.UpdateConnectionMeta(r.Context(), p.HouseholdID, r.PathValue("id"), memberID, color, enabled); err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=calendars", "Calendar assignment updated.", "")
}

func (s *Server) handleSubCalendarsModal(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	connID := r.PathValue("id")
	conn, err := s.Calendar.GetConnection(r.Context(), p.HouseholdID, connID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	remotes, err := s.Calendar.ListRemoteCalendars(r.Context(), p.HouseholdID, connID)
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	s.render(w, r, templates.SubCalendarsModal(templates.SubCalendarsModalData{
		Connection: *conn,
		Calendars:  remotes,
		Members:    mems,
		ErrMsg:     errMsg,
	}))
}

func (s *Server) handleAddSubCalendar(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var memberID *string
	if mid := strings.TrimSpace(r.FormValue("member_id")); mid != "" {
		memberID = &mid
	}
	readOnly := r.FormValue("read_only") == "1"
	_, err := s.Calendar.AddSubCalendar(
		r.Context(), p.HouseholdID, r.PathValue("id"),
		r.FormValue("external_calendar_id"), r.FormValue("name"),
		memberID, r.FormValue("color"), readOnly,
	)
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=calendars", "Sub-calendar added and syncing!", "")
}

func (s *Server) handleSyncCalendar(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	conn, err := s.Calendar.GetConnection(r.Context(), p.HouseholdID, r.PathValue("id"))
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Calendar connection not found.")
		return
	}
	if err := s.Calendar.SyncConnection(r.Context(), conn); err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Sync failed: "+err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=calendars", "Synced "+conn.Name+"!", "")
}

func (s *Server) handleDeleteCalendar(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Calendar.DeleteConnection(r.Context(), p.HouseholdID, r.PathValue("id"))
	redirectWithFlash(w, r, "/settings?tab=calendars", "Calendar disconnected.", "")
}

func (s *Server) setOAuthState(w http.ResponseWriter) (string, error) {
	state, err := crypto.RandomToken(16)
	if err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookie,
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.Cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(10 * time.Minute),
	})
	return state, nil
}

func (s *Server) verifyOAuthState(w http.ResponseWriter, r *http.Request) bool {
	c, err := r.Cookie(oauthStateCookie)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.Cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	if err != nil || c.Value == "" {
		return false
	}
	state := r.URL.Query().Get("state")
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) == 1
}

func (s *Server) handleGoogleOAuthStart(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	state, err := s.setOAuthState(w)
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	authURL, err := s.Calendar.GoogleAuthURL(r.Context(), p.HouseholdID, state)
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

func (s *Server) handleGoogleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !s.verifyOAuthState(w, r) {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "OAuth state verification failed. Please try connecting Google again.")
		return
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Google OAuth cancelled: "+errParam)
		return
	}
	pendToken, err := s.Calendar.StartPendingGoogleOAuth(r.Context(), p.HouseholdID, r.URL.Query().Get("code"))
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Google connect failed: "+err.Error())
		return
	}
	http.Redirect(w, r, "/settings/calendars/select?pending="+url.QueryEscape(pendToken), http.StatusSeeOther)
}

func (s *Server) handleOutlookOAuthStart(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	state, err := s.setOAuthState(w)
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	authURL, err := s.Calendar.OutlookAuthURL(r.Context(), p.HouseholdID, state)
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", err.Error())
		return
	}
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

func (s *Server) handleOutlookOAuthCallback(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !s.verifyOAuthState(w, r) {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "OAuth state verification failed. Please try connecting Outlook again.")
		return
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Outlook OAuth cancelled: "+errParam)
		return
	}
	pendToken, err := s.Calendar.StartPendingOutlookOAuth(r.Context(), p.HouseholdID, r.URL.Query().Get("code"))
	if err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Outlook connect failed: "+err.Error())
		return
	}
	http.Redirect(w, r, "/settings/calendars/select?pending="+url.QueryEscape(pendToken), http.StatusSeeOther)
}

func (s *Server) handleSelectCalendarsPage(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	token := strings.TrimSpace(r.URL.Query().Get("pending"))
	pend := s.Calendar.GetPendingOAuth(token, p.HouseholdID)
	if pend == nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Calendar selection session expired — please connect your account again.")
		return
	}
	shell, _ := s.shellProps(r, "Choose Calendars", "settings")
	mems, _ := s.Members.List(r.Context(), p.HouseholdID)
	s.render(w, r, templates.SelectCalendarsPage(templates.SelectCalendarsData{
		Shell:   shell,
		Pending: *pend,
		Members: mems,
	}))
}

func (s *Server) handleSelectCalendarsSubmit(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Invalid form submission.")
		return
	}
	token := strings.TrimSpace(r.FormValue("pending"))
	pend := s.Calendar.GetPendingOAuth(token, p.HouseholdID)
	if pend == nil {
		redirectWithFlash(w, r, "/settings?tab=calendars", "", "Calendar selection session expired — please connect again.")
		return
	}

	var selections []calendar.CalendarSelection
	for _, idxStr := range r.Form["selected"] {
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 0 || idx >= len(pend.Calendars) {
			continue
		}
		rc := pend.Calendars[idx]
		var memberID *string
		if mid := strings.TrimSpace(r.FormValue("member_" + idxStr)); mid != "" {
			memberID = &mid
		}
		color := strings.TrimSpace(r.FormValue("color_" + idxStr))
		if color == "" {
			color = rc.Color
		}
		selections = append(selections, calendar.CalendarSelection{
			ExternalCalendarID: rc.ID,
			Name:               rc.Name,
			MemberID:           memberID,
			Color:              color,
			ReadOnly:           rc.ReadOnly,
		})
	}

	n, err := s.Calendar.FinalizePendingOAuth(r.Context(), p.HouseholdID, token, selections)
	if err != nil {
		redirectWithFlash(w, r, "/settings/calendars/select?pending="+url.QueryEscape(token), "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=calendars", fmt.Sprintf("Connected %d calendar(s) and syncing now!", n), "")
}
