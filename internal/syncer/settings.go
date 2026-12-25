package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// SettingsKey is where the settings are stored.
const SettingsKey = "sync.settings"

// Who may create sync jobs of their own.
const (
	AccessNobody   = "nobody"
	AccessEveryone = "everyone"
	AccessSelected = "selected"
)

// Settings decides what users may do with sync jobs. Administrators can
// always create jobs for the server.
type Settings struct {
	Access string   `json:"access"`
	Groups []string `json:"groups"`
	Users  []string `json:"users"`
	// Remotes lets users enter servers of their own.
	Remotes bool `json:"remotes"`
	// Networks are internal addresses those servers may have. Without
	// them, only addresses on the internet are allowed.
	Networks   []string `json:"networks"`
	MinMinutes int      `json:"minMinutes"` // shortest time between runs
	MaxJobs    int      `json:"maxJobs"`    // per user
}

// DefaultSettings are those of a new installation.
func DefaultSettings() Settings {
	return Settings{Access: AccessNobody, Groups: []string{}, Users: []string{}, Remotes: true, Networks: []string{}, MinMinutes: 15, MaxJobs: 10}
}

// Validate checks and tidies the settings.
func (s *Settings) Validate() error {
	if !contains([]string{AccessNobody, AccessEveryone, AccessSelected}, s.Access) {
		return fmt.Errorf("unknown access %q", s.Access)
	}
	if s.MinMinutes < 1 || s.MinMinutes > 1440 {
		return errors.New("the shortest time between runs is 1 to 1440 minutes")
	}
	if s.MaxJobs < 1 || s.MaxJobs > 1000 {
		return errors.New("allow 1 to 1000 jobs per user")
	}
	if s.Groups == nil {
		s.Groups = []string{}
	}
	if s.Users == nil {
		s.Users = []string{}
	}
	nets := []string{}
	for _, n := range s.Networks {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		p, err := parseNet(n)
		if err != nil {
			return fmt.Errorf("%q is not an address or network, use for example 192.168.10.20 or 192.168.10.0/24", n)
		}
		nets = append(nets, p.String())
	}
	s.Networks = nets
	return nil
}

func parseNet(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	return p.Masked(), err
}

// Settings returns the current settings.
func (s *Service) Settings(ctx context.Context) Settings {
	set := DefaultSettings()
	if v, err := s.o.Store.GetSetting(ctx, SettingsKey); err == nil {
		if err := json.Unmarshal([]byte(v), &set); err != nil {
			s.o.Log.Error("sync settings are invalid, using defaults", "err", err)
			return DefaultSettings()
		}
	}
	return set
}

// SaveSettings validates and stores the settings, and puts the jobs of
// users who lost their right on hold.
func (s *Service) SaveSettings(ctx context.Context, set *Settings) error {
	if err := set.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(set)
	if err := s.o.Store.SetSetting(ctx, SettingsKey, string(b)); err != nil {
		return err
	}
	s.CheckOwners(ctx)
	return nil
}

// Allowed reports whether a user may have sync jobs.
func (s *Service) Allowed(ctx context.Context, u *store.User) bool {
	if u == nil || u.Disabled {
		return false
	}
	return s.allowed(ctx, s.Settings(ctx), u)
}

func (s *Service) allowed(ctx context.Context, set Settings, u *store.User) bool {
	switch set.Access {
	case AccessEveryone:
		return true
	case AccessSelected:
		if contains(set.Users, u.ID) {
			return true
		}
		if len(set.Groups) == 0 {
			return false
		}
		groups, err := s.o.Store.UserGroups(ctx, u.ID)
		if err != nil {
			return false
		}
		for _, g := range groups {
			if contains(set.Groups, g.ID) {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- network

// Addresses that lead back into this network or machine, or can carry an
// address that does.
var internalNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/96", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/32", "2001:db8::/32", "2002::/16", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// errInternal is returned for a server on an internal address.
var errInternal = errors.New("this address is inside the network of this server. Ask your administrator to allow it for sync jobs")

// ownNets returns the networks this machine is in, and so its own
// addresses. On IPv6 those are often public addresses.
func ownNets() []netip.Prefix {
	list, _ := net.InterfaceAddrs()
	var out []netip.Prefix
	for _, a := range list {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if ip, ok := netip.AddrFromSlice(n.IP); ok {
			ones, _ := n.Mask.Size()
			ip = ip.Unmap()
			if p, err := ip.Prefix(min(ones, ip.BitLen())); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

func allowedAddr(a netip.Addr, allow []string, own []netip.Prefix) bool {
	a = a.Unmap().WithZone("")
	for _, s := range allow {
		if p, err := parseNet(s); err == nil && p.Contains(a) {
			return true
		}
	}
	for _, list := range [][]netip.Prefix{internalNets, own} {
		for _, p := range list {
			if p.Contains(a) {
				return false
			}
		}
	}
	return a.IsValid()
}

// dialControl refuses connections to internal addresses. It sees the
// address after the name was looked up, for every connection, so neither a
// DNS name nor a server that redirects a data connection gets around it.
func dialControl(allow []string) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		a, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		if !allowedAddr(a, allow, ownNets()) {
			return errInternal
		}
		return nil
	}
}
