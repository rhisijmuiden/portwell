package server

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// Two-factor sign-in (TOTP) for local accounts. After the password is
// accepted the browser gets a short-lived ticket instead of a session; the
// ticket is exchanged for a session with a code from the authenticator app
// or a recovery code. When the policy requires two-factor sign-in and the
// account has none yet, the ticket is used to enrol first.

const (
	mfaIssuer        = "Portwell"
	mfaTicketTTL     = 5 * time.Minute
	mfaTicketTries   = 5
	recoveryCodeSize = 10
)

type mfaTicket struct {
	userID  string
	enroll  bool // the account must set up two-factor sign-in first
	expires time.Time
	tries   int
}

type mfaTickets struct {
	mu sync.Mutex
	m  map[string]*mfaTicket
}

func newMFATickets() *mfaTickets { return &mfaTickets{m: map[string]*mfaTicket{}} }

func (t *mfaTickets) issue(userID string, enroll bool) string {
	id := randomHex(32)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for k, v := range t.m {
		if now.After(v.expires) {
			delete(t.m, k)
		}
	}
	t.m[hashToken(id)] = &mfaTicket{userID: userID, enroll: enroll, expires: now.Add(mfaTicketTTL)}
	return id
}

// get returns the ticket and counts an attempt; a ticket dies after too
// many attempts.
func (t *mfaTickets) get(id string, attempt bool) (*mfaTicket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := hashToken(id)
	v := t.m[k]
	if v == nil || time.Now().After(v.expires) {
		delete(t.m, k)
		return nil, false
	}
	if attempt {
		v.tries++
		if v.tries > mfaTicketTries {
			delete(t.m, k)
			return nil, false
		}
	}
	c := *v
	return &c, true
}

func (t *mfaTickets) drop(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, hashToken(id))
}

// mfaRequired reports whether policy requires two-factor sign-in for u.
func (s *Server) mfaRequired(r *http.Request, u *store.User) bool {
	if u == nil || u.Source != "local" {
		return false
	}
	return s.guard.Settings().MFARequired(auth.IsAdmin(r.Context(), s.store, u))
}

// finishPasswordStep decides what happens after a correct local password:
// a session, a two-factor challenge or a forced enrolment.
func (s *Server) finishPasswordStep(w http.ResponseWriter, r *http.Request, u *store.User, how string) {
	switch {
	case s.store.MFAEnabled(r.Context(), u.ID):
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false, "mfa": "verify", "ticket": s.mfa.issue(u.ID, false)})
	case s.mfaRequired(r, u):
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false, "mfa": "enroll", "ticket": s.mfa.issue(u.ID, true)})
	default:
		if err := s.startSession(w, r, u.ID, "password"); err != nil {
			writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
			return
		}
		_ = s.store.TouchLogin(r.Context(), u.ID)
		s.auditWeb(r, u, "login", true, how)
		writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
	}
}

// verifyMFA checks a TOTP or recovery code for a user with two-factor
// sign-in. It returns how the code was accepted ("totp" or "recovery").
func (s *Server) verifyMFA(r *http.Request, userID, code string) (string, error) {
	ctx := r.Context()
	m, err := s.store.GetMFA(ctx, userID)
	if err != nil || !m.Enabled {
		return "", errors.New("two-factor sign-in is not set up")
	}
	if auth.LooksLikeTOTP(code) {
		secret, err := s.box.Open(m.Secret)
		if err != nil {
			return "", err
		}
		step, ok := auth.CheckTOTP(secret, code, time.Now())
		if !ok {
			return "", auth.ErrInvalid
		}
		if fresh, err := s.store.UseMFAStep(ctx, userID, step); err != nil || !fresh {
			return "", auth.ErrInvalid // replayed code
		}
		return "totp", nil
	}
	ok, err := s.store.UseRecoveryCode(ctx, userID, auth.HashRecoveryCode(code))
	if err != nil || !ok {
		return "", auth.ErrInvalid
	}
	return "recovery", nil
}

func (s *Server) mfaFail(r *http.Request, u *store.User, detail string) {
	ip := s.clientIP(r)
	name := ""
	if u != nil {
		name = u.Username
	}
	s.auth.Limiter.Fail("web", ip, name)
	time.Sleep(300 * time.Millisecond)
	s.auditWeb(r, u, "login", false, detail)
}

// handleMFALogin finishes a sign-in with a code (POST /auth/login/mfa).
func (s *Server) handleMFALogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, ok := s.mfa.get(body.Ticket, true)
	if !ok || t.enroll {
		writeError(w, http.StatusUnauthorized, "mfa_expired", "The sign-in has expired. Enter your password again.")
		return
	}
	u, err := s.store.GetUser(r.Context(), t.userID)
	if err != nil || u.Disabled {
		writeError(w, http.StatusUnauthorized, "mfa_expired", "The sign-in has expired. Enter your password again.")
		return
	}
	if s.auth.Limiter.Blocked("web", s.clientIP(r), u.Username) {
		writeError(w, http.StatusTooManyRequests, "locked", auth.ErrLocked.Error())
		return
	}
	how, err := s.verifyMFA(r, u.ID, body.Code)
	if err != nil {
		s.mfaFail(r, u, "wrong two-factor code")
		writeError(w, http.StatusUnauthorized, "invalid_code", "The code is not correct.")
		return
	}
	s.mfa.drop(body.Ticket)
	s.auth.Limiter.Success(s.clientIP(r), u.Username)
	if err := s.startSession(w, r, u.ID, "password"); err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	_ = s.store.TouchLogin(r.Context(), u.ID)
	s.auditWeb(r, u, "login", true, "password + "+how)
	left, _ := s.store.RecoveryCodesLeft(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "recoveryCodesLeft": left, "usedRecoveryCode": how == "recovery"})
}

// newEnrolment stores a pending secret for u and returns it for the app.
func (s *Server) newEnrolment(w http.ResponseWriter, r *http.Request, u *store.User) {
	account := u.Username
	if u.Email != "" {
		account = u.Email
	}
	k, err := auth.NewTOTP(mfaIssuer, account)
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.StartMFA(r.Context(), u.ID, s.box.Seal(k.Secret)); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "mfa_enabled", "Two-factor sign-in is already on.")
			return
		}
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, k)
}

// confirmEnrolment checks the first code against the pending secret,
// activates two-factor sign-in and returns fresh recovery codes.
func (s *Server) confirmEnrolment(r *http.Request, u *store.User, code string) ([]string, error) {
	m, err := s.store.GetMFA(r.Context(), u.ID)
	if err != nil || m.Enabled {
		return nil, errors.New("start the set-up again")
	}
	secret, err := s.box.Open(m.Secret)
	if err != nil {
		return nil, err
	}
	step, ok := auth.CheckTOTP(secret, code, time.Now())
	if !ok {
		return nil, auth.ErrInvalid
	}
	codes, hashes := auth.NewRecoveryCodes(recoveryCodeSize)
	if err := s.store.EnableMFA(r.Context(), u.ID, step, hashes); err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *Server) ticketUser(w http.ResponseWriter, r *http.Request, ticket string, attempt bool) *store.User {
	t, ok := s.mfa.get(ticket, attempt)
	if !ok || !t.enroll {
		writeError(w, http.StatusUnauthorized, "mfa_expired", "The sign-in has expired. Enter your password again.")
		return nil
	}
	u, err := s.store.GetUser(r.Context(), t.userID)
	if err != nil || u.Disabled {
		writeError(w, http.StatusUnauthorized, "mfa_expired", "The sign-in has expired. Enter your password again.")
		return nil
	}
	return u
}

// handleMFALoginSetup starts a forced enrolment during sign-in.
func (s *Server) handleMFALoginSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ticket string `json:"ticket"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if u := s.ticketUser(w, r, body.Ticket, false); u != nil {
		s.newEnrolment(w, r, u)
	}
}

// handleMFALoginEnroll confirms a forced enrolment and signs in.
func (s *Server) handleMFALoginEnroll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	u := s.ticketUser(w, r, body.Ticket, true)
	if u == nil {
		return
	}
	codes, err := s.confirmEnrolment(r, u, body.Code)
	if err != nil {
		s.mfaFail(r, u, "wrong code while setting up two-factor sign-in")
		writeError(w, http.StatusUnauthorized, "invalid_code", "The code is not correct. Check the time on your phone and try again.")
		return
	}
	s.mfa.drop(body.Ticket)
	if err := s.startSession(w, r, u.ID, "password"); err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	_ = s.store.TouchLogin(r.Context(), u.ID)
	s.auditWeb(r, u, "mfa_enabled", true, "during sign-in")
	s.auditWeb(r, u, "login", true, "password + totp")
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "recoveryCodes": codes})
}

// ---------------------------------------------------------------- own account

func (s *Server) handleMyMFA(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	enabled := s.store.MFAEnabled(r.Context(), u.ID)
	left := 0
	if enabled {
		left, _ = s.store.RecoveryCodesLeft(r.Context(), u.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available": u.Source == "local", "enabled": enabled, "required": s.mfaRequired(r, u), "recoveryCodesLeft": left,
	})
}

func (s *Server) handleMyMFASetup(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	if u.Source != "local" {
		badRequest(w, "Microsoft 365 accounts use the multi-factor authentication of Microsoft.")
		return
	}
	s.newEnrolment(w, r, u)
}

func (s *Server) handleMyMFAEnable(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	codes, err := s.confirmEnrolment(r, u, body.Code)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_code", "The code is not correct. Check the time on your phone and try again.")
		return
	}
	s.auditWeb(r, u, "mfa_enabled", true, "")
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// checkMFAProof requires a current code (or recovery code) for changes to
// an account with two-factor sign-in.
func (s *Server) checkMFAProof(w http.ResponseWriter, r *http.Request, u *store.User, code string) bool {
	if s.auth.Limiter.Blocked("web", s.clientIP(r), u.Username) {
		writeError(w, http.StatusTooManyRequests, "locked", auth.ErrLocked.Error())
		return false
	}
	if _, err := s.verifyMFA(r, u.ID, code); err != nil {
		s.mfaFail(r, u, "wrong two-factor code")
		writeError(w, http.StatusForbidden, "invalid_code", "The code is not correct.")
		return false
	}
	return true
}

func (s *Server) handleMyMFADisable(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if s.mfaRequired(r, u) {
		writeError(w, http.StatusConflict, "mfa_required", "Two-factor sign-in is required for your account by the administrator.")
		return
	}
	if !s.checkMFAProof(w, r, u, body.Code) {
		return
	}
	if err := s.store.DisableMFA(r.Context(), u.ID); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, "mfa_disabled", true, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMyRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !s.checkMFAProof(w, r, u, body.Code) {
		return
	}
	codes, hashes := auth.NewRecoveryCodes(recoveryCodeSize)
	if err := s.store.ReplaceRecoveryCodes(r.Context(), u.ID, hashes); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, "mfa_recovery_codes", true, "")
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// handleAdminResetMFA turns two-factor sign-in off for a user (lost phone).
func (s *Server) handleAdminResetMFA(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.DisableMFA(r.Context(), u.ID); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "mfa_reset", true, u.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
