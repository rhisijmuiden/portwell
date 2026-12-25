package server

import (
	"net/http"

	"github.com/rhisijmuiden/portwell/internal/entra"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// File access with a Microsoft 365 sign-in: linked app passwords and
// one-time codes for SFTP.

func (s *Server) microsoftStatus(r *http.Request, u *store.User) entra.LinkStatus {
	if s.entra == nil || s.auth == nil {
		return entra.LinkStatus{Status: "none"}
	}
	st, err := s.entra.LinkStatus(r.Context(), u)
	if err != nil {
		s.log.Warn("microsoft 365 link status", "user", u.Username, "err", err)
	}
	return st
}

func (s *Server) handleMicrosoftStatus(w http.ResponseWriter, r *http.Request) {
	u := s.principal(r).User
	if u == nil { // admin token
		writeJSON(w, http.StatusOK, entra.LinkStatus{Status: "none"})
		return
	}
	writeJSON(w, http.StatusOK, s.microsoftStatus(r, u))
}

// requireMicrosoft answers 409 unless Entra ID accepts the user's sign-in.
func (s *Server) requireMicrosoft(w http.ResponseWriter, r *http.Request, u *store.User) bool {
	if !s.microsoftStatus(r, u).Available {
		writeError(w, http.StatusConflict, "m365_unavailable", "Microsoft 365 sign-in for file access is not available for your account.")
		return false
	}
	if err := s.entra.Check(r.Context(), u); err != nil {
		writeError(w, http.StatusConflict, "m365_signin_required", "Sign in with Microsoft again first.")
		return false
	}
	return true
}

func (s *Server) handleSFTPCode(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil || !s.requireMicrosoft(w, r, u) {
		return
	}
	if s.auth.Codes == nil {
		writeError(w, http.StatusConflict, "m365_unavailable", "Sign-in codes are not available.")
		return
	}
	code, expires := s.auth.Codes.Issue(u.ID)
	s.auditWeb(r, u, "sftp_code_created", true, "")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "expiresAt": expires})
}
