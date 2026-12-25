// Package svc runs Portwell in the foreground or as a Windows service /
// systemd unit, and wires the components together.
package svc

import (
	"context"
	"errors"
	"fmt"
	"github.com/rhisijmuiden/portwell/internal/backup"
	"github.com/rhisijmuiden/portwell/internal/bandwidth"
	"github.com/rhisijmuiden/portwell/internal/mail"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kardianos/service"

	"github.com/rhisijmuiden/portwell/internal/alerts"
	"github.com/rhisijmuiden/portwell/internal/audit"
	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/entra"
	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/protocols"
	"github.com/rhisijmuiden/portwell/internal/safety"
	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/server"
	"github.com/rhisijmuiden/portwell/internal/stats"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/syncer"
	"github.com/rhisijmuiden/portwell/internal/updater"
	"github.com/rhisijmuiden/portwell/internal/version"
	"github.com/rhisijmuiden/portwell/internal/vfs"
	"github.com/rhisijmuiden/portwell/internal/webui"
)

// ServiceName is the Windows service / systemd unit name.
const ServiceName = "portwell"

// ExitRestart is the exit code used to let the service manager restart us.
const ExitRestart = 3

// NewService returns the platform service wrapper for the given config path.
func NewService(cfgPath string) (service.Service, *Program, error) {
	p := &Program{ConfigPath: cfgPath}
	sc := &service.Config{
		Name:        ServiceName,
		DisplayName: "Portwell File Server",
		Description: "Portwell: open-source file server (FTP, FTPS, SFTP, SCP, WebDAV) with a web UI.",
		Arguments:   []string{"run", "--config", cfgPath},
		Option: service.KeyValue{
			"OnFailure":              "restart", // Windows recovery: restart after update/crash
			"OnFailureDelayDuration": "5s",
			"OnFailureResetPeriod":   60,
			"DelayedAutoStart":       true,
			"Restart":                "always", // systemd
			"LimitNOFILE":            65536,
		},
	}
	s, err := service.New(p, sc)
	return s, p, err
}

// Program implements service.Interface.
type Program struct {
	ConfigPath string

	cancel context.CancelFunc
	done   chan struct{}
	svc    service.Service
	once   sync.Once
}

// Start is called by the service manager (or Run in the foreground).
func (p *Program) Start(s service.Service) error {
	p.svc = s
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.done = cancel, make(chan struct{})
	ready := make(chan error, 1)
	go func() {
		defer close(p.done)
		if err := run(ctx, p.ConfigPath, !service.Interactive(), ready); err != nil {
			slog.Error("portwell stopped with an error", "err", err)
			select {
			case ready <- err:
			default:
			}
			if !service.Interactive() {
				os.Exit(1)
			}
		}
	}()
	if service.Interactive() {
		return nil
	}
	// Report start-up failures to the service manager.
	select {
	case err := <-ready:
		return err
	case <-time.After(20 * time.Second):
		return nil
	}
}

// Stop shuts the server down gracefully.
func (p *Program) Stop(service.Service) error {
	p.once.Do(func() {
		if p.cancel != nil {
			p.cancel()
			select {
			case <-p.done:
			case <-time.After(15 * time.Second):
			}
		}
	})
	return nil
}

func newLogger(level string, w io.Writer) *slog.Logger {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: l}))
}

func run(ctx context.Context, cfgPath string, underService bool, ready chan<- error) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	var out io.Writer = os.Stderr
	if underService && runtime.GOOS == "windows" {
		// A Windows service has no console: keep the log in the data folder.
		if f, err := openLogFile(filepath.Join(cfg.DataDir, "logs")); err == nil {
			defer f.Close()
			out = f
		}
	}
	log := newLogger(cfg.Log.Level, out)
	slog.SetDefault(log)
	log.Info("starting portwell", "version", version.Version, "commit", version.Commit, "config", cfgPath, "dataDir", cfg.DataDir)

	dbPath := cfg.Database.DSN
	if cfg.Database.Driver == "sqlite" && dbPath == "" {
		dbPath = filepath.Join(cfg.DataDir, "portwell.db")
	}
	if err := backup.ApplyPendingRestore(cfg.DataDir, cfg.Path(), dbPath, cfg.Database.DSN, log); err != nil {
		log.Error("activating the restore failed; the previous files are kept in the data folder", "err", err)
	}

	st, err := store.Open(ctx, cfg.Database.Driver, cfg.Database.DSN, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	if token, path, err := server.EnsureBootstrapToken(ctx, st, cfg.DataDir); err != nil {
		return fmt.Errorf("bootstrap token: %w", err)
	} else if token != "" {
		log.Warn("first start: sign in to the web UI with this admin token", "token", token, "savedTo", path)
	}

	restart := func() {
		if underService {
			log.Info("exiting so the service manager restarts on the new version")
			os.Exit(ExitRestart)
		}
		if err := reexec(); err != nil {
			log.Error("restart failed, start portwell again manually", "err", err)
			os.Exit(ExitRestart)
		}
	}
	upd := &updater.Manager{
		Source:      &updater.GitHub{Repo: cfg.Update.Repository, BaseURL: cfg.Update.APIURL},
		InstallMode: updater.DetectInstallMode(underService),
		Disabled:    cfg.Update.Disabled,
		DockerImage: "ghcr.io/" + cfg.Update.Repository,
		Restart:     restart,
		Log:         log,
	}

	box, err := secret.Load(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("secret key: %w", err)
	}
	docker := upd.InstallMode == updater.ModeDocker
	if err := vfs.SetupCloud(filepath.Join(cfg.DataDir, "cloud-cache"), log); err != nil {
		return fmt.Errorf("folder for cloud uploads: %w", err)
	}
	vfsMgr := vfs.NewManager(st, box, log)
	defer vfsMgr.Close()
	reg := presence.New()
	defer reg.Close()
	activity := audit.New(st, log)
	defer activity.Close()
	var srv *server.Server
	mailSvc := mail.New(st, box, log)
	mailSvc.BaseURL = func() string { return srv.BaseURL() }
	// Alert rules see every activity event; set the hook before anything
	// can log one.
	alertEngine := alerts.New(st, mailSvc, log, func() string { return srv.BaseURL() })
	activity.OnEvent = alertEngine.Observe
	entraSvc := entra.New(st, box, log)
	var syncSvc *syncer.Service
	entraSvc.OnUserDisabled = func(id string) {
		reg.KickUser(id)
		syncSvc.CheckOwners(ctx)
	}
	vfsMgr.SSOApp = func(ctx context.Context) (string, string, string, error) {
		set, err := entraSvc.Load(ctx)
		return set.TenantID, set.ClientID, set.ClientSecret, err
	}
	go vfsMgr.RunUploads(ctx, func(name string, files int) {
		activity.Add(store.AuditEvent{Protocol: "system", Action: "cloud_upload", Path: name, OK: false, Detail: fmt.Sprintf("%d files cannot be uploaded; Portwell keeps trying", files)})
	})

	secSet, err := security.Load(ctx, st)
	if err != nil {
		log.Error("security settings are invalid, using defaults", "err", err)
	}
	guard := security.NewGuard(secSet)
	bw := bandwidth.New(st)
	limiter := auth.NewLimiter()
	limiter.OnBlock = func(proto, ip, user string, until time.Time) {
		detail := "address blocked until " + until.Format(time.RFC3339)
		if user != "" {
			detail = "user name blocked from this address until " + until.Format(time.RFC3339)
		}
		log.Warn("brute-force protection blocked a client", "protocol", proto, "ip", ip, "user", user, "until", until)
		activity.Add(store.AuditEvent{Username: user, Protocol: proto, Action: "blocked", RemoteAddr: ip, OK: false, Detail: detail})
	}

	var protoMgr *protocols.Manager
	authn := &auth.Authenticator{
		Store: st, Limiter: limiter, Log: log,
		AllowAccountPassword: func() bool { return protoMgr.Settings().AllowAccountPassword },
		OnFailure: func(proto, user, ip, reason string) {
			activity.Add(store.AuditEvent{Username: user, Protocol: proto, Action: "login", RemoteAddr: ip, OK: false, Detail: reason})
		},
		CheckMicrosoft: entraSvc.Check,
		MicrosoftStrict: func(ctx context.Context) bool {
			// When the settings can't be read, ask for the check: it fails too.
			_, strict, err := entraSvc.FileAccess(ctx)
			return strict || err != nil
		},
		Codes: auth.NewSignInCodes(),
	}
	trusted := server.ParseCIDRs(cfg.HTTP.TrustedProxies)
	deps := &protocols.Deps{Auth: authn, VFS: vfsMgr, Presence: reg, Audit: activity, Store: st, Log: log, DataDir: cfg.DataDir, TrustedProxies: trusted, Guard: guard, Bandwidth: bw,
		MicrosoftSignIn: func() (bool, string) {
			on, _, err := entraSvc.FileAccess(ctx)
			base := srv.BaseURL()
			if err != nil || !on || base == "" {
				return on && err == nil, ""
			}
			return true, base + "/connect"
		}}
	go entraSvc.WatchConnections(ctx, reg.MicrosoftUsers, reg.KickMicrosoft)
	protoMgr = protocols.NewManager(deps, func(r *http.Request) string { return srv.ClientIP(r) })
	backupSvc := backup.New(backup.Options{
		Store: st, Box: box, VFS: vfsMgr, Mail: mailSvc, Log: log, DataDir: cfg.DataDir, ConfigPath: cfg.Path(),
		DBDriver: cfg.Database.Driver, DSN: cfg.Database.DSN, BaseURL: func() string { return srv.BaseURL() }, Restart: restart,
	})
	go backupSvc.Run(ctx)
	protect := safety.New(ctx, safety.Options{Store: st, VFS: vfsMgr, Audit: activity, Mail: mailSvc, Log: log, BaseURL: func() string { return srv.BaseURL() }})
	vfsMgr.SetGuard(protect)
	go protect.Run(ctx)
	syncSvc = syncer.New(syncer.Options{
		Store: st, VFS: vfsMgr, Safety: protect, Audit: activity, Mail: mailSvc, Log: log,
		BaseURL: func() string { return srv.BaseURL() }, Settle: 3 * time.Second,
		Throttle: func(userID string) func(in, out int) { return bw.Throttle(userID, "sync") },
	})
	collector := stats.New(st, reg, log)
	// The alert engine and statistics collector write to the database when
	// they stop, so wait for them before the database closes.
	bgCtx, bgCancel := context.WithCancel(ctx)
	var bg sync.WaitGroup
	bg.Add(3)
	go func() { defer bg.Done(); alertEngine.Run(bgCtx) }()
	go func() { defer bg.Done(); collector.Run(bgCtx) }()
	defer func() { bgCancel(); bg.Wait() }()
	srv = server.New(server.Options{
		Config: cfg, Store: st, Updates: upd, UI: webui.FS(), Log: log, Box: box, VFS: vfsMgr,
		Presence: reg, Audit: activity, Auth: authn, Entra: entraSvc, Protocols: protoMgr, Docker: docker,
		Mail: mailSvc, Backup: backupSvc, Safety: protect, Sync: syncSvc, Alerts: alertEngine, Stats: collector, Guard: guard, Bandwidth: bw,
	})
	// These send mail with links to the server, which exists from here on.
	go entraSvc.Run(ctx)
	go func() { defer bg.Done(); syncSvc.Run(bgCtx) }()
	srv.ApplySecurity(secSet)
	protoSet, err := protocols.Load(ctx, st, docker)
	if err != nil {
		log.Error("protocol settings are invalid, using defaults", "err", err)
	}
	protoMgr.Apply(protoSet)
	defer protoMgr.Stop()

	httpSrv := &http.Server{
		Addr:              cfg.HTTP.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.HTTP.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.HTTP.Listen, err)
	}
	log.Info("web UI and API listening", "addr", ln.Addr().String())
	select {
	case ready <- nil:
	default:
	}

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	log.Info("shutting down")
	return httpSrv.Shutdown(shutdownCtx)
}

// ResetToken generates a new bootstrap admin token.
func ResetToken(cfgPath string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.Database.Driver, cfg.Database.DSN, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	token, path, err := server.ResetBootstrapToken(ctx, st, cfg.DataDir)
	if err != nil {
		return err
	}
	fmt.Printf("New admin token: %s\n(saved to %s)\n", token, path)
	return nil
}

// ResetIPRules removes every IP access rule (recovery when an
// administrator locked themselves out). The running server must be
// restarted to pick it up.
func ResetIPRules(cfgPath string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.Database.Driver, cfg.Database.DSN, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	set, err := security.Load(ctx, st)
	if err != nil {
		set = security.Defaults()
	}
	set.Rules, set.AllowlistOnly = []security.Rule{}, []string{}
	if err := security.Save(ctx, st, &set); err != nil {
		return err
	}
	fmt.Println("All IP access rules were removed. Restart Portwell to apply this.")
	return nil
}

// openLogFile opens logs/portwell.log, keeping one previous file of up to 20 MB.
func openLogFile(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "portwell.log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 20<<20 {
		_ = os.Rename(p, p+".1")
	}
	return os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
}
