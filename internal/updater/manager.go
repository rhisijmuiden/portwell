package updater

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/rhisijmuiden/portwell/internal/version"
)

// Install modes describe how Portwell was installed, which decides whether
// it can replace itself.
const (
	ModeWindowsService = "windows-service"
	ModeSystemd        = "systemd"
	ModeDocker         = "docker"
	ModeManual         = "manual"
)

// DetectInstallMode guesses how this instance was installed.
func DetectInstallMode(underService bool) string {
	if m := os.Getenv("PORTWELL_INSTALL_MODE"); m != "" {
		return m
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return ModeDocker
	}
	if underService {
		if runtime.GOOS == "windows" {
			return ModeWindowsService
		}
		return ModeSystemd
	}
	return ModeManual
}

// State of an update job.
type State string

const (
	StateIdle        State = "idle"
	StateDownloading State = "downloading"
	StateVerifying   State = "verifying"
	StateInstalling  State = "installing"
	StateRestarting  State = "restarting"
	StateFailed      State = "failed"
)

// Status is reported to the UI while an update runs.
type Status struct {
	State     State     `json:"state"`
	Target    string    `json:"target,omitempty"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CheckResult is the answer to "is there an update?".
type CheckResult struct {
	CurrentVersion  string   `json:"currentVersion"`
	Channel         string   `json:"channel"`
	Latest          *Release `json:"latest"`
	UpdateAvailable bool     `json:"updateAvailable"`
	// Downgrade is true when moving to the latest release of the selected
	// channel means going back (e.g. leaving test for production).
	Downgrade     bool      `json:"downgrade"`
	CanSelfUpdate bool      `json:"canSelfUpdate"`
	InstallMode   string    `json:"installMode"`
	DockerImage   string    `json:"dockerImage,omitempty"`
	CheckedAt     time.Time `json:"checkedAt"`
}

// Manager coordinates checks and installs.
type Manager struct {
	Source      Source
	InstallMode string
	Disabled    bool
	DockerImage string
	// Restart is called after a successful install. It should make the
	// process come back on the new binary (service restart or re-exec).
	Restart func()
	Log     *slog.Logger

	mu     sync.Mutex
	status Status
}

// ErrBusy means an update is already running.
var ErrBusy = errors.New("an update is already in progress")

// ErrNotSupported means this install cannot update itself.
var ErrNotSupported = errors.New("self-update is not available for this installation")

// CanSelfUpdate reports whether Apply can work here.
func (m *Manager) CanSelfUpdate() bool {
	return !m.Disabled && m.InstallMode != ModeDocker
}

// Check finds the newest release on channel.
func (m *Manager) Check(ctx context.Context, channel string) (CheckResult, error) {
	res := CheckResult{
		CurrentVersion: version.Version,
		Channel:        channel,
		CanSelfUpdate:  m.CanSelfUpdate(),
		InstallMode:    m.InstallMode,
		CheckedAt:      time.Now().UTC(),
	}
	if m.InstallMode == ModeDocker {
		res.DockerImage = m.DockerImage + ":" + dockerTag(channel)
	}
	rels, err := m.Source.Releases(ctx)
	if err != nil {
		return res, err
	}
	latest := Pick(rels, channel)
	res.Latest = latest
	if latest != nil {
		cmp := Compare(latest.Version, version.Version)
		res.UpdateAvailable = cmp > 0
		// Leaving the test channel: offer the newest production release
		// even though it is lower than the running test build.
		if cmp < 0 && channel == version.ChannelProduction && version.BuildChannel(version.Version) == version.ChannelTest {
			res.UpdateAvailable, res.Downgrade = true, true
		}
	}
	return res, nil
}

func dockerTag(channel string) string {
	if channel == version.ChannelTest {
		return "test"
	}
	return "latest"
}

// Status returns the current update job status.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.State == "" {
		return Status{State: StateIdle, UpdatedAt: time.Now().UTC()}
	}
	return m.status
}

func (m *Manager) set(s State, target, errMsg string) {
	m.mu.Lock()
	m.status = Status{State: s, Target: target, Error: errMsg, UpdatedAt: time.Now().UTC()}
	m.mu.Unlock()
}

// Apply starts installing the latest release of channel in the background.
func (m *Manager) Apply(ctx context.Context, channel string) (*Release, error) {
	if !m.CanSelfUpdate() {
		return nil, ErrNotSupported
	}
	m.mu.Lock()
	busy := m.status.State != "" && m.status.State != StateIdle && m.status.State != StateFailed
	m.mu.Unlock()
	if busy {
		return nil, ErrBusy
	}
	res, err := m.Check(ctx, channel)
	if err != nil {
		return nil, err
	}
	if !res.UpdateAvailable || res.Latest == nil {
		return nil, errors.New("no update available")
	}
	rel := res.Latest
	m.set(StateDownloading, rel.Version, "")
	go m.run(rel)
	return rel, nil
}

func (m *Manager) run(rel *Release) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	bin, err := Fetch(ctx, nil, rel, func(step string) {
		m.set(State(step), rel.Version, "")
	})
	if err == nil {
		m.set(StateInstalling, rel.Version, "")
		err = Install(bin)
	}
	if err != nil {
		m.logger().Error("update failed", "target", rel.Version, "err", err)
		m.set(StateFailed, rel.Version, err.Error())
		return
	}
	m.logger().Info("update installed, restarting", "from", version.Version, "to", rel.Version)
	m.set(StateRestarting, rel.Version, "")
	if m.Restart != nil {
		// Give the UI a moment to read the "restarting" state.
		time.AfterFunc(1500*time.Millisecond, m.Restart)
	}
}

func (m *Manager) logger() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}
