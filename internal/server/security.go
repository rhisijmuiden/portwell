package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/rhisijmuiden/portwell/internal/bandwidth"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// ApplySecurity activates security settings in every component.
func (s *Server) ApplySecurity(set security.Settings) {
	s.guard.Apply(set)
	if s.auth != nil {
		s.auth.Limiter.Configure(set.LimiterPolicy())
	}
	s.bandwidth.SetProtocolLimits(set.Bandwidth)
}

// guardWeb refuses web requests from addresses the IP rules do not allow.
// WebDAV has its own check; the health endpoint stays reachable for
// monitoring and the reverse proxy.
func (s *Server) guardWeb(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" || s.guard == nil {
			next.ServeHTTP(w, r)
			return
		}
		if dav := s.davHandler(); dav != nil {
			p := dav.Prefix()
			if r.URL.Path == p || strings.HasPrefix(r.URL.Path, p+"/") {
				next.ServeHTTP(w, r)
				return
			}
		}
		if !s.guard.Allowed(security.ProtoWeb, s.clientIP(r)) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusForbidden, "ip_denied", "Access from your address is not allowed.")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, "Portwell: access from your address (%s) is not allowed.\n", s.clientIP(r))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityView(r *http.Request) map[string]any {
	return map[string]any{
		"settings":  s.guard.Settings(),
		"blocks":    s.auth.Limiter.List(),
		"yourIp":    s.clientIP(r),
		"protocols": security.AllProtocols,
	}
}

func (s *Server) handleGetSecurity(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.securityView(r))
}

func (s *Server) handlePutSecurity(w http.ResponseWriter, r *http.Request) {
	var set security.Settings
	if !decodeJSON(w, r, &set) {
		return
	}
	if err := set.Validate(); err != nil {
		badRequest(w, err.Error())
		return
	}
	ip := s.clientIP(r)
	if !security.Check(set, security.ProtoWeb, ip) {
		badRequest(w, fmt.Sprintf("These rules would block your own address (%s) from the web interface. Add an allow rule for it first.", ip))
		return
	}
	if err := security.Save(r.Context(), s.store, &set); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.ApplySecurity(set)
	s.auditWeb(r, nil, "security_changed", true, "")
	writeJSON(w, http.StatusOK, s.securityView(r))
}

func (s *Server) handleUnblock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IP   string `json:"ip"`
		User string `json:"user"`
		All  bool   `json:"all"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	switch {
	case body.All:
		s.auth.Limiter.UnblockAll()
		s.auditWeb(r, nil, "unblocked", true, "all addresses")
	case body.IP != "":
		s.auth.Limiter.Unblock(body.IP, body.User)
		detail := body.IP
		if body.User != "" {
			detail += " (" + body.User + ")"
		}
		s.auditWeb(r, nil, "unblocked", true, detail)
	default:
		badRequest(w, "Give an address to unblock.")
		return
	}
	writeJSON(w, http.StatusOK, s.securityView(r))
}

// ---------------------------------------------------------------- bandwidth

func validBandwidth(b store.Bandwidth) error {
	if b.UpKBps < 0 || b.DownKBps < 0 {
		return fmt.Errorf("bandwidth limits cannot be negative")
	}
	if b.UpKBps > 100*1024*1024 || b.DownKBps > 100*1024*1024 {
		return fmt.Errorf("bandwidth limit is too large")
	}
	return nil
}

func (s *Server) handleGetUserBandwidth(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetUser(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	own, err := s.store.UserBandwidth(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	eff, src, err := bandwidth.Effective(r.Context(), s.store, id)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"limit": own, "effective": eff, "source": src})
}

func (s *Server) handlePutUserBandwidth(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	u, err := s.store.GetUser(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	var b store.Bandwidth
	if !decodeJSON(w, r, &b) {
		return
	}
	if err := validBandwidth(b); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.SetUserBandwidth(r.Context(), id, b); err != nil {
		storeError(w, err)
		return
	}
	s.bandwidth.Invalidate(id)
	s.auditWeb(r, nil, "bandwidth_changed", true, "user "+u.Username)
	s.handleGetUserBandwidth(w, r)
}

func (s *Server) handleGetGroupBandwidth(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetGroup(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	b, err := s.store.GroupBandwidth(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"limit": b})
}

func (s *Server) handlePutGroupBandwidth(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.store.GetGroup(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	var b store.Bandwidth
	if !decodeJSON(w, r, &b) {
		return
	}
	if err := validBandwidth(b); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.SetGroupBandwidth(r.Context(), id, b); err != nil {
		storeError(w, err)
		return
	}
	s.bandwidth.Invalidate("")
	s.auditWeb(r, nil, "bandwidth_changed", true, "group "+g.Name)
	s.handleGetGroupBandwidth(w, r)
}
