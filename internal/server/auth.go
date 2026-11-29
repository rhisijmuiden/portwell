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

	"github.com/rhisijmuiden/portwell/internal/store"
)

// Phase 1 protects the admin API with a bootstrap admin token that is
// generated on first start. Phase 2 replaces this with Microsoft 365 /
// Entra ID sign-in and local accounts; the session handling stays.

const (
	sessionCookie   = "portwell_session"
	sessionLifetime = 12 * time.Hour
	tokenHashKey    = "auth.bootstrap_token_hash"
	tokenFileName   = "initial-admin-token.txt"
)

// sessions are stored in the database (hashed) so they survive restarts.
type sessions struct{ st *store.Store }

func newSessions(st *store.Store) *sessions { return &sessions{st: st} }

func (s *sessions) create(ctx context.Context) (string, error) {
	id := randomHex(32)
	return id, s.st.CreateSession(ctx, hashToken(id), time.Now().Add(sessionLifetime))
}

func (s *sessions) valid(ctx context.Context, id string) bool {
	return id != "" && s.st.SessionValid(ctx, hashToken(id))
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

// ResetBootstrapToken replaces the admin token (CLI: portwell reset-token).
func ResetBootstrapToken(ctx context.Context, st *store.Store, dataDir string) (string, string, error) {
	token := randomHex(24)
	if err := st.SetSetting(ctx, tokenHashKey, hashToken(token)); err != nil {
		return "", "", err
	}
	path := filepath.Join(dataDir, tokenFileName)
	return token, path, os.WriteFile(path, []byte(token+"\n"), 0o600)
}

func (s *Server) checkToken(ctx context.Context, token string) bool {
	want, err := s.store.GetSetting(ctx, tokenHashKey)
	if err != nil || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(want)) == 1
}

func (s *Server) authenticated(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	return err == nil && s.sessions.valid(r.Context(), c.Value)
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticated(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Sign in first.")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !s.checkToken(r.Context(), body.Token) {
		time.Sleep(500 * time.Millisecond) // slow down guessing
		writeError(w, http.StatusUnauthorized, "invalid_token", "The admin token is not valid.")
		return
	}
	id, err := s.sessions.create(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionLifetime.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.drop(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": s.authenticated(r)})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
