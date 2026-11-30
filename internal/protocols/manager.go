package protocols

import (
	"net/http"
	"sync"
	"time"
)

// Status of one protocol listener.
type Status struct {
	Name    string    `json:"name"`
	Enabled bool      `json:"enabled"`
	Running bool      `json:"running"`
	Addr    string    `json:"addr,omitempty"`
	Error   string    `json:"error,omitempty"`
	Since   time.Time `json:"since,omitempty"`
}

// Manager starts, stops and reconfigures the protocol servers.
type Manager struct {
	deps     *Deps
	clientIP func(*http.Request) string

	mu       sync.Mutex
	set      Settings
	certs    *certSource
	ftp      *ftpServer
	ftps     *ftpServer
	ssh      *sshServer
	dav      *WebDAV
	status   map[string]*Status
	certInfo map[string]any
}

// NewManager returns a stopped manager.
func NewManager(d *Deps, clientIP func(*http.Request) string) *Manager {
	return &Manager{deps: d, clientIP: clientIP, status: map[string]*Status{}}
}

// Settings returns the active settings.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

// Apply (re)starts the servers whose settings changed.
func (m *Manager) Apply(s Settings) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.set
	first := m.status["ftp"] == nil
	m.set = s

	tlsChanged := first || old.TLS != s.TLS || old.PublicHost != s.PublicHost
	if tlsChanged {
		m.certs = nil
		hosts := []string{}
		if s.PublicHost != "" {
			hosts = append(hosts, s.PublicHost)
		}
		c, err := newCertSource(m.deps.DataDir, s.TLS, hosts)
		if err != nil {
			m.deps.Log.Error("FTPS certificate unavailable", "err", err)
		} else {
			m.certs = c
		}
	}

	if first || tlsChanged || old.FTP != s.FTP {
		if m.ftp != nil {
			m.ftp.stop()
			m.ftp = nil
		}
		if m.ftps != nil {
			m.ftps.stop()
			m.ftps = nil
		}
		ftpCfg := s.FTP
		if m.certs == nil && ftpCfg.TLS != "off" {
			ftpCfg.TLS = "off"
		}
		m.start("ftp", s.FTP.Enabled, func() (string, error) {
			srv, err := startFTP(m.deps, ftpCfg, m.certs, false)
			if err != nil {
				return "", err
			}
			m.ftp = srv
			return srv.addr(), nil
		})
		m.start("ftps", s.FTP.ImplicitEnabled && m.certs != nil, func() (string, error) {
			srv, err := startFTP(m.deps, ftpCfg, m.certs, true)
			if err != nil {
				return "", err
			}
			m.ftps = srv
			return srv.addr(), nil
		})
		if s.FTP.ImplicitEnabled && m.certs == nil {
			m.status["ftps"].Error = "no TLS certificate available"
		}
	}

	if first || old.SFTP != s.SFTP {
		if m.ssh != nil {
			m.ssh.stop()
			m.ssh = nil
		}
		m.start("sftp", s.SFTP.Enabled, func() (string, error) {
			srv, err := startSSH(m.deps, s.SFTP)
			if err != nil {
				return "", err
			}
			m.ssh = srv
			return srv.addr(), nil
		})
	}

	if first || old.WebDAV != s.WebDAV {
		if m.dav != nil {
			m.dav.Close()
			m.dav = nil
		}
		st := &Status{Name: "webdav", Enabled: s.WebDAV.Enabled, Since: time.Now().UTC()}
		if s.WebDAV.Enabled {
			m.dav = NewWebDAV(m.deps, s.WebDAV.Prefix, m.clientIP)
			st.Running, st.Addr = true, s.WebDAV.Prefix
		}
		m.status["webdav"] = st
	}
	if m.certs != nil {
		m.certInfo = m.certs.Info()
	} else {
		m.certInfo = nil
	}
}

func (m *Manager) start(name string, enabled bool, fn func() (string, error)) {
	st := &Status{Name: name, Enabled: enabled, Since: time.Now().UTC()}
	m.status[name] = st
	if !enabled {
		return
	}
	addr, err := fn()
	if err != nil {
		st.Error = err.Error()
		m.deps.Log.Error("protocol server failed to start", "protocol", name, "err", err)
		return
	}
	st.Running, st.Addr = true, addr
	m.deps.Log.Info("protocol server listening", "protocol", name, "addr", addr)
}

// Status returns the state of each listener.
func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Status{}
	for _, n := range []string{"ftp", "ftps", "sftp", "webdav"} {
		if s := m.status[n]; s != nil {
			out = append(out, *s)
		}
	}
	return out
}

// Certificate describes the FTPS certificate.
func (m *Manager) Certificate() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.certInfo
}

// WebDAV returns the active WebDAV handler (nil when disabled).
func (m *Manager) WebDAV() *WebDAV {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dav
}

// Stop shuts every server down.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ftp != nil {
		m.ftp.stop()
	}
	if m.ftps != nil {
		m.ftps.stop()
	}
	if m.ssh != nil {
		m.ssh.stop()
	}
	if m.dav != nil {
		m.dav.Close()
	}
}
