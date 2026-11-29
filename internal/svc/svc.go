// Package svc runs Portwell in the foreground or as a Windows service /
// systemd unit, and wires the components together.
package svc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kardianos/service"

	"github.com/rhisijmuiden/portwell/internal/audit"
	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/entra"
	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/protocols"
	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/server"
	"github.com/rhisijmuiden/portwell/internal/store"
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

func newLogger(level string) *slog.Logger {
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
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}

func run(ctx context.Context, cfgPath string, underService bool, ready chan<- error) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	log := newLogger(cfg.Log.Level)
	slog.SetDefault(log)
	log.Info("starting portwell", "version", version.Version, "commit", version.Commit, "config", cfgPath, "dataDir", cfg.DataDir)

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
	vfsMgr := vfs.NewManager(st, box, log)
	defer vfsMgr.Close()
	reg := presence.New()
	defer reg.Close()
	activity := audit.New(st, log)
	defer activity.Close()
	entraSvc := entra.New(st, box, log)
	entraSvc.OnUserDisabled = reg.KickUser
	go entraSvc.Run(ctx)

	var protoMgr *protocols.Manager
	authn := &auth.Authenticator{
		Store: st, Limiter: auth.NewLimiter(), Log: log,
		AllowAccountPassword: func() bool { return protoMgr.Settings().AllowAccountPassword },
		OnFailure: func(proto, user, ip, reason string) {
			activity.Add(store.AuditEvent{Username: user, Protocol: proto, Action: "login", RemoteAddr: ip, OK: false, Detail: reason})
		},
	}
	trusted := server.ParseCIDRs(cfg.HTTP.TrustedProxies)
	deps := &protocols.Deps{Auth: authn, VFS: vfsMgr, Presence: reg, Audit: activity, Store: st, Log: log, DataDir: cfg.DataDir, TrustedProxies: trusted}
	var srv *server.Server
	protoMgr = protocols.NewManager(deps, func(r *http.Request) string { return srv.ClientIP(r) })
	srv = server.New(server.Options{
		Config: cfg, Store: st, Updates: upd, UI: webui.FS(), Log: log, Box: box, VFS: vfsMgr,
		Presence: reg, Audit: activity, Auth: authn, Entra: entraSvc, Protocols: protoMgr, Docker: docker,
	})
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
