package handlers

import (
	"net/http"
	"net/url"
	"strings"

	"famframe/internal/auth"
	"famframe/internal/web/templates"
)

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if !p.CanAdmin() {
			if p.IsKiosk && p.HasParentPIN {
				http.Redirect(w, r, "/pin?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
				return
			}
			if r.Header.Get("HX-Request") == "true" {
				http.Error(w, "Parent account required", http.StatusForbidden)
				return
			}
			msg := "Parent account required for that action."
			if strings.HasPrefix(r.URL.Path, "/settings") {
				msg = "Parent account required to access Settings."
			}
			redirectWithFlash(w, r, "/calendar", "", msg)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleSetupForm(w http.ResponseWriter, r *http.Request) {
	exists, err := s.Auth.HasAnyHousehold(r.Context())
	if err == nil && exists {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, r, templates.SetupPage(""))
}

func (s *Server) handleSetupSubmit(w http.ResponseWriter, r *http.Request) {
	exists, err := s.Auth.HasAnyHousehold(r.Context())
	if err == nil && exists {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_, token, err := s.Auth.SetupHousehold(
		r.Context(),
		r.FormValue("household_name"),
		r.FormValue("timezone"),
		r.FormValue("name"),
		r.FormValue("email"),
		r.FormValue("password"),
		r.FormValue("pin"),
	)
	if err != nil {
		s.render(w, r, templates.SetupPage(err.Error()))
		return
	}
	s.Auth.SetSessionCookie(w, token)
	redirectWithFlash(w, r, "/calendar", "Welcome to FamFrame! Add your family members and calendars in Settings.", "")
}

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	exists, err := s.Auth.HasAnyHousehold(r.Context())
	if err == nil && !exists {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if s.Auth.AuthenticateRequest(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, templates.LoginPage("", s.loginPageOptions(r)))
}

func (s *Server) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	token, err := s.Auth.Login(r.Context(), r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		s.render(w, r, templates.LoginPage(err.Error(), s.loginPageOptions(r)))
		return
	}
	s.Auth.SetSessionCookie(w, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookieName); err == nil {
		s.Auth.Logout(r.Context(), c.Value)
	}
	s.Auth.ClearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handlePairForm(w http.ResponseWriter, r *http.Request) {
	prefill := strings.TrimSpace(r.URL.Query().Get("code"))
	s.render(w, r, templates.PairKioskPage(prefill, ""))
}

func (s *Server) handlePairSubmit(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.FormValue("code"))
	token, err := s.Auth.RedeemPairingCode(r.Context(), code)
	if err != nil {
		s.render(w, r, templates.PairKioskPage(code, err.Error()))
		return
	}
	s.Auth.SetKioskCookie(w, token)
	http.Redirect(w, r, "/calendar", http.StatusSeeOther)
}

func (s *Server) handlePinForm(w http.ResponseWriter, r *http.Request) {
	nextURL := sanitizeNext(r.URL.Query().Get("next"))
	s.render(w, r, templates.PinPromptPage(nextURL, ""))
}

func (s *Server) handlePinSubmit(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	nextURL := sanitizeNext(r.FormValue("next"))
	ok, err := s.Auth.VerifyParentPIN(r.Context(), p.HouseholdID, r.FormValue("pin"))
	if err != nil || !ok {
		s.render(w, r, templates.PinPromptPage(nextURL, "Incorrect Parent PIN."))
		return
	}
	s.Auth.SetPinUnlockedCookie(w, p.KioskDeviceID)
	http.Redirect(w, r, nextURL, http.StatusSeeOther)
}

func sanitizeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/settings"
	}
	return next
}
