package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"golang.org/x/oauth2"

	"github.com/rhisijmuiden/portwell/internal/entra"
	"github.com/rhisijmuiden/portwell/internal/protocols"
)

// ---------------------------------------------------------------- protocols

func (s *Server) handleGetProtocols(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":    s.protocols.Settings(),
		"status":      s.protocols.Status(),
		"certificate": s.protocols.Certificate(),
		"docker":      s.docker,
	})
}

func (s *Server) handlePutProtocols(w http.ResponseWriter, r *http.Request) {
	var set protocols.Settings
	if !decodeJSON(w, r, &set) {
		return
	}
	if err := protocols.Save(r.Context(), s.store, set); err != nil {
		badRequest(w, err.Error())
		return
	}
	set, _ = protocols.Load(r.Context(), s.store, s.docker)
	s.protocols.Apply(set)
	s.auditWeb(r, nil, "protocols_changed", true, "")
	s.handleGetProtocols(w, r)
}

func portOf(addr string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		return p
	}
	return ""
}

// handleConnectionInfo tells a user how to connect with their client.
func (s *Server) handleConnectionInfo(w http.ResponseWriter, r *http.Request) {
	set := s.protocols.Settings()
	base := s.baseURL(r)
	host := set.PublicHost
	if host == "" {
		if u, err := url.Parse(base); err == nil {
			host = u.Hostname()
		}
	}
	p := s.principal(r)
	username := ""
	if p.User != nil {
		username = p.User.Username
	}
	davURL := base + set.WebDAV.Prefix
	winPath := ""
	if u, err := url.Parse(davURL); err == nil {
		ssl := ""
		if u.Scheme == "https" {
			ssl = "@SSL"
		}
		port := ""
		if u.Port() != "" {
			port = "@" + u.Port()
		}
		winPath = `\\` + u.Hostname() + ssl + port + strings.ReplaceAll(u.Path, "/", `\`)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"m365":     map[string]bool{"available": p.User != nil && s.microsoftStatus(r, p.User).Available},
		"username": username,
		"host":     host,
		"ftp": map[string]any{
			"enabled": set.FTP.Enabled, "port": portOf(set.FTP.Listen), "tls": set.FTP.TLS,
			"implicitEnabled": set.FTP.ImplicitEnabled, "implicitPort": portOf(set.FTP.ImplicitListen),
		},
		"sftp":                   map[string]any{"enabled": set.SFTP.Enabled, "port": portOf(set.SFTP.Listen), "scp": set.SFTP.SCP},
		"webdav":                 map[string]any{"enabled": set.WebDAV.Enabled, "url": davURL, "windowsPath": winPath},
		"accountPasswordAllowed": set.AllowAccountPassword && p.User != nil && p.User.Source == "local",
	})
}

// ---------------------------------------------------------------- entra

type entraView struct {
	entra.Settings
	RedirectURI string            `json:"redirectUri"`
	Sync        entra.SyncStatus  `json:"sync"`
	HasSecret   bool              `json:"hasSecret"`
	Permissions map[string]string `json:"permissions"`
}

func (s *Server) handleGetEntra(w http.ResponseWriter, r *http.Request) {
	set, err := s.entra.Load(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	v := entraView{Settings: set, RedirectURI: s.baseURL(r) + entra.RedirectPath, Sync: s.entra.Status(), HasSecret: set.ClientSecret != ""}
	if v.ClientSecret != "" {
		v.ClientSecret = secretMask
	}
	if v.AllowedDomains == nil {
		v.AllowedDomains = []string{}
	}
	v.Permissions = map[string]string{
		"signIn":    "Microsoft Graph delegated: openid, profile, email, User.Read",
		"groupSync": "Microsoft Graph application: GroupMember.Read.All, User.Read.All (admin consent)",
	}
	if set.FileAccess {
		v.Permissions["signIn"] += ", offline_access"
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) entraInput(w http.ResponseWriter, r *http.Request) (entra.Settings, bool) {
	var set entra.Settings
	if !decodeJSON(w, r, &set) {
		return set, false
	}
	if set.ClientSecret == secretMask || set.ClientSecret == "" {
		old, err := s.entra.Load(r.Context())
		if err != nil {
			storeError(w, err)
			return set, false
		}
		set.ClientSecret = old.ClientSecret
	}
	return set, true
}

func (s *Server) handlePutEntra(w http.ResponseWriter, r *http.Request) {
	set, ok := s.entraInput(w, r)
	if !ok {
		return
	}
	if err := s.entra.Save(r.Context(), set); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.auditWeb(r, nil, "entra_settings_changed", true, "")
	s.handleGetEntra(w, r)
}

func (s *Server) handleTestEntra(w http.ResponseWriter, r *http.Request) {
	set, ok := s.entraInput(w, r)
	if !ok {
		return
	}
	set.Enabled = true
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.entra.Test(ctx, set); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncEntra(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	res, err := s.entra.Sync(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "status": res})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": res})
}

func (s *Server) handleSearchEntraGroups(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	gs, err := s.entra.SearchGroups(ctx, r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, http.StatusBadGateway, "graph_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, gs)
}

// ---------------------------------------------------------------- auth

func (s *Server) handleGetAuthSettings(w http.ResponseWriter, r *http.Request) {
	admins, _ := s.store.CountAdmins(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"tokenLogin": s.tokenLoginEnabled(r.Context()), "adminAccounts": admins})
}

func (s *Server) handlePutAuthSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TokenLogin bool `json:"tokenLogin"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !body.TokenLogin {
		if n, _ := s.store.CountAdmins(r.Context()); n == 0 {
			badRequest(w, "Create an administrator account (local or Microsoft 365) before turning off the admin token.")
			return
		}
	}
	v := "enabled"
	if !body.TokenLogin {
		v = "disabled"
	}
	if err := s.store.SetSetting(r.Context(), tokenLoginKey, v); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "auth_settings_changed", true, "token login "+v)
	s.handleGetAuthSettings(w, r)
}

// ---------------------------------------------------------------- entra sign-in

const flowCookie = "portwell_oidc"

func (s *Server) setFlow(w http.ResponseWriter, r *http.Request, f entra.Flow) {
	b, _ := json.Marshal(f)
	sig := s.box.Sign(b)
	http.SetCookie(w, &http.Cookie{
		Name:  flowCookie,
		Value: base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(sig),
		Path:  "/api/v1/auth/entra", HttpOnly: true, Secure: s.isHTTPS(r),
		// Lax: the cookie must come back on the redirect from Microsoft.
		SameSite: http.SameSiteLaxMode, MaxAge: 600,
	})
}

func (s *Server) getFlow(r *http.Request) (entra.Flow, error) {
	var f entra.Flow
	c, err := r.Cookie(flowCookie)
	if err != nil {
		return f, errors.New("sign-in session expired, try again")
	}
	data, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return f, errors.New("bad sign-in state")
	}
	b, err1 := base64.RawURLEncoding.DecodeString(data)
	sb, err2 := base64.RawURLEncoding.DecodeString(sig)
	if err1 != nil || err2 != nil || !s.box.Verify(b, sb) {
		return f, errors.New("bad sign-in state")
	}
	if err := json.Unmarshal(b, &f); err != nil || time.Now().Unix() > f.Expires {
		return f, errors.New("sign-in session expired, try again")
	}
	return f, nil
}

func safeReturn(p string) string {
	// Browsers drop tabs and newlines, which would turn "/\t/host" into "//host".
	if strings.ContainsFunc(p, unicode.IsControl) {
		return "/"
	}
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") {
		return "/"
	}
	return p
}

func (s *Server) signInError(w http.ResponseWriter, r *http.Request, code, msg string) {
	q := url.Values{"signin_error": {code}, "message": {msg}}
	http.Redirect(w, r, "/?"+q.Encode(), http.StatusFound)
}

func (s *Server) handleEntraLogin(w http.ResponseWriter, r *http.Request) {
	f := entra.Flow{
		State: randomHex(16), Nonce: randomHex(16), Verifier: oauth2.GenerateVerifier(),
		Redirect: safeReturn(r.URL.Query().Get("return")), Expires: time.Now().Add(10 * time.Minute).Unix(),
	}
	u, err := s.entra.AuthURL(r.Context(), s.baseURL(r)+entra.RedirectPath, f)
	if err != nil {
		s.signInError(w, r, "entra_unavailable", err.Error())
		return
	}
	s.setFlow(w, r, f)
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) handleEntraCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: "", Path: "/api/v1/auth/entra", MaxAge: -1, HttpOnly: true})
	if e := q.Get("error"); e != "" {
		s.signInError(w, r, "entra_denied", q.Get("error_description"))
		return
	}
	f, err := s.getFlow(r)
	if err != nil || q.Get("state") != f.State {
		s.signInError(w, r, "entra_state", "The sign-in could not be verified. Please try again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	u, err := s.entra.Callback(ctx, s.baseURL(r)+entra.RedirectPath, q.Get("code"), f)
	if err != nil {
		code := "entra_failed"
		switch {
		case errors.Is(err, entra.ErrMFARequired):
			code = "mfa_required"
		case errors.Is(err, entra.ErrNotProvisioned):
			code = "not_provisioned"
		}
		s.log.Warn("microsoft 365 sign-in failed", "err", err, "ip", s.clientIP(r))
		s.auditWeb(r, nil, "login", false, "microsoft 365: "+err.Error())
		s.signInError(w, r, code, err.Error())
		return
	}
	if err := s.startSession(w, r, u.ID, "entra"); err != nil {
		s.signInError(w, r, "session_failed", err.Error())
		return
	}
	_ = s.store.TouchLogin(r.Context(), u.ID)
	s.auditWeb(r, u, "login", true, "microsoft 365")
	http.Redirect(w, r, f.Redirect, http.StatusFound)
}
