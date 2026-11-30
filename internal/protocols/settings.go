// Package protocols runs the file protocol servers (FTP/FTPS, SFTP/SCP and
// WebDAV) on top of the user's virtual file system.
package protocols

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// SettingsKey is the settings row holding the protocol configuration.
const SettingsKey = "protocols"

// Settings configures the protocol servers. They are edited in the web UI
// and applied without a restart.
type Settings struct {
	// PublicHost is the name users connect to (shown in connection info).
	PublicHost string `json:"publicHost"`
	// AllowAccountPassword lets local accounts use their own password on
	// the file protocols; Entra ID users always use app passwords/keys.
	AllowAccountPassword bool `json:"allowAccountPassword"`

	FTP    FTPSettings    `json:"ftp"`
	SFTP   SFTPSettings   `json:"sftp"`
	WebDAV WebDAVSettings `json:"webdav"`
	TLS    TLSSettings    `json:"tls"`
}

// FTPSettings configures FTP and FTPS.
type FTPSettings struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen"`
	// TLS for the main port: "optional" (explicit FTPS via AUTH TLS),
	// "required" (plain FTP refused) or "off".
	TLS string `json:"tls"`
	// Implicit FTPS on a separate port (usually 990).
	ImplicitEnabled bool   `json:"implicitEnabled"`
	ImplicitListen  string `json:"implicitListen"`
	// Passive data ports; forward this range on the firewall / NAT.
	PassivePortStart int `json:"passivePortStart"`
	PassivePortEnd   int `json:"passivePortEnd"`
	// PassiveIP is the public IP announced for passive transfers (NAT).
	PassiveIP string `json:"passiveIp"`
	// ProxyProtocol accepts HAProxy PROXY headers (Zoraxy stream proxy).
	ProxyProtocol bool   `json:"proxyProtocol"`
	IdleTimeout   int    `json:"idleTimeout"` // seconds
	Banner        string `json:"banner"`
}

// SFTPSettings configures the SSH server for SFTP and SCP.
type SFTPSettings struct {
	Enabled       bool   `json:"enabled"`
	Listen        string `json:"listen"`
	SCP           bool   `json:"scp"`
	ProxyProtocol bool   `json:"proxyProtocol"`
	IdleTimeout   int    `json:"idleTimeout"` // seconds
}

// WebDAVSettings configures WebDAV (Windows Explorer drive mapping) on the
// web port.
type WebDAVSettings struct {
	Enabled bool   `json:"enabled"`
	Prefix  string `json:"prefix"`
}

// TLSSettings selects the certificate for FTPS. Without files Portwell
// generates a self-signed certificate in the data directory. The files are
// re-read when they change, so renewals apply automatically.
type TLSSettings struct {
	CertFile string `json:"certFile"`
	KeyFile  string `json:"keyFile"`
}

// Defaults returns the out-of-the-box settings. Docker images run without
// root, so they use unprivileged ports.
func Defaults(docker bool) Settings {
	s := Settings{
		AllowAccountPassword: true,
		FTP: FTPSettings{
			Enabled: true, Listen: ":21", TLS: "optional",
			ImplicitListen:   ":990",
			PassivePortStart: 50000, PassivePortEnd: 50100,
			IdleTimeout: 900, Banner: "Portwell FTP server",
		},
		SFTP:   SFTPSettings{Enabled: true, Listen: ":2222", SCP: true, IdleTimeout: 900},
		WebDAV: WebDAVSettings{Enabled: true, Prefix: "/dav"},
	}
	if docker {
		s.FTP.Listen, s.FTP.ImplicitListen = ":2121", ":9990"
	}
	return s
}

// Load reads the settings, filling gaps with defaults.
func Load(ctx context.Context, st *store.Store, docker bool) (Settings, error) {
	s := Defaults(docker)
	raw, err := st.GetSetting(ctx, SettingsKey)
	if errors.Is(err, store.ErrNotFound) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Defaults(docker), fmt.Errorf("protocol settings: %w", err)
	}
	return s, nil
}

// Save validates and stores the settings.
func Save(ctx context.Context, st *store.Store, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(s)
	return st.SetSetting(ctx, SettingsKey, string(b))
}

func validAddr(a string) error {
	_, port, err := net.SplitHostPort(a)
	if err != nil || port == "" {
		return fmt.Errorf("%q is not a valid listen address (use :21 or 0.0.0.0:21)", a)
	}
	return nil
}

// Validate checks the settings.
func (s *Settings) Validate() error {
	s.WebDAV.Prefix = "/" + strings.Trim(s.WebDAV.Prefix, "/")
	if s.WebDAV.Prefix == "/" || strings.HasPrefix(s.WebDAV.Prefix, "/api") || strings.HasPrefix(s.WebDAV.Prefix, "/assets") {
		return errors.New("webdav prefix must be a dedicated path such as /dav")
	}
	if s.FTP.Enabled {
		if err := validAddr(s.FTP.Listen); err != nil {
			return fmt.Errorf("ftp: %w", err)
		}
		switch s.FTP.TLS {
		case "optional", "required", "off":
		default:
			return errors.New("ftp: tls must be optional, required or off")
		}
		if s.FTP.PassivePortStart <= 0 || s.FTP.PassivePortEnd < s.FTP.PassivePortStart || s.FTP.PassivePortEnd > 65535 {
			return errors.New("ftp: invalid passive port range")
		}
		if ip := net.ParseIP(s.FTP.PassiveIP); s.FTP.PassiveIP != "" && (ip == nil || ip.To4() == nil) {
			return errors.New("ftp: passive IP must be an IPv4 address")
		}
	}
	if s.FTP.ImplicitEnabled {
		if err := validAddr(s.FTP.ImplicitListen); err != nil {
			return fmt.Errorf("ftps: %w", err)
		}
	}
	if s.SFTP.Enabled {
		if err := validAddr(s.SFTP.Listen); err != nil {
			return fmt.Errorf("sftp: %w", err)
		}
	}
	if (s.TLS.CertFile == "") != (s.TLS.KeyFile == "") {
		return errors.New("tls: set both certificate and key file, or neither")
	}
	return nil
}
