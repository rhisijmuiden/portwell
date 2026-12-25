package server

import (
	"context"
	"github.com/rhisijmuiden/portwell/internal/backup"
	"github.com/rhisijmuiden/portwell/internal/mail"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rhisijmuiden/portwell/internal/alerts"
	"github.com/rhisijmuiden/portwell/internal/audit"
	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/entra"
	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/safety"
	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/stats"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/syncer"
	"github.com/rhisijmuiden/portwell/internal/updater"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

type noReleases struct{}

func (noReleases) Releases(context.Context) ([]updater.Release, error) { return nil, nil }

func setup(t *testing.T) (*httptest.Server, string) {
	dir := t.TempDir()
	st, err := store.Open(context.Background(), "sqlite", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	token, _, err := EnsureBootstrapToken(context.Background(), st, dir)
	if err != nil || token == "" {
		t.Fatalf("token: %q %v", token, err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>portwell</html>")}, "assets/app.js": {Data: []byte("x")}}
	srv := newTestServer(t, cfg, st, ui)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, token
}

func newTestServer(t *testing.T, cfg config.Config, st *store.Store, ui fstest.MapFS) *Server {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secret.Load(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := presence.New()
	t.Cleanup(reg.Close)
	act := audit.New(st, log)
	t.Cleanup(act.Close)
	mgr := vfs.NewManager(st, box, log)
	t.Cleanup(mgr.Close)
	authn := &auth.Authenticator{Store: st, Limiter: auth.NewLimiter(), Log: log}
	ms := mail.New(st, box, log)
	bs := backup.New(backup.Options{Store: st, Box: box, VFS: mgr, Mail: ms, Log: log, DataDir: cfg.DataDir, DBDriver: "sqlite"})
	prot := safety.New(context.Background(), safety.Options{Store: st, VFS: mgr, Audit: act, Mail: ms, Log: log})
	mgr.SetGuard(prot)
	eng := alerts.New(st, ms, log, nil)
	act.OnEvent = eng.Observe
	col := stats.New(st, reg, log)
	sy := syncer.New(syncer.Options{Store: st, VFS: mgr, Safety: prot, Audit: act, Mail: ms, Log: log, Tick: 50 * time.Millisecond, Recheck: 100 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 3)
	go func() { sy.Run(ctx); done <- struct{}{} }()
	go func() { eng.Run(ctx); done <- struct{}{} }()
	go func() { col.Run(ctx); done <- struct{}{} }()
	t.Cleanup(func() { cancel(); <-done; <-done; <-done })
	return New(Options{
		Config: cfg, Store: st, Updates: &updater.Manager{Source: noReleases{}, InstallMode: updater.ModeManual}, UI: ui, Log: log,
		Box: box, VFS: mgr, Presence: reg, Audit: act, Auth: authn, Entra: entra.New(st, box, log), Mail: ms, Backup: bs, Safety: prot,
		Alerts: eng, Stats: col, Sync: sy,
	})
}

func TestAuthFlowAndChannel(t *testing.T) {
	ts, token := setup(t)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}

	if resp, _ := c.Get(ts.URL + "/api/v1/system/info"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("info without session: %d", resp.StatusCode)
	}
	if resp, _ := c.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"token":"wrong"}`)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token: %d", resp.StatusCode)
	}
	if resp, _ := c.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"token":"`+token+`"}`)); resp.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	if resp, _ := c.Get(ts.URL + "/api/v1/system/info"); resp.StatusCode != http.StatusOK {
		t.Fatalf("info: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/system/update/channel", strings.NewReader(`{"channel":"test"}`))
	req.Header.Set("Content-Type", "application/json")
	if resp, _ := c.Do(req); resp.StatusCode != http.StatusOK {
		t.Fatalf("set channel: %d", resp.StatusCode)
	}
	resp, _ := c.Get(ts.URL + "/api/v1/system/update")
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"channel":"test"`) {
		t.Fatalf("check update: %s", b)
	}
}

func TestSPAFallback(t *testing.T) {
	ts, _ := setup(t)
	for _, p := range []string{"/", "/admin/users", "/info"} {
		resp, _ := http.Get(ts.URL + p)
		b, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(b), "portwell") {
			t.Fatalf("%s: %s", p, b)
		}
	}
	resp, _ := http.Get(ts.URL + "/api/nope")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown api: %d", resp.StatusCode)
	}
}

// Fast scrypt for encrypted test backups (the race detector makes it slow).
func init() { backup.ScryptWorkFactor = 10 }
