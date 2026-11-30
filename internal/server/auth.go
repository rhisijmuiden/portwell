package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// Web sign-in: Microsoft 365 / Entra ID, local accounts, and the bootstrap
// admin token (break-glass, can be switched off once an admin exists).

const (
	sessionCookie   = "portwell_session"
	sessionLifetime = 12 * time.Hour
	tokenHashKey    = "auth.bootstrap_token_hash"
	tokenLoginKey   = "auth.token_login"
	tokenFileName   = "initial-admin-token.txt"
)

// sessions are stored in the database (hashed) so they survive restarts.
type sessions struct{ st *store.Store }

func newSessions(st *store.Store) *sessions { return &sessions{st: st} }

func (s *sessions) create(ctx context.Context, userID, method string) (string, error) {
	id := randomHex(32)
	return id, s.st.CreateSession(ctx, hashToken(id), store.Session{UserID: userID, Method: method, ExpiresAt: time.Now().Add(sessionLifetime)})
}

func (s *sessions) get(ctx context.Context, id string) (store.Session, bool) {
	if id == "" {
		return store.Session{}, false
	}
	return s.st.GetSession(ctx, hashToken(id))
}

func (s *sessions) drop(ctx context.Context, id string) {
	_ = s.st.DeleteSession(ctx, hashToken(id))
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// EnsureBootstrapToken creates the initial admin token on first start. It
// returns the plaintext token only when it was just created.
func EnsureBootstrapToken(ctx context.Context, st *store.Store, dataDir string) (string, string, error) {
	if _, err := st.GetSetting(ctx, tokenHashKey); err == nil {
		return "", "", nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return "", "", err
	}
	token := randomHex(24)
	if err := st.SetSetting(ctx, tokenHashKey, hashToken(token)); err != nil {
		return "", "", err
	}
	path := filepath.Join(dataDir, tokenFileName)
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return token, "", err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return token, "", fmt.Errorf("write %s: %w", path, err)
	}
	return token, path, nil
}

// ResetBootstrapToken replaces the admin token and turns token sign-in
// back on (CLI: portwell reset-token).
func ResetBootstrapToken(ctx context.Context, st *store.Store, dataDir string) (string, string, error) {
	token := randomHex(24)
	if err := st.SetSetting(ctx, tokenHashKey, hashToken(token)); err != nil {
		return "", "", err
	}
	if err := st.SetSetting(ctx, tokenLoginKey, "enabled"); err != nil {
		return "", "", err
	}
	path := filepath.Join(dataDir, tokenFileName)
	return token, path, os.WriteFile(path, []byte(token+"\n"), 0o600)
}

func (s *Server) tokenLoginEnabled(ctx context.Context) bool {
	v, err := s.store.GetSetting(ctx, tokenLoginKey)
	return err != nil || v != "disabled"
}

func (s *Server) checkToken(ctx context.Context, token string) bool {
	want, err := s.store.GetSetting(ctx, tokenHashKey)
	if err != nil || token == "" || !s.tokenLoginEnabled(ctx) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(want)) == 1
}

// principal is the signed-in web user.
type principal struct {
	SessionID string
	User      *store.User // nil for the bootstrap admin token
	Admin     bool
	Method    string
}

// ID returns the user id ("" for the bootstrap token).
func (p *principal) ID() string {
	if p.User == nil {
		return ""
	}
	return p.User.ID
}

// Name returns a display name for logs.
func (p *principal) Name() string {
	if p.User == nil {
		return "admin-token"
	}
	return p.User.Username
}

type ctxKey struct{}

func (s *Server) principal(r *http.Request) *principal {
	if p, ok := r.Context().Value(ctxKey{}).(*principal); ok {
		return p
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	sess, ok := s.sessions.get(r.Context(), c.Value)
	if !ok {
		return nil
	}
	p := &principal{SessionID: c.Value, Method: sess.Method}
	if sess.UserID == "" {
		if sess.Method != "token" {
			return nil
		}
		p.Admin = true
		return p
	}
	u, err := s.store.GetUser(r.Context(), sess.UserID)
	if err != nil || u.Disabled {
		return nil
	}
	p.User, p.Admin = u, auth.IsAdmin(r.Context(), s.store, u)
	return p
}

func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.principal(r)
		if p == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Sign in first.")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if !s.principal(r).Admin {
			writeError(w, http.StatusForbidden, "forbidden", "Administrator rights are required.")
			return
		}
		s.lastBase.Store(s.baseURL(r))
		next(w, r)
	})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID, method string) error {
	id, err := s.sessions.create(r.Context(), userID, method)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionLifetime.Seconds()),
	})
	return nil
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ip := s.clientIP(r)
	if s.auth != nil && s.auth.Limiter.Blocked(ip, "admin-token") {
		writeError(w, http.StatusTooManyRequests, "locked", auth.ErrLocked.Error())
		return
	}
	if !s.checkToken(r.Context(), body.Token) {
		if s.auth != nil {
			s.auth.Limiter.Fail(ip, "admin-token")
		}
		time.Sleep(500 * time.Millisecond) // slow down guessing
		s.auditWeb(r, nil, "login", false, "admin token rejected")
		writeError(w, http.StatusUnauthorized, "invalid_token", "The admin token is not valid.")
		return
	}
	if err := s.startSession(w, r, "", "token"); err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	s.auditWeb(r, nil, "login", true, "admin token")
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	u, err := s.auth.LocalPassword(r.Context(), body.Username, body.Password, s.clientIP(r))
	if errors.Is(err, auth.ErrLocked) {
		writeError(w, http.StatusTooManyRequests, "locked", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "The user name or password is not correct.")
		return
	}
	if err := s.startSession(w, r, u.ID, "password"); err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	_ = s.store.TouchLogin(r.Context(), u.ID)
	s.auditWeb(r, u, "login", true, "password")
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.drop(r.Context(), c.Value)
		s.web.drop(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

// sessionView is what the UI learns about the signed-in user.
type sessionView struct {
	Authenticated bool        `json:"authenticated"`
	Admin         bool        `json:"admin"`
	Method        string      `json:"method,omitempty"`
	User          *store.User `json:"user,omitempty"`
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	if p == nil {
		writeJSON(w, http.StatusOK, sessionView{})
		return
	}
	writeJSON(w, http.StatusOK, sessionView{Authenticated: true, Admin: p.Admin, Method: p.Method, User: p.User})
}

func (s *Server) handleAuthMethods(w http.ResponseWriter, r *http.Request) {
	entraOn := false
	if s.entra != nil {
		if set, err := s.entra.Load(r.Context()); err == nil {
			entraOn = set.Enabled
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"token":    s.tokenLoginEnabled(r.Context()),
		"password": true,
		"entra":    entraOn,
	})
}

func (s *Server) auditWeb(r *http.Request, u *store.User, action string, ok bool, detail string) {
	if s.audit == nil {
		return
	}
	e := store.AuditEvent{Protocol: "web", Action: action, RemoteAddr: s.clientIP(r), OK: ok, Detail: detail}
	if u != nil {
		e.UserID, e.Username = u.ID, u.Username
	} else if p := s.principal(r); p != nil {
		e.UserID, e.Username = p.ID(), p.Name()
	}
	s.audit.Add(e)
}
