package security

import (
	"net"
	"slices"
	"sync/atomic"
)

type compiledRule struct {
	net       *net.IPNet
	allow     bool
	protocols []string
}

type compiled struct {
	set   Settings
	rules []compiledRule
}

// Guard answers "may this address use this protocol" from the current
// settings. It is safe for concurrent use; a nil Guard allows everything.
type Guard struct {
	cur atomic.Pointer[compiled]
}

// NewGuard returns a guard with the given settings.
func NewGuard(s Settings) *Guard {
	g := &Guard{}
	g.Apply(s)
	return g
}

// Apply replaces the active settings.
func (g *Guard) Apply(s Settings) {
	s.fill()
	c := &compiled{set: s}
	for _, r := range s.Rules {
		n, err := ParseNet(r.CIDR)
		if err != nil {
			continue
		}
		c.rules = append(c.rules, compiledRule{net: n, allow: r.Action == "allow", protocols: r.Protocols})
	}
	g.cur.Store(c)
}

// Settings returns the active settings.
func (g *Guard) Settings() Settings {
	if g == nil {
		return Defaults()
	}
	if c := g.cur.Load(); c != nil {
		return c.set
	}
	return Defaults()
}

// Allowed reports whether ip may connect to protocol.
func (g *Guard) Allowed(protocol, ip string) bool {
	if g == nil {
		return true
	}
	c := g.cur.Load()
	if c == nil {
		return true
	}
	return c.allowed(Normalize(protocol), ip)
}

// Check evaluates prospective settings (used to stop an administrator from
// locking themselves out).
func Check(s Settings, protocol, ip string) bool {
	g := NewGuard(s)
	return g.Allowed(protocol, ip)
}

func (c *compiled) allowed(protocol, ip string) bool {
	parsed := net.ParseIP(ip)
	restricted := slices.Contains(c.set.AllowlistOnly, protocol)
	if parsed == nil {
		return !restricted && len(c.rules) == 0
	}
	matched := false
	for _, r := range c.rules {
		if len(r.protocols) > 0 && !slices.Contains(r.protocols, protocol) {
			continue
		}
		if !r.net.Contains(parsed) {
			continue
		}
		if !r.allow {
			return false
		}
		matched = true
	}
	return !restricted || matched
}
