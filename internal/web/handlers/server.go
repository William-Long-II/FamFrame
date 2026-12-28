package handlers

import (
	"encoding/json"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"net/url"
	"time"

	"famframe/internal/auth"
	"famframe/internal/calendar"
	"famframe/internal/chores"
	"famframe/internal/config"
	"famframe/internal/lists"
	"famframe/internal/location"
	"famframe/internal/meals"
	"famframe/internal/members"
	"famframe/internal/notes"
	"famframe/internal/photos"
	"famframe/internal/sse"
	"famframe/internal/version"
	"famframe/internal/weather"
	"famframe/internal/web/static"
	"famframe/internal/web/templates"

	"github.com/a-h/templ"
)

type Server struct {
	Cfg      *config.Config
	Auth     *auth.Service
	Members  *members.Service
	Calendar *calendar.Service
	Chores   *chores.Service
	Meals    *meals.Service
	Lists    *lists.Service
	Location *location.Service
	Notes    *notes.Service
	Photos   *photos.Service
	Weather  *weather.Client
	Updates  *version.Checker
	Broker   *sse.Broker
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	authLimiter := newIPRateLimiter(12, time.Minute)

	// Healthcheck & Static PWA assets
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	staticFS := http.StripPrefix("/static/", http.FileServerFS(static.Files))
	mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/static/sw.js" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		staticFS.ServeHTTP(w, r)
	}))
	// Serve service worker at root scope fallback if needed
	mux.HandleFunc("GET /manifest.json", func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(static.Files, "manifest.json")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(b)
	})

	// Public Auth & Kiosk Pairing (rate-limited against brute force)
	mux.HandleFunc("GET /setup", s.handleSetupForm)
	mux.HandleFunc("POST /setup", s.rateLimit(authLimiter, s.handleSetupSubmit))
	mux.HandleFunc("GET /login", s.handleLoginForm)
	mux.HandleFunc("POST /login", s.rateLimit(authLimiter, s.handleLoginSubmit))
	mux.HandleFunc("POST /logout", s.handleLogout)
	mux.HandleFunc("GET /pair", s.handlePairForm)
	mux.HandleFunc("POST /pair", s.rateLimit(authLimiter, s.handlePairSubmit))

	// Public SSO (Google, Microsoft, Generic OIDC) & WebAuthn Passkey Sign-In
	mux.HandleFunc("GET /auth/google/start", s.handleGoogleLoginStart)
	mux.HandleFunc("GET /auth/google/callback", s.handleGoogleLoginCallback)
	mux.HandleFunc("GET /auth/microsoft/start", s.handleMicrosoftLoginStart)
	mux.HandleFunc("GET /auth/microsoft/callback", s.handleMicrosoftLoginCallback)
	mux.HandleFunc("GET /auth/oidc/start", s.handleOIDCLoginStart)
	mux.HandleFunc("GET /auth/oidc/callback", s.handleOIDCLoginCallback)
	mux.HandleFunc("POST /auth/passkey/login/begin", s.rateLimit(authLimiter, s.handlePasskeyLoginBegin))
	mux.HandleFunc("POST /auth/passkey/login/finish", s.rateLimit(authLimiter, s.handlePasskeyLoginFinish))

	// Token-authenticated public ingest webhooks (OwnTracks, Generic Location, Android Bus Alerts)
	mux.HandleFunc("POST /api/location/owntracks/{token}", s.handleOwnTracksWebhook)
	mux.HandleFunc("POST /api/location/report/{token}", s.handleGenericLocationWebhook)
	mux.HandleFunc("POST /api/bus/webhook/{token}", s.handleBusWebhook)

	// Authenticated routes
	authed := http.NewServeMux()
	authed.HandleFunc("GET /{$}", s.handleHomeRedirect)
	authed.HandleFunc("GET /onboarding", s.requireAdmin(s.handleOnboarding))
	authed.HandleFunc("POST /onboarding/step1", s.requireAdmin(s.handleOnboardingStep1))
	authed.HandleFunc("POST /onboarding/members", s.requireAdmin(s.handleOnboardingMemberAdd))
	authed.HandleFunc("POST /onboarding/members/{id}/delete", s.requireAdmin(s.handleOnboardingMemberDelete))
	authed.HandleFunc("POST /onboarding/step2", s.requireAdmin(s.handleOnboardingStep2))
	authed.HandleFunc("POST /onboarding/ics", s.requireAdmin(s.handleOnboardingAddICS))
	authed.HandleFunc("POST /onboarding/pair-code", s.requireAdmin(s.handleOnboardingPairCode))
	authed.HandleFunc("POST /onboarding/complete", s.requireAdmin(s.handleOnboardingComplete))
	authed.HandleFunc("GET /today", s.handleToday)
	authed.HandleFunc("POST /notes", s.handleNoteCreate)
	authed.HandleFunc("POST /notes/{id}/delete", s.handleNoteDelete)
	authed.HandleFunc("GET /pin", s.handlePinForm)
	authed.HandleFunc("POST /pin", s.rateLimit(authLimiter, s.handlePinSubmit))
	authed.HandleFunc("GET /account", s.handleAccount)
	authed.HandleFunc("POST /auth/passkey/register/begin", s.handlePasskeyRegisterBegin)
	authed.HandleFunc("POST /auth/passkey/register/finish", s.handlePasskeyRegisterFinish)
	authed.HandleFunc("POST /auth/passkey/{id}/delete", s.handlePasskeyDelete)
	authed.HandleFunc("GET /events", s.handleSSE)
	authed.HandleFunc("GET /api/screensaver", s.handleScreensaverAPI)
	authed.HandleFunc("GET /bus/banner", s.handleBusBannerPartial)

	// Calendar
	authed.HandleFunc("GET /calendar", s.handleCalendar)
	authed.HandleFunc("GET /calendar/events/new", s.handleEventNewModal)
	authed.HandleFunc("POST /calendar/events", s.handleEventCreate)
	authed.HandleFunc("GET /calendar/events/{id}", s.handleEventEditModal)
	authed.HandleFunc("POST /calendar/events/{id}", s.handleEventUpdate)
	authed.HandleFunc("POST /calendar/events/{id}/delete", s.handleEventDelete)

	// Chores & Rewards
	authed.HandleFunc("GET /chores", s.handleChores)
	authed.HandleFunc("POST /chores", s.requireAdmin(s.handleChoreCreate))
	authed.HandleFunc("POST /chores/{id}/toggle", s.handleChoreToggle)
	authed.HandleFunc("POST /chores/{id}/update", s.requireAdmin(s.handleChoreUpdate))
	authed.HandleFunc("POST /chores/{id}/delete", s.requireAdmin(s.handleChoreDelete))
	authed.HandleFunc("POST /chores/rewards", s.requireAdmin(s.handleRewardCreate))
	authed.HandleFunc("POST /chores/rewards/{id}/update", s.requireAdmin(s.handleRewardUpdate))
	authed.HandleFunc("POST /chores/rewards/{id}/redeem", s.handleRewardRedeem)
	authed.HandleFunc("POST /chores/rewards/{id}/delete", s.requireAdmin(s.handleRewardDelete))
	authed.HandleFunc("POST /chores/stars/adjust", s.requireAdmin(s.handleStarsAdjust))

	// Meals & Recipes
	authed.HandleFunc("GET /meals", s.handleMeals)
	authed.HandleFunc("POST /meals/plan", s.handleMealUpsert)
	authed.HandleFunc("POST /meals/recipes", s.handleRecipeCreate)
	authed.HandleFunc("POST /meals/recipes/import-url", s.handleRecipeImportURL)
	authed.HandleFunc("POST /meals/recipes/{id}/update", s.handleRecipeUpdate)
	authed.HandleFunc("POST /meals/recipes/{id}/delete", s.requireAdmin(s.handleRecipeDelete))
	authed.HandleFunc("POST /meals/recipes/{id}/to-grocery", s.handleRecipeToGrocery)

	// Shared Lists & Shopping Trips
	authed.HandleFunc("GET /lists", s.handleLists)
	authed.HandleFunc("POST /lists", s.handleListCreate)
	authed.HandleFunc("POST /lists/{id}/update", s.handleListUpdate)
	authed.HandleFunc("POST /lists/{id}/delete", s.requireAdmin(s.handleListDelete))
	authed.HandleFunc("POST /lists/{id}/items", s.handleListItemAdd)
	authed.HandleFunc("POST /lists/{id}/quick-add", s.handleListQuickAdd)
	authed.HandleFunc("POST /lists/{id}/clear-checked", s.handleListClearChecked)
	authed.HandleFunc("POST /lists/{id}/complete-trip", s.handleListCompleteTrip)
	authed.HandleFunc("POST /lists/items/{id}/toggle", s.handleListItemToggle)
	authed.HandleFunc("POST /lists/items/{id}/qty", s.handleListItemQty)
	authed.HandleFunc("POST /lists/items/{id}/delete", s.handleListItemDelete)
	authed.HandleFunc("POST /lists/trips/{id}/readd-all", s.handleTripReaddAll)
	authed.HandleFunc("POST /lists/trips/{id}/delete", s.requireAdmin(s.handleTripDelete))

	// Photos
	authed.HandleFunc("GET /photos", s.handlePhotos)
	authed.HandleFunc("POST /photos/albums", s.handleAlbumCreate)
	authed.HandleFunc("POST /photos/albums/{id}/toggle-screensaver", s.requireAdmin(s.handleAlbumToggleScreensaver))
	authed.HandleFunc("POST /photos/upload", s.handlePhotoUpload)
	authed.HandleFunc("POST /photos/settings", s.requireAdmin(s.handlePhotoFrameSettings))
	authed.HandleFunc("POST /photos/immich", s.requireAdmin(s.handleSaveImmichConfig))
	authed.HandleFunc("POST /photos/sync-now", s.requireAdmin(s.handlePhotosSyncNow))
	authed.HandleFunc("POST /photos/{id}/rotate", s.requireAdmin(s.handlePhotoRotate))
	authed.HandleFunc("POST /photos/{id}/delete", s.requireAdmin(s.handlePhotoDelete))
	authed.HandleFunc("GET /photos/file/{filename}", s.handlePhotoFile)

	// Family Map & School Bus Tracker
	authed.HandleFunc("GET /map", s.handleMap)
	authed.HandleFunc("POST /map/checkin", s.handleMapCheckIn)
	authed.HandleFunc("POST /map/places", s.requireAdmin(s.handlePlaceCreate))
	authed.HandleFunc("POST /map/places/{id}/delete", s.requireAdmin(s.handlePlaceDelete))
	authed.HandleFunc("POST /map/bus/test", s.requireAdmin(s.handleBusTest))
	authed.HandleFunc("POST /map/bus/{id}/delete", s.requireAdmin(s.handleBusEventDelete))
	authed.HandleFunc("POST /map/bus/clear", s.requireAdmin(s.handleBusClear))
	authed.HandleFunc("POST /map/bus/rotate-token", s.requireAdmin(s.handleBusRotateToken))
	authed.HandleFunc("POST /map/members/{id}/bus-aliases", s.requireAdmin(s.handleMemberBusAliases))
	authed.HandleFunc("POST /map/members/{id}/rotate-token", s.requireAdmin(s.handleMemberRotateLocationToken))
	authed.HandleFunc("GET /map/members/{id}/qr", s.requireAdmin(s.handleMemberLocationQR))

	// Settings (PIN-protected on Kiosk if Parent PIN is set)
	authed.HandleFunc("GET /settings", s.requireAdmin(s.handleSettings))
	authed.HandleFunc("POST /settings/household", s.requireAdmin(s.handleUpdateHousehold))
	authed.HandleFunc("POST /settings/pin", s.requireAdmin(s.handleUpdatePIN))
	authed.HandleFunc("POST /settings/members", s.requireAdmin(s.handleMemberCreate))
	authed.HandleFunc("POST /settings/members/{id}/update", s.requireAdmin(s.handleMemberUpdate))
	authed.HandleFunc("POST /settings/members/{id}/delete", s.requireAdmin(s.handleMemberDelete))
	authed.HandleFunc("POST /settings/kiosk/pair-code", s.requireAdmin(s.handleCreatePairCode))
	authed.HandleFunc("GET /settings/kiosk/qr/{code}", s.requireAdmin(s.handleKioskQR))
	authed.HandleFunc("POST /settings/kiosk/{id}/revoke", s.requireAdmin(s.handleRevokeKiosk))
	authed.HandleFunc("POST /settings/users", s.requireAdmin(s.handleUserCreate))
	authed.HandleFunc("POST /settings/users/{id}/reset-password", s.requireAdmin(s.handleUserResetPassword))
	authed.HandleFunc("POST /settings/users/{id}/delete", s.requireAdmin(s.handleUserDelete))
	authed.HandleFunc("POST /settings/oauth", s.requireAdmin(s.handleSaveOAuthCredentials))
	authed.HandleFunc("POST /settings/oidc", s.requireAdmin(s.handleSaveOIDCConfig))
	authed.HandleFunc("GET /settings/export", s.requireAdmin(s.handleExportBackup))
	authed.HandleFunc("POST /settings/check-updates", s.requireAdmin(s.handleCheckUpdates))

	// Calendar Sync Connections
	authed.HandleFunc("POST /settings/calendars/ics", s.requireAdmin(s.handleAddICS))
	authed.HandleFunc("POST /settings/calendars/{id}/update", s.requireAdmin(s.handleUpdateCalendar))
	authed.HandleFunc("GET /settings/calendars/{id}/subcalendars", s.requireAdmin(s.handleSubCalendarsModal))
	authed.HandleFunc("POST /settings/calendars/{id}/subcalendars", s.requireAdmin(s.handleAddSubCalendar))
	authed.HandleFunc("POST /settings/calendars/{id}/sync", s.requireAdmin(s.handleSyncCalendar))
	authed.HandleFunc("POST /settings/calendars/{id}/delete", s.requireAdmin(s.handleDeleteCalendar))
	authed.HandleFunc("GET /settings/calendars/google/start", s.requireAdmin(s.handleGoogleOAuthStart))
	authed.HandleFunc("GET /settings/calendars/google/callback", s.handleGoogleOAuthCallback)
	authed.HandleFunc("GET /settings/calendars/outlook/start", s.requireAdmin(s.handleOutlookOAuthStart))
	authed.HandleFunc("GET /settings/calendars/outlook/callback", s.handleOutlookOAuthCallback)
	authed.HandleFunc("GET /settings/calendars/select", s.requireAdmin(s.handleSelectCalendarsPage))
	authed.HandleFunc("POST /settings/calendars/select", s.requireAdmin(s.handleSelectCalendarsSubmit))

	mux.Handle("/", s.Auth.RequireAuth(authed))
	return s.securityHeadersMiddleware(s.csrfOriginMiddleware(gzipMiddleware(mux)))
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, comp templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = comp.Render(r.Context(), w)
}

func (s *Server) shellProps(r *http.Request, title, activeNav string) (templates.ShellProps, *time.Location) {
	p := auth.FromContext(r.Context())
	h, err := s.Auth.GetHousehold(r.Context(), p.HouseholdID)
	if err != nil {
		h = &auth.Household{ID: p.HouseholdID, Name: p.HouseholdName, Timezone: p.Timezone}
	}
	loc, err := time.LoadLocation(h.Timezone)
	if err != nil {
		loc = time.UTC
	}
	wx := s.Weather.GetCurrent(r.Context(), h.WeatherLat, h.WeatherLon, h.TempUnit, h.WeatherCity)
	var busAlerts []location.BusEvent
	if s.Location != nil {
		busAlerts, _ = s.Location.ListBusEvents(r.Context(), p.HouseholdID, time.Now().Add(-2*time.Hour), 3)
	}
	return templates.ShellProps{
		Title:           title,
		ActiveNav:       activeNav,
		Principal:       p,
		Household:       h,
		Weather:         wx,
		RecentBusEvents: busAlerts,
		Loc:             loc,
		FlashMsg:        r.URL.Query().Get("msg"),
		FlashErr:        r.URL.Query().Get("err"),
	}, loc
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	s.Broker.ServeHousehold(w, r, p.HouseholdID)
}

func (s *Server) handleScreensaverAPI(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	h, _ := s.Auth.GetHousehold(r.Context(), p.HouseholdID)
	loc := time.UTC
	if h != nil {
		if l, err := time.LoadLocation(h.Timezone); err == nil {
			loc = l
		}
	}

	order := "random"
	intervalSec := 15
	fit := "blur_fit"
	if h != nil {
		order = h.ScreensaverOrder
		if h.ScreensaverIntervalSec >= 5 {
			intervalSec = h.ScreensaverIntervalSec
		}
		if h.ScreensaverFit != "" {
			fit = h.ScreensaverFit
		}
	}

	photoList, _ := s.Photos.ListScreensaverPhotos(r.Context(), p.HouseholdID, order)
	if order == "random" && len(photoList) > 1 {
		rand.Shuffle(len(photoList), func(i, j int) {
			photoList[i], photoList[j] = photoList[j], photoList[i]
		})
	}
	type photoItem struct {
		URL     string `json:"url"`
		Caption string `json:"caption"`
	}
	items := make([]photoItem, 0, len(photoList))
	for _, ph := range photoList {
		items = append(items, photoItem{
			URL:     "/photos/file/" + ph.Filename,
			Caption: ph.Caption,
		})
	}

	resp := map[string]any{
		"photos":      items,
		"order":       order,
		"intervalSec": intervalSec,
		"fit":         fit,
	}
	if h != nil {
		if wx := s.Weather.GetCurrent(r.Context(), h.WeatherLat, h.WeatherLon, h.TempUnit, h.WeatherCity); wx != nil {
			resp["weather"] = map[string]any{
				"temp":        wx.Temp,
				"unit":        wx.Unit,
				"description": wx.Description,
				"icon":        wx.Icon,
				"high":        wx.High,
				"low":         wx.Low,
				"rainChance":  wx.RainChance,
			}
		}
	}
	if next := s.Calendar.NextUp(r.Context(), p.HouseholdID); next != nil {
		when := next.StartAt.In(loc).Format("Mon, Jan 2 · 3:04 PM")
		if next.AllDay {
			when = next.StartAt.In(loc).Format("Mon, Jan 2") + " · All Day"
		}
		resp["nextEvent"] = map[string]any{
			"title": next.Title,
			"when":  when,
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}

func redirectWithFlash(w http.ResponseWriter, r *http.Request, path, msg, errMsg string) {
	u, err := url.Parse(path)
	if err != nil {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	q := u.Query()
	if msg != "" {
		q.Set("msg", msg)
	}
	if errMsg != "" {
		q.Set("err", errMsg)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}
