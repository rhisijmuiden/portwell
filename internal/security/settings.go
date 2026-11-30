// Package security holds the login security settings: IP access rules per
// protocol, brute-force protection, the two-factor policy and bandwidth
// limits per protocol. They are edited in the web UI and applied without a
// restart.
package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// SettingsKey is the settings row holding the configuration.
const SettingsKey = "security"

// Protocols that rules, brute-force protection and limits apply to. FTPS
// counts as ftp and SCP as sftp.
const (
	ProtoWeb    = "web"
	ProtoFTP    = "ftp"
	ProtoSFTP   = "sftp"
	ProtoWebDAV = "webdav"
)

// AllProtocols lists the protocols in display order.
var AllProtocols = []string{ProtoWeb, ProtoFTP, ProtoSFTP, ProtoWebDAV}

// Normalize maps a session protocol name to its family (ftps -> ftp,
// scp -> sftp).
func Normalize(p string) string {
	switch p {
	case "ftps", "ftps-implicit":
		return ProtoFTP
	case "scp":
		return ProtoSFTP
	}
	return p
}

// Two-factor policies.
const (
	MFAOptional = "optional" // users may turn it on
	MFAAdmins   = "admins"   // required for local administrator accounts
	MFAAll      = "all"      // required for every local account
)

// Settings is the stored configuration.
type Settings struct {
	// Rules allow or deny addresses. Deny always wins.
	Rules []Rule `json:"rules"`
	// AllowlistOnly lists protocols that accept only addresses matched by
	// an allow rule.
	AllowlistOnly []string `json:"allowlistOnly"`

	BruteForce BruteForce `json:"bruteForce"`
	TwoFactor  TwoFactor  `json:"twoFactor"`
	// Bandwidth caps the total transfer rate per protocol (KiB/s).
	Bandwidth map[string]store.Bandwidth `json:"bandwidth"`
}

// Rule allows or denies an address or network.
type Rule struct {
	CIDR      string   `json:"cidr"`
	Action    string   `json:"action"`    // allow | deny
	Protocols []string `json:"protocols"` // empty: all protocols
	Note      string   `json:"note"`
}

// BruteForce configures automatic blocking after failed sign-ins.
type BruteForce struct {
	Enabled bool `json:"enabled"`
	// MaxAttempts failures for one user name from one address within
	// WindowMinutes block that combination; an address is blocked for
	// every user name after three times as many failures.
	MaxAttempts   int `json:"maxAttempts"`
	WindowMinutes int `json:"windowMinutes"`
	BlockMinutes  int `json:"blockMinutes"`
	// Protocols that count failures and enforce blocks.
	Protocols []string `json:"protocols"`
	// Exempt addresses are never blocked (office network, monitoring).
	Exempt []string `json:"exempt"`
}

// TwoFactor configures TOTP for local accounts.
type TwoFactor struct {
	Policy string `json:"policy"`
}

// Defaults returns the out-of-the-box settings.
func Defaults() Settings {
	return Settings{
		Rules:         []Rule{},
		AllowlistOnly: []string{},
		BruteForce: BruteForce{
			Enabled: true, MaxAttempts: 8, WindowMinutes: 10, BlockMinutes: 15,
			Protocols: slices.Clone(AllProtocols), Exempt: []string{},
		},
		TwoFactor: TwoFactor{Policy: MFAOptional},
		Bandwidth: map[string]store.Bandwidth{},
	}
}

// Load reads the settings, filling gaps with defaults.
func Load(ctx context.Context, st *store.Store) (Settings, error) {
	s := Defaults()
	raw, err := st.GetSetting(ctx, SettingsKey)
	if errors.Is(err, store.ErrNotFound) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Defaults(), fmt.Errorf("security settings: %w", err)
	}
	s.fill()
	return s, nil
}

// Save validates and stores the settings.
func Save(ctx context.Context, st *store.Store, s *Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(s)
	return st.SetSetting(ctx, SettingsKey, string(b))
}

func (s *Settings) fill() {
	if s.Rules == nil {
		s.Rules = []Rule{}
	}
	if s.AllowlistOnly == nil {
		s.AllowlistOnly = []string{}
	}
	if s.BruteForce.Protocols == nil {
		s.BruteForce.Protocols = []string{}
	}
	if s.BruteForce.Exempt == nil {
		s.BruteForce.Exempt = []string{}
	}
	if s.Bandwidth == nil {
		s.Bandwidth = map[string]store.Bandwidth{}
	}
	if s.TwoFactor.Policy == "" {
		s.TwoFactor.Policy = MFAOptional
	}
}

func validProtocols(list []string) ([]string, error) {
	out := []string{}
	for _, p := range list {
		p = strings.ToLower(strings.TrimSpace(p))
		if !slices.Contains(AllProtocols, p) {
			return nil, fmt.Errorf("unknown protocol %q", p)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// ParseNet accepts an address (10.0.0.5, 2001:db8::1) or a network in CIDR
// notation (10.0.0.0/24).
func ParseNet(v string) (*net.IPNet, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, errors.New("empty address")
	}
	if !strings.Contains(v, "/") {
		ip := net.ParseIP(v)
		if ip == nil {
			return nil, fmt.Errorf("%q is not an IP address or network", v)
		}
		bits := 128
		if ip4 := ip.To4(); ip4 != nil {
			ip, bits = ip4, 32
		}
		return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}, nil
	}
	_, n, err := net.ParseCIDR(v)
	if err != nil {
		return nil, fmt.Errorf("%q is not an IP address or network", v)
	}
	return n, nil
}

// Validate checks and normalises the settings.
func (s *Settings) Validate() error {
	s.fill()
	for i := range s.Rules {
		r := &s.Rules[i]
		r.CIDR = strings.TrimSpace(r.CIDR)
		r.Note = strings.TrimSpace(r.Note)
		if len(r.Note) > 200 {
			r.Note = r.Note[:200]
		}
		if _, err := ParseNet(r.CIDR); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
		if r.Action != "allow" && r.Action != "deny" {
			return fmt.Errorf("rule %d: action must be allow or deny", i+1)
		}
		ps, err := validProtocols(r.Protocols)
		if err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
		r.Protocols = ps
	}
	var err error
	if s.AllowlistOnly, err = validProtocols(s.AllowlistOnly); err != nil {
		return err
	}
	for _, p := range s.AllowlistOnly {
		has := false
		for _, r := range s.Rules {
			if r.Action == "allow" && (len(r.Protocols) == 0 || slices.Contains(r.Protocols, p)) {
				has = true
			}
		}
		if !has {
			return fmt.Errorf("%s accepts only allowed addresses, but no allow rule applies to it", p)
		}
	}
	b := &s.BruteForce
	if b.Enabled {
		if b.MaxAttempts < 2 || b.MaxAttempts > 1000 {
			return errors.New("brute-force protection: attempts must be between 2 and 1000")
		}
		if b.WindowMinutes < 1 || b.WindowMinutes > 1440 {
			return errors.New("brute-force protection: window must be between 1 and 1440 minutes")
		}
		if b.BlockMinutes < 1 || b.BlockMinutes > 525600 {
			return errors.New("brute-force protection: block time must be between 1 minute and 1 year")
		}
	}
	if b.Protocols, err = validProtocols(b.Protocols); err != nil {
		return err
	}
	ex := []string{}
	for _, e := range b.Exempt {
		if strings.TrimSpace(e) == "" {
			continue
		}
		if _, err := ParseNet(e); err != nil {
			return fmt.Errorf("brute-force exemption: %w", err)
		}
		ex = append(ex, strings.TrimSpace(e))
	}
	b.Exempt = ex
	switch s.TwoFactor.Policy {
	case MFAOptional, MFAAdmins, MFAAll:
	default:
		return errors.New("two-factor policy must be optional, admins or all")
	}
	for p, bw := range s.Bandwidth {
		if !slices.Contains(AllProtocols, p) {
			return fmt.Errorf("bandwidth: unknown protocol %q", p)
		}
		if bw.UpKBps < 0 || bw.DownKBps < 0 {
			return errors.New("bandwidth limits cannot be negative")
		}
		if bw.IsZero() {
			delete(s.Bandwidth, p)
		}
	}
	return nil
}

// LimiterPolicy converts the brute-force settings for auth.Limiter.
func (s Settings) LimiterPolicy() auth.LimiterPolicy {
	b := s.BruteForce
	p := auth.LimiterPolicy{
		Enabled: b.Enabled, Max: b.MaxAttempts,
		Window:    time.Duration(b.WindowMinutes) * time.Minute,
		Block:     time.Duration(b.BlockMinutes) * time.Minute,
		Protocols: slices.Clone(b.Protocols),
	}
	for _, e := range b.Exempt {
		if n, err := ParseNet(e); err == nil {
			p.Exempt = append(p.Exempt, n)
		}
	}
	return p
}

// MFARequired reports whether the policy requires two-factor sign-in for a
// local account (admin: whether the account has administrator rights).
func (s Settings) MFARequired(admin bool) bool {
	switch s.TwoFactor.Policy {
	case MFAAll:
		return true
	case MFAAdmins:
		return admin
	}
	return false
}
