package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"famframe/internal/auth"
	"famframe/internal/web/templates"

	"golang.org/x/oauth2"
)

func (s *Server) loginPageOptions(r *http.Request) templates.LoginOptions {
	ctx := r.Context()
	opts := templates.LoginOptions{
		HasPasskeys: s.Auth.HasAnyPasskeys(ctx),
	}
	hid, err := s.Auth.GetPrimaryHouseholdID(ctx)
	if err != nil || hid == "" {
		return opts
	}
	calOAuth := s.Calendar.OAuthStatus(ctx, hid)
	opts.GoogleEnabled = calOAuth.GoogleConfigured
	opts.MicrosoftEnabled = calOAuth.OutlookConfigured
	oidc := s.Auth.GetOIDCStatus(ctx, hid)
	opts.OIDCEnabled = oidc.Configured
	opts.OIDCDisplayName = oidc.DisplayName
	return opts
}

// --- My Account & Passkeys (Parents AND Kids/Members) ---

func (s *Server) handleAccount(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.IsKiosk {
		redirectWithFlash(w, r, "/today", "", "Passkeys are managed on personal user logins, not wall kiosks.")
		return
	}
	shell, loc := s.shellProps(r, "My Account & Passkeys", "account")
	keys, _ := s.Auth.ListUserPasskeys(r.Context(), p.UserID)
	s.render(w, r, templates.AccountPage(templates.AccountData{
		Shell:    shell,
		Passkeys: keys,
		Loc:      loc,
	}))
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.IsKiosk || p.UserID == "" {
		http.Error(w, "Sign in with a personal account to add a passkey.", http.StatusForbidden)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	options, sid, err := s.Auth.BeginPasskeyRegistration(r.Context(), p.UserID, req.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.Auth.SetWebAuthnCookie(w, sid)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(options)
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.IsKiosk || p.UserID == "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	c, err := r.Cookie(auth.WebAuthnCookieName)
	if err != nil || c.Value == "" {
		http.Error(w, "Passkey registration session expired.", http.StatusBadRequest)
		return
	}
	if err := s.Auth.FinishPasskeyRegistration(r.Context(), p.HouseholdID, p.UserID, c.Value, r); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	_ = s.Auth.DeleteUserPasskey(r.Context(), p.UserID, r.PathValue("id"))
	redirectWithFlash(w, r, "/account", "Passkey removed.", "")
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	options, sid, err := s.Auth.BeginPasskeyLogin()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.Auth.SetWebAuthnCookie(w, sid)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(options)
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(auth.WebAuthnCookieName)
	if err != nil || c.Value == "" {
		http.Error(w, "Passkey sign-in session expired.", http.StatusBadRequest)
		return
	}
	token, err := s.Auth.FinishPasskeyLogin(r.Context(), c.Value, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	s.Auth.SetSessionCookie(w, token)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true,"redirect":"/"}`))
}

// --- Google Sign-In (reuses household Google OAuth credentials) ---

func (s *Server) googleLoginOAuthConfig(r *http.Request) (*oauth2.Config, bool) {
	hid, err := s.Auth.GetPrimaryHouseholdID(r.Context())
	if err != nil || hid == "" {
		return nil, false
	}
	baseCfg, ok := s.Calendar.GoogleOAuthConfig(r.Context(), hid)
	if !ok {
		return nil, false
	}
	return &oauth2.Config{
		ClientID:     baseCfg.ClientID,
		ClientSecret: baseCfg.ClientSecret,
		RedirectURL:  s.Cfg.BaseURL + "/auth/google/callback",
		Scopes:       []string{"openid", "email", "profile"},
		Endpoint:     baseCfg.Endpoint,
	}, true
}

func (s *Server) handleGoogleLoginStart(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.googleLoginOAuthConfig(r)
	if !ok {
		s.render(w, r, templates.LoginPage("Google Sign-In is not configured yet.", s.loginPageOptions(r)))
		return
	}
	state, err := s.setOAuthState(w)
	if err != nil {
		s.render(w, r, templates.LoginPage("Could not initiate Google Sign-In.", s.loginPageOptions(r)))
		return
	}
	http.Redirect(w, r, cfg.AuthCodeURL(state), http.StatusSeeOther)
}

func (s *Server) handleGoogleLoginCallback(w http.ResponseWriter, r *http.Request) {
	if !s.verifyOAuthState(w, r) {
		s.render(w, r, templates.LoginPage("Sign-in session expired. Please try Google Sign-In again.", s.loginPageOptions(r)))
		return
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		s.render(w, r, templates.LoginPage("Google Sign-In cancelled.", s.loginPageOptions(r)))
		return
	}
	cfg, ok := s.googleLoginOAuthConfig(r)
	if !ok {
		s.render(w, r, templates.LoginPage("Google Sign-In is not configured.", s.loginPageOptions(r)))
		return
	}
	tok, err := cfg.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		s.render(w, r, templates.LoginPage("Google Sign-In failed: "+err.Error(), s.loginPageOptions(r)))
		return
	}
	client := cfg.Client(r.Context(), tok)
	resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo")
	if err != nil {
		s.render(w, r, templates.LoginPage("Could not fetch Google profile email.", s.loginPageOptions(r)))
		return
	}
	defer resp.Body.Close()
	var u struct {
		Email string `json:"email"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&u)

	sessionTok, err := s.Auth.LoginByEmail(r.Context(), u.Email)
	if err != nil {
		s.render(w, r, templates.LoginPage(err.Error(), s.loginPageOptions(r)))
		return
	}
	s.Auth.SetSessionCookie(w, sessionTok)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- Microsoft Sign-In (reuses household Microsoft OAuth credentials) ---

func (s *Server) microsoftLoginOAuthConfig(r *http.Request) (*oauth2.Config, bool) {
	hid, err := s.Auth.GetPrimaryHouseholdID(r.Context())
	if err != nil || hid == "" {
		return nil, false
	}
	baseCfg, ok := s.Calendar.OutlookOAuthConfig(r.Context(), hid)
	if !ok {
		return nil, false
	}
	return &oauth2.Config{
		ClientID:     baseCfg.ClientID,
		ClientSecret: baseCfg.ClientSecret,
		RedirectURL:  s.Cfg.BaseURL + "/auth/microsoft/callback",
		Scopes:       []string{"openid", "email", "profile", "User.Read"},
		Endpoint:     baseCfg.Endpoint,
	}, true
}

func (s *Server) handleMicrosoftLoginStart(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.microsoftLoginOAuthConfig(r)
	if !ok {
		s.render(w, r, templates.LoginPage("Microsoft Sign-In is not configured yet.", s.loginPageOptions(r)))
		return
	}
	state, err := s.setOAuthState(w)
	if err != nil {
		s.render(w, r, templates.LoginPage("Could not initiate Microsoft Sign-In.", s.loginPageOptions(r)))
		return
	}
	http.Redirect(w, r, cfg.AuthCodeURL(state), http.StatusSeeOther)
}

func (s *Server) handleMicrosoftLoginCallback(w http.ResponseWriter, r *http.Request) {
	if !s.verifyOAuthState(w, r) {
		s.render(w, r, templates.LoginPage("Sign-in session expired. Please try Microsoft Sign-In again.", s.loginPageOptions(r)))
		return
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		s.render(w, r, templates.LoginPage("Microsoft Sign-In cancelled.", s.loginPageOptions(r)))
		return
	}
	cfg, ok := s.microsoftLoginOAuthConfig(r)
	if !ok {
		s.render(w, r, templates.LoginPage("Microsoft Sign-In is not configured.", s.loginPageOptions(r)))
		return
	}
	tok, err := cfg.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		s.render(w, r, templates.LoginPage("Microsoft Sign-In failed: "+err.Error(), s.loginPageOptions(r)))
		return
	}
	client := cfg.Client(r.Context(), tok)
	resp, err := client.Get("https://graph.microsoft.com/v1.0/me?$select=mail,userPrincipalName")
	if err != nil {
		s.render(w, r, templates.LoginPage("Could not fetch Microsoft profile email.", s.loginPageOptions(r)))
		return
	}
	defer resp.Body.Close()
	var me struct {
		Mail string `json:"mail"`
		UPN  string `json:"userPrincipalName"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&me)
	email := strings.TrimSpace(me.Mail)
	if email == "" {
		email = strings.TrimSpace(me.UPN)
	}

	sessionTok, err := s.Auth.LoginByEmail(r.Context(), email)
	if err != nil {
		s.render(w, r, templates.LoginPage(err.Error(), s.loginPageOptions(r)))
		return
	}
	s.Auth.SetSessionCookie(w, sessionTok)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- Generic OIDC Sign-In (Authentik, Authelia, Pocket ID, Keycloak) ---

func (s *Server) handleOIDCLoginStart(w http.ResponseWriter, r *http.Request) {
	hid, err := s.Auth.GetPrimaryHouseholdID(r.Context())
	if err != nil || hid == "" {
		s.render(w, r, templates.LoginPage("OIDC SSO is not configured.", s.loginPageOptions(r)))
		return
	}
	state, err := s.setOAuthState(w)
	if err != nil {
		s.render(w, r, templates.LoginPage("Could not initiate SSO sign-in.", s.loginPageOptions(r)))
		return
	}
	authURL, err := s.Auth.OIDCAuthURL(r.Context(), hid, state)
	if err != nil {
		s.render(w, r, templates.LoginPage(err.Error(), s.loginPageOptions(r)))
		return
	}
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

func (s *Server) handleOIDCLoginCallback(w http.ResponseWriter, r *http.Request) {
	if !s.verifyOAuthState(w, r) {
		s.render(w, r, templates.LoginPage("SSO session expired. Please try again.", s.loginPageOptions(r)))
		return
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		s.render(w, r, templates.LoginPage("SSO sign-in cancelled: "+errParam, s.loginPageOptions(r)))
		return
	}
	hid, err := s.Auth.GetPrimaryHouseholdID(r.Context())
	if err != nil || hid == "" {
		s.render(w, r, templates.LoginPage("Household not configured.", s.loginPageOptions(r)))
		return
	}
	email, err := s.Auth.ExchangeOIDCCode(r.Context(), hid, r.URL.Query().Get("code"))
	if err != nil {
		s.render(w, r, templates.LoginPage("SSO failed: "+err.Error(), s.loginPageOptions(r)))
		return
	}
	sessionTok, err := s.Auth.LoginByEmail(r.Context(), email)
	if err != nil {
		s.render(w, r, templates.LoginPage(err.Error(), s.loginPageOptions(r)))
		return
	}
	s.Auth.SetSessionCookie(w, sessionTok)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleSaveOIDCConfig(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Auth.SaveOIDCConfig(
		r.Context(), p.HouseholdID,
		r.FormValue("display_name"), r.FormValue("issuer_url"),
		r.FormValue("client_id"), r.FormValue("client_secret"),
	); err != nil {
		redirectWithFlash(w, r, "/settings?tab=security", "", err.Error())
		return
	}
	redirectWithFlash(w, r, "/settings?tab=security", "OIDC Single Sign-On settings saved!", "")
}
