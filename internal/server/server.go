// Package server exposes the REST API and serves the embedded web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rhisijmuiden/portwell/internal/alerts"
	"github.com/rhisijmuiden/portwell/internal/audit"
	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/backup"
	"github.com/rhisijmuiden/portwell/internal/bandwidth"
	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/entra"
	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/protocols"
	"github.com/rhisijmuiden/portwell/internal/safety"
	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/stats"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/syncer"
	"github.com/rhisijmuiden/portwell/internal/updater"
	"github.com/rhisijmuiden/portwell/internal/version"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

const channelKey = "update.channel"

// Options are the components the server uses.
type Options struct {
	Config    config.Config
	Store     *store.Store
	Updates   *updater.Manager
	UI        fs.FS // nil when the web UI is not embedded
	Log       *slog.Logger
	Box       *secret.Box
	VFS       *vfs.Manager
	Presence  *presence.Registry
	Audit     *audit.Log
	Auth      *auth.Authenticator
	Entra     *entra.Service
	Protocols *protocols.Manager
	Mail      *pmail.Service
	Backup    *backup.Service
	Alerts    *alerts.Engine
	Stats     *stats.Collector
	Safety    *safety.Service
	Sync      *syncer.Service
	Docker    bool
	// Guard applies IP access rules; Bandwidth throttles transfers. Both
	// are created when nil.
	Guard     *security.Guard
	Bandwidth *bandwidth.Manager
}

// Server is the HTTP application.
type Server struct {
	cfg       config.Config
	store     *store.Store
	updates   *updater.Manager
	ui        fs.FS
	log       *slog.Logger
	sessions  *sessions
	started   time.Time
	box       *secret.Box
	vfs       *vfs.Manager
	presence  *presence.Registry
	audit     *audit.Log
	auth      *auth.Authenticator
	entra     *entra.Service
	protocols *protocols.Manager
	mail      *pmail.Service
	backup    *backup.Service
	safety    *safety.Service
	uploads   *uploadNotifier
	lastBase  atomic.Value // string: the external URL last seen on a request
	docker    bool
	trusted   []*net.IPNet
	web       *webPresence
	guard     *security.Guard
	bandwidth *bandwidth.Manager
	mfa       *mfaTickets
	alerts    *alerts.Engine
	stats     *stats.Collector
	sync      *syncer.Service
	// syncCreate makes the limit on jobs per user hold.
	syncCreate sync.Mutex
	remotes    remoteLimits
	// storageCache keeps the free space of the backends for a minute.
	storageCache storageCache
}

// New builds the server.
func New(o Options) *Server {
	s := &Server{
		cfg: o.Config, store: o.Store, updates: o.Updates, ui: o.UI, log: o.Log, sessions: newSessions(o.Store),
		started: time.Now(), box: o.Box, vfs: o.VFS, presence: o.Presence, audit: o.Audit, auth: o.Auth,
		entra: o.Entra, protocols: o.Protocols, mail: o.Mail, backup: o.Backup, safety: o.Safety, docker: o.Docker, trusted: ParseCIDRs(o.Config.HTTP.TrustedProxies),
	}
	s.web = newWebPresence(s)
	s.alerts, s.stats, s.sync = o.Alerts, o.Stats, o.Sync
	s.uploads = newUploadNotifier(s)
	s.guard, s.bandwidth, s.mfa = o.Guard, o.Bandwidth, newMFATickets()
	if s.guard == nil {
		s.guard = security.NewGuard(security.Defaults())
	}
	if s.bandwidth == nil {
		s.bandwidth = bandwidth.New(o.Store)
	}
	return s
}

// BaseURL is the external URL for mails sent outside a request: the
// configured public URL, or the one an administrator last used.
func (s *Server) BaseURL() string {
	if u := strings.TrimRight(s.cfg.HTTP.PublicURL, "/"); u != "" {
		return u
	}
	v, _ := s.lastBase.Load().(string)
	return v
}

// ClientIP returns the client's address, honouring trusted proxies.
func (s *Server) ClientIP(r *http.Request) string { return s.clientIP(r) }

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/auth/session", s.handleSession)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)

	mux.HandleFunc("GET /api/v1/auth/methods", s.handleAuthMethods)
	mux.HandleFunc("POST /api/v1/auth/login/password", s.handlePasswordLogin)
	mux.HandleFunc("POST /api/v1/auth/login/mfa", s.handleMFALogin)
	mux.HandleFunc("POST /api/v1/auth/login/mfa/setup", s.handleMFALoginSetup)
	mux.HandleFunc("POST /api/v1/auth/login/mfa/enroll", s.handleMFALoginEnroll)
	mux.HandleFunc("GET /api/v1/auth/entra/login", s.handleEntraLogin)
	mux.HandleFunc("GET "+entra.RedirectPath, s.handleEntraCallback)
	mux.HandleFunc("GET /api/v1/auth/invite/{token}", s.handleInviteInfo)
	mux.HandleFunc("POST /api/v1/auth/invite/{token}", s.handleInviteAccept)

	admin, user := s.requireAdmin, s.requireUser
	mux.HandleFunc("GET /api/v1/system/info", user(s.handleInfo))
	mux.HandleFunc("GET /api/v1/system/update", admin(s.handleCheckUpdate))
	mux.HandleFunc("POST /api/v1/system/update", admin(s.handleApplyUpdate))
	mux.HandleFunc("GET /api/v1/system/update/status", admin(s.handleUpdateStatus))
	mux.HandleFunc("PUT /api/v1/system/update/channel", admin(s.handleSetChannel))
	mux.HandleFunc("GET /api/v1/system/overview", admin(s.handleOverview))

	// The signed-in user's own account.
	mux.HandleFunc("GET /api/v1/me", user(s.handleMe))
	mux.HandleFunc("PUT /api/v1/me/password", user(s.handleMePassword))
	mux.HandleFunc("GET /api/v1/me/app-passwords", user(s.handleListAppPasswords))
	mux.HandleFunc("POST /api/v1/me/app-passwords", user(s.handleCreateAppPassword))
	mux.HandleFunc("DELETE /api/v1/me/app-passwords/{id}", user(s.handleDeleteAppPassword))
	mux.HandleFunc("GET /api/v1/me/ssh-keys", user(s.handleListSSHKeys))
	mux.HandleFunc("POST /api/v1/me/ssh-keys", user(s.handleCreateSSHKey))
	mux.HandleFunc("DELETE /api/v1/me/ssh-keys/{id}", user(s.handleDeleteSSHKey))
	mux.HandleFunc("GET /api/v1/me/mfa", user(s.handleMyMFA))
	mux.HandleFunc("POST /api/v1/me/mfa/setup", user(s.handleMyMFASetup))
	mux.HandleFunc("POST /api/v1/me/mfa/enable", user(s.handleMyMFAEnable))
	mux.HandleFunc("POST /api/v1/me/mfa/disable", user(s.handleMyMFADisable))
	mux.HandleFunc("POST /api/v1/me/mfa/recovery-codes", user(s.handleMyRecoveryCodes))
	mux.HandleFunc("GET /api/v1/me/shares", user(s.handleMyShares))
	mux.HandleFunc("GET /api/v1/me/connection", user(s.handleConnectionInfo))
	mux.HandleFunc("GET /api/v1/me/activity", user(s.handleMyActivity))
	mux.HandleFunc("GET /api/v1/me/drive-script", user(s.handleDriveScript))
	mux.HandleFunc("GET /api/v1/me/links", user(s.handleMyLinks))
	mux.HandleFunc("POST /api/v1/me/links", user(s.handleCreateLink))
	mux.HandleFunc("PUT /api/v1/me/links/{id}", user(s.handleUpdateLink))
	mux.HandleFunc("DELETE /api/v1/me/links/{id}", user(s.handleDeleteLink))
	mux.HandleFunc("GET /api/v1/links/settings", user(s.handleGetLinkSettings))

	// Web file manager (phase 3 UI) and live presence.
	mux.HandleFunc("GET /api/v1/files", user(s.handleFilesList))
	mux.HandleFunc("GET /api/v1/files/download", user(s.handleFilesDownload))
	mux.HandleFunc("PUT /api/v1/files/upload", user(s.handleFilesUpload))
	mux.HandleFunc("POST /api/v1/files/upload", user(s.handleFilesUploadMultipart))
	mux.HandleFunc("POST /api/v1/files/mkdir", user(s.handleFilesMkdir))
	mux.HandleFunc("POST /api/v1/files/move", user(s.handleFilesMove))
	mux.HandleFunc("POST /api/v1/files/copy", user(s.handleFilesCopy))
	mux.HandleFunc("POST /api/v1/files/delete", user(s.handleFilesDelete))
	mux.HandleFunc("GET /api/v1/files/zip", user(s.handleFilesZip))
	mux.HandleFunc("GET /api/v1/files/search", user(s.handleFilesSearch))
	mux.HandleFunc("GET /api/v1/files/stat", user(s.handleFilesStat))
	mux.HandleFunc("GET /api/v1/files/trash", user(s.handleMyTrash))
	mux.HandleFunc("POST /api/v1/files/trash/restore", user(s.handleMyTrashRestore))
	mux.HandleFunc("POST /api/v1/files/trash/delete", user(s.handleMyTrashDelete))
	mux.HandleFunc("GET /api/v1/files/versions", user(s.handleVersions))
	mux.HandleFunc("GET /api/v1/files/versions/{id}/download", user(s.handleVersionDownload))
	mux.HandleFunc("POST /api/v1/files/versions/{id}/restore", user(s.handleVersionRestore))
	mux.HandleFunc("GET /api/v1/me/quota", user(s.handleMyQuota))
	mux.HandleFunc("GET /api/v1/presence", user(s.handlePresence))
	mux.HandleFunc("POST /api/v1/presence/heartbeat", user(s.handlePresenceHeartbeat))
	mux.HandleFunc("GET /api/v1/presence/stream", user(s.handlePresenceStream))

	// Administration.
	mux.HandleFunc("GET /api/v1/users", admin(s.handleListUsers))
	mux.HandleFunc("POST /api/v1/users", admin(s.handleCreateUser))
	mux.HandleFunc("GET /api/v1/users/{id}", admin(s.handleGetUser))
	mux.HandleFunc("PUT /api/v1/users/{id}", admin(s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", admin(s.handleDeleteUser))
	mux.HandleFunc("PUT /api/v1/users/{id}/password", admin(s.handleSetUserPassword))
	mux.HandleFunc("POST /api/v1/users/{id}/invite", admin(s.handleCreateInvite))
	mux.HandleFunc("GET /api/v1/users/{id}/credentials", admin(s.handleUserCredentials))
	mux.HandleFunc("DELETE /api/v1/users/{id}/app-passwords/{pid}", admin(s.handleAdminDeleteAppPassword))
	mux.HandleFunc("DELETE /api/v1/users/{id}/ssh-keys/{kid}", admin(s.handleAdminDeleteSSHKey))
	mux.HandleFunc("GET /api/v1/users/{id}/access", admin(s.handleUserAccess))
	mux.HandleFunc("GET /api/v1/users/{id}/folders", admin(s.handleUserFolders))
	mux.HandleFunc("PUT /api/v1/users/{id}/folders", admin(s.handleSetUserFolders))
	mux.HandleFunc("GET /api/v1/users/{id}/grants", admin(s.handleUserGrants))
	mux.HandleFunc("PUT /api/v1/users/{id}/grants", admin(s.handleSetUserGrants))
	mux.HandleFunc("DELETE /api/v1/users/{id}/mfa", admin(s.handleAdminResetMFA))
	mux.HandleFunc("GET /api/v1/users/{id}/bandwidth", admin(s.handleGetUserBandwidth))
	mux.HandleFunc("PUT /api/v1/users/{id}/bandwidth", admin(s.handlePutUserBandwidth))

	mux.HandleFunc("GET /api/v1/groups", admin(s.handleListGroups))
	mux.HandleFunc("POST /api/v1/groups", admin(s.handleCreateGroup))
	mux.HandleFunc("GET /api/v1/me/m365", s.requireUser(s.handleMicrosoftStatus))
	mux.HandleFunc("POST /api/v1/me/sftp-code", s.requireUser(s.handleSFTPCode))

	mux.HandleFunc("GET /api/v1/groups/{id}", admin(s.handleGetGroup))
	mux.HandleFunc("PUT /api/v1/groups/{id}", admin(s.handleUpdateGroup))
	mux.HandleFunc("DELETE /api/v1/groups/{id}", admin(s.handleDeleteGroup))
	mux.HandleFunc("PUT /api/v1/groups/{id}/members", admin(s.handleSetGroupMembers))
	mux.HandleFunc("GET /api/v1/groups/{id}/bandwidth", admin(s.handleGetGroupBandwidth))
	mux.HandleFunc("PUT /api/v1/groups/{id}/bandwidth", admin(s.handlePutGroupBandwidth))

	mux.HandleFunc("GET /api/v1/security", admin(s.handleGetSecurity))
	mux.HandleFunc("PUT /api/v1/security", admin(s.handlePutSecurity))
	mux.HandleFunc("POST /api/v1/security/unblock", admin(s.handleUnblock))

	mux.HandleFunc("GET /api/v1/storage/types", admin(s.handleStorageTypes))
	mux.HandleFunc("GET /api/v1/storage/backends", admin(s.handleListBackends))
	mux.HandleFunc("POST /api/v1/storage/backends", admin(s.handleCreateBackend))
	mux.HandleFunc("POST /api/v1/storage/test", admin(s.handleTestBackend))
	mux.HandleFunc("POST /api/v1/storage/dropbox/token", admin(s.handleDropboxToken))
	mux.HandleFunc("GET /api/v1/storage/backends/{id}", admin(s.handleGetBackend))
	mux.HandleFunc("PUT /api/v1/storage/backends/{id}", admin(s.handleUpdateBackend))
	mux.HandleFunc("DELETE /api/v1/storage/backends/{id}", admin(s.handleDeleteBackend))
	mux.HandleFunc("POST /api/v1/storage/backends/{id}/test", admin(s.handleTestSavedBackend))
	mux.HandleFunc("GET /api/v1/storage/backends/{id}/browse", admin(s.handleBrowseBackend))

	mux.HandleFunc("GET /api/v1/shares", admin(s.handleListShares))
	mux.HandleFunc("POST /api/v1/shares", admin(s.handleCreateShare))
	mux.HandleFunc("GET /api/v1/shares/{id}", admin(s.handleGetShare))
	mux.HandleFunc("PUT /api/v1/shares/{id}", admin(s.handleUpdateShare))
	mux.HandleFunc("DELETE /api/v1/shares/{id}", admin(s.handleDeleteShare))
	mux.HandleFunc("PUT /api/v1/shares/{id}/grants", admin(s.handleSetGrants))

	mux.HandleFunc("GET /api/v1/settings/protocols", admin(s.handleGetProtocols))
	mux.HandleFunc("PUT /api/v1/settings/protocols", admin(s.handlePutProtocols))
	mux.HandleFunc("GET /api/v1/settings/entra", admin(s.handleGetEntra))
	mux.HandleFunc("PUT /api/v1/settings/entra", admin(s.handlePutEntra))
	mux.HandleFunc("POST /api/v1/settings/entra/test", admin(s.handleTestEntra))
	mux.HandleFunc("POST /api/v1/settings/entra/sync", admin(s.handleSyncEntra))
	mux.HandleFunc("GET /api/v1/settings/entra/groups", admin(s.handleSearchEntraGroups))
	mux.HandleFunc("GET /api/v1/settings/auth", admin(s.handleGetAuthSettings))
	mux.HandleFunc("PUT /api/v1/settings/auth", admin(s.handlePutAuthSettings))

	mux.HandleFunc("GET /api/v1/settings/links", admin(s.handleGetLinkSettings))
	mux.HandleFunc("PUT /api/v1/settings/links", admin(s.handlePutLinkSettings))
	mux.HandleFunc("GET /api/v1/links", admin(s.handleAllLinks))
	mux.HandleFunc("DELETE /api/v1/links/{id}", admin(s.handleDeleteLink))

	// File protection: recycle bin, versions, quotas, virus scanning.
	mux.HandleFunc("GET /api/v1/settings/protection", admin(s.handleGetProtection))
	mux.HandleFunc("PUT /api/v1/settings/protection", admin(s.handlePutProtection))
	mux.HandleFunc("POST /api/v1/settings/protection/antivirus/test", admin(s.handleTestAntivirus))
	mux.HandleFunc("GET /api/v1/protection/stats", admin(s.handleProtectionStats))
	mux.HandleFunc("GET /api/v1/protection/bin", admin(s.handleAllBin))
	mux.HandleFunc("POST /api/v1/protection/bin/restore", admin(s.handleBinRestore))
	mux.HandleFunc("POST /api/v1/protection/bin/delete", admin(s.handleBinDelete))
	mux.HandleFunc("GET /api/v1/quotas", admin(s.handleQuotas))
	mux.HandleFunc("PUT /api/v1/quotas", admin(s.handleSetQuota))
	mux.HandleFunc("POST /api/v1/quotas/recount", admin(s.handleRecountQuotas))

	// Public sharing links (no sign-in).
	mux.HandleFunc("GET /api/v1/public/links/{token}", s.handlePublicLink)
	mux.HandleFunc("POST /api/v1/public/links/{token}/unlock", s.handlePublicUnlock)
	mux.HandleFunc("GET /api/v1/public/links/{token}/list", s.handlePublicList)
	mux.HandleFunc("GET /api/v1/public/links/{token}/download", s.handlePublicDownload)
	mux.HandleFunc("GET /api/v1/public/links/{token}/zip", s.handlePublicZip)
	mux.HandleFunc("PUT /api/v1/public/links/{token}/upload", s.handlePublicUpload)

	// Mail (SMTP) and templates.
	mux.HandleFunc("GET /api/v1/settings/mail", admin(s.handleGetMail))
	mux.HandleFunc("PUT /api/v1/settings/mail", admin(s.handlePutMail))
	mux.HandleFunc("POST /api/v1/settings/mail/test", admin(s.handleTestMail))
	mux.HandleFunc("POST /api/v1/settings/mail/dkim", admin(s.handleGenerateDKIM))
	mux.HandleFunc("POST /api/v1/settings/mail/preview", admin(s.handleMailPreview))
	mux.HandleFunc("PUT /api/v1/settings/mail/logo", admin(s.handlePutLogo))
	mux.HandleFunc("DELETE /api/v1/settings/mail/logo", admin(s.handleDeleteLogo))
	mux.HandleFunc("GET /api/v1/mail/log", admin(s.handleMailLog))
	mux.HandleFunc("GET /api/v1/mail/status", user(s.handleMailStatus))
	mux.HandleFunc("POST /api/v1/me/links/{id}/send", user(s.handleSendLink))
	mux.HandleFunc("GET /api/v1/public/brand/logo", s.handlePublicLogo)

	// Backups and restore.
	mux.HandleFunc("GET /api/v1/backups/jobs", admin(s.handleListJobs))
	mux.HandleFunc("POST /api/v1/backups/jobs", admin(s.handleCreateJob))
	mux.HandleFunc("GET /api/v1/backups/jobs/{id}", admin(s.handleGetJob))
	mux.HandleFunc("PUT /api/v1/backups/jobs/{id}", admin(s.handleUpdateJob))
	mux.HandleFunc("DELETE /api/v1/backups/jobs/{id}", admin(s.handleDeleteJob))
	mux.HandleFunc("POST /api/v1/backups/jobs/{id}/run", admin(s.handleRunJob))
	mux.HandleFunc("POST /api/v1/backups/test", admin(s.handleTestTarget))
	mux.HandleFunc("POST /api/v1/backups/sets", admin(s.handleListSets))
	mux.HandleFunc("POST /api/v1/backups/sets/summary", admin(s.handleSetSummary))
	mux.HandleFunc("POST /api/v1/backups/sets/delete", admin(s.handleDeleteSet))
	mux.HandleFunc("POST /api/v1/backups/restore", admin(s.handleRestore))
	mux.HandleFunc("GET /api/v1/backups/runs", admin(s.handleListRuns))
	mux.HandleFunc("GET /api/v1/backups/runs/{id}", admin(s.handleGetRun))

	// Sync jobs. Users have their own, administrators see all of them.
	syncUser := s.syncUser
	mux.HandleFunc("GET /api/v1/sync/jobs", syncUser(s.handleListSyncJobs))
	mux.HandleFunc("POST /api/v1/sync/jobs", syncUser(s.handleCreateSyncJob))
	mux.HandleFunc("GET /api/v1/sync/jobs/{id}", syncUser(s.handleGetSyncJob))
	mux.HandleFunc("PUT /api/v1/sync/jobs/{id}", syncUser(s.handleUpdateSyncJob))
	mux.HandleFunc("DELETE /api/v1/sync/jobs/{id}", syncUser(s.handleDeleteSyncJob))
	mux.HandleFunc("PUT /api/v1/sync/jobs/{id}/enabled", syncUser(s.handleEnableSyncJob))
	mux.HandleFunc("POST /api/v1/sync/jobs/{id}/run", syncUser(s.handleRunSyncJob))
	mux.HandleFunc("GET /api/v1/sync/jobs/{id}/preview", syncUser(s.handleSyncPreview))
	mux.HandleFunc("POST /api/v1/sync/jobs/{id}/cancel", syncUser(s.handleCancelSyncJob))
	mux.HandleFunc("POST /api/v1/sync/jobs/{id}/takeover", admin(s.handleTakeOverSyncJob))
	mux.HandleFunc("GET /api/v1/sync/jobs/{id}/conflicts", syncUser(s.handleSyncConflicts))
	mux.HandleFunc("POST /api/v1/sync/jobs/{id}/conflicts", syncUser(s.handleResolveSync))
	mux.HandleFunc("GET /api/v1/sync/runs", syncUser(s.handleListSyncRuns))
	mux.HandleFunc("GET /api/v1/sync/runs/{id}", syncUser(s.handleGetSyncRun))
	mux.HandleFunc("GET /api/v1/sync/runs/{id}/items", syncUser(s.handleSyncItems))
	mux.HandleFunc("GET /api/v1/sync/runs/{id}/export", syncUser(s.handleSyncExport))
	mux.HandleFunc("POST /api/v1/sync/remote/browse", syncUser(s.handleBrowseRemote))
	mux.HandleFunc("GET /api/v1/sync/settings", admin(s.handleGetSyncSettings))
	mux.HandleFunc("PUT /api/v1/sync/settings", admin(s.handlePutSyncSettings))
	mux.HandleFunc("GET /api/v1/sync/digest", syncUser(s.handleGetSyncDigest))
	mux.HandleFunc("PUT /api/v1/sync/digest", syncUser(s.handlePutSyncDigest))

	mux.HandleFunc("GET /api/v1/connections", admin(s.handleConnections))
	mux.HandleFunc("DELETE /api/v1/connections/{id}", admin(s.handleKick))
	mux.HandleFunc("GET /api/v1/activity", admin(s.handleActivity))
	mux.HandleFunc("GET /api/v1/activity/export", admin(s.handleActivityExport))

	// Alert rules and statistics.
	mux.HandleFunc("GET /api/v1/alerts", admin(s.handleListAlerts))
	mux.HandleFunc("POST /api/v1/alerts", admin(s.handleCreateAlert))
	mux.HandleFunc("POST /api/v1/alerts/test", admin(s.handleTestAlert))
	mux.HandleFunc("PUT /api/v1/alerts/{id}", admin(s.handleUpdateAlert))
	mux.HandleFunc("DELETE /api/v1/alerts/{id}", admin(s.handleDeleteAlert))
	mux.HandleFunc("GET /api/v1/stats", admin(s.handleStats))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Unknown API endpoint.")
	})
	spa := s.spa()
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dav := s.davHandler(); dav != nil {
			p := dav.Prefix()
			if r.URL.Path == p || strings.HasPrefix(r.URL.Path, p+"/") {
				dav.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/" && r.Method == http.MethodOptions {
				protocols.DAVOptions(w) // Windows WebClient probes the root
				return
			}
		}
		spa.ServeHTTP(w, r)
	}))
	return securityHeaders(logRequests(s.log, s.guardWeb(mux)))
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

// Flush keeps Server-Sent Events (live presence) working through the logger.
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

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

// decodeOptionalJSON decodes a JSON body if one was sent.
func decodeOptionalJSON(r *http.Request, v any) error {
	if r.ContentLength == 0 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return nil
	}
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}
