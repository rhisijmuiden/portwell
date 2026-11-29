// Package server exposes the REST API and serves the embedded web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/updater"
	"github.com/rhisijmuiden/portwell/internal/version"
)

const channelKey = "update.channel"

// Server is the HTTP application.
type Server struct {
	cfg      config.Config
	store    *store.Store
	updates  *updater.Manager
	ui       fs.FS
	log      *slog.Logger
	sessions *sessions
	started  time.Time
}

// New builds the server. ui may be nil when the web UI is not embedded.
func New(cfg config.Config, st *store.Store, upd *updater.Manager, ui fs.FS, log *slog.Logger) *Server {
	return &Server{cfg: cfg, store: st, updates: upd, ui: ui, log: log, sessions: newSessions(st), started: time.Now()}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/auth/session", s.handleSession)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)

	mux.HandleFunc("GET /api/v1/system/info", s.requireAuth(s.handleInfo))
	mux.HandleFunc("GET /api/v1/system/update", s.requireAuth(s.handleCheckUpdate))
	mux.HandleFunc("POST /api/v1/system/update", s.requireAuth(s.handleApplyUpdate))
	mux.HandleFunc("GET /api/v1/system/update/status", s.requireAuth(s.handleUpdateStatus))
	mux.HandleFunc("PUT /api/v1/system/update/channel", s.requireAuth(s.handleSetChannel))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Unknown API endpoint.")
	})
	mux.Handle("/", s.spa())
	return securityHeaders(logRequests(s.log, mux))
}

func (s *Server) channel(ctx context.Context) string {
	if v, err := s.store.GetSetting(ctx, channelKey); err == nil && (v == version.ChannelProduction || v == version.ChannelTest) {
		return v
	}
	return s.cfg.Update.Channel
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status, code := "ok", http.StatusOK
	if err := s.store.Ping(ctx); err != nil {
		status, code = "degraded", http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]string{"status": status, "version": version.Version})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"build":         version.Get(),
		"channel":       s.channel(r.Context()),
		"installMode":   s.updates.InstallMode,
		"canSelfUpdate": s.updates.CanSelfUpdate(),
		"database":      s.store.Driver(),
		"startedAt":     s.started.UTC(),
		"uptimeSeconds": int64(time.Since(s.started).Seconds()),
		"repository":    "https://github.com/" + s.cfg.Update.Repository,
		"license":       "Apache-2.0",
	})
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if src, ok := s.updates.Source.(*updater.GitHub); ok && r.URL.Query().Get("refresh") == "1" {
		src.Invalidate()
	}
	res, err := s.updates.Check(r.Context(), s.channel(r.Context()))
	if err != nil {
		writeError(w, http.StatusBadGateway, "update_check_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	rel, err := s.updates.Apply(r.Context(), s.channel(r.Context()))
	switch {
	case errors.Is(err, updater.ErrNotSupported):
		writeError(w, http.StatusConflict, "not_supported", err.Error())
	case errors.Is(err, updater.ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, "update_failed", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"target": rel, "status": s.updates.Status()})
	}
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updates.Status())
}

func (s *Server) handleSetChannel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel string `json:"channel"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Channel != version.ChannelProduction && body.Channel != version.ChannelTest {
		writeError(w, http.StatusBadRequest, "invalid_channel", "Channel must be production or test.")
		return
	}
	if err := s.store.SetSetting(r.Context(), channelKey, body.Channel); err != nil {
		writeError(w, http.StatusInternalServerError, "store_failed", err.Error())
		return
	}
	s.log.Info("update channel changed", "channel", body.Channel)
	writeJSON(w, http.StatusOK, map[string]string{"channel": body.Channel})
}

// spa serves the embedded UI and falls back to index.html for client routes.
func (s *Server) spa() http.Handler {
	if s.ui == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("Portwell " + version.Version + " is running. The web UI is not included in this build (run `make web`).\n"))
		})
	}
	files := http.FileServer(http.FS(s.ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := s.ui.Open(p); err == nil {
				f.Close()
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, errCode, msg string) {
	writeJSON(w, code, map[string]string{"error": errCode, "message": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "json_required", "Send application/json.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json", err.Error())
		return false
	}
	return true
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }

func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.code, "dur", time.Since(start))
		}
	})
}
