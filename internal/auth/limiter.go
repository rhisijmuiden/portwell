package auth

import (
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Limiter blocks a client address (and a user name from that address)
// after repeated failures. The policy can be changed at run time.
type Limiter struct {
	mu        sync.Mutex
	enabled   bool
	max       int           // failures before blocking a user name from an address
	window    time.Duration // failures are counted over this period
	block     time.Duration // how long a block lasts
	protocols []string      // nil: all protocols
	exempt    []*net.IPNet
	hits      map[string]*bucket

	// OnBlock is called (outside the lock) when an address or an address
	// and user name become blocked.
	OnBlock func(protocol, ip, user string, until time.Time)
}

type bucket struct {
	ip, user string // user is empty for the address-wide bucket
	protocol string // protocol of the last failure
	fails    []time.Time
	blocked  time.Time
}

// LimiterPolicy configures a Limiter.
type LimiterPolicy struct {
	Enabled   bool
	Max       int
	Window    time.Duration
	Block     time.Duration
	Protocols []string // empty: none are protected when set explicitly
	Exempt    []*net.IPNet
}

// NewLimiter returns a limiter with sensible defaults.
func NewLimiter() *Limiter {
	return &Limiter{enabled: true, max: 8, window: 10 * time.Minute, block: 15 * time.Minute, hits: map[string]*bucket{}}
}

// Configure replaces the policy. Existing blocks are kept.
func (l *Limiter) Configure(p LimiterPolicy) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.enabled = p.Enabled
	if p.Max > 0 {
		l.max = p.Max
	}
	if p.Window > 0 {
		l.window = p.Window
	}
	if p.Block > 0 {
		l.block = p.Block
	}
	l.protocols = slices.Clone(p.Protocols)
	if l.protocols == nil {
		l.protocols = []string{}
	}
	l.exempt = p.Exempt
}

func family(p string) string {
	switch p {
	case "ftps", "ftps-implicit":
		return "ftp"
	case "scp":
		return "sftp"
	}
	return p
}

// appliesLocked reports whether failures from ip on protocol are counted.
func (l *Limiter) appliesLocked(protocol, ip string) bool {
	if !l.enabled {
		return false
	}
	if l.protocols != nil && !slices.Contains(l.protocols, family(protocol)) {
		return false
	}
	if parsed := net.ParseIP(ip); parsed != nil {
		for _, n := range l.exempt {
			if n.Contains(parsed) {
				return false
			}
		}
	}
	return true
}

func keys(ip, user string) []string {
	return []string{"ip:" + ip, "u:" + ip + "|" + strings.ToLower(user)}
}

// Blocked reports whether ip/user may not try now on protocol.
func (l *Limiter) Blocked(protocol, ip, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.appliesLocked(protocol, ip) {
		return false
	}
	now := time.Now()
	for _, k := range keys(ip, user) {
		if b := l.hits[k]; b != nil && now.Before(b.blocked) {
			return true
		}
	}
	return false
}

// Fail records a failure.
func (l *Limiter) Fail(protocol, ip, user string) {
	type blocked struct {
		ip, user string
		until    time.Time
	}
	var events []blocked
	l.mu.Lock()
	if !l.appliesLocked(protocol, ip) {
		l.mu.Unlock()
		return
	}
	now := time.Now()
	for i, k := range keys(ip, user) {
		b := l.hits[k]
		if b == nil {
			b = &bucket{ip: ip}
			if i == 1 {
				b.user = strings.ToLower(user)
			}
			l.hits[k] = b
		}
		b.protocol = family(protocol)
		kept := b.fails[:0]
		for _, t := range b.fails {
			if now.Sub(t) < l.window {
				kept = append(kept, t)
			}
		}
		b.fails = append(kept, now)
		limit := l.max
		if i == 0 {
			limit = l.max * 3 // the per-address block triggers at 3x the per-user limit
		}
		if len(b.fails) >= limit && !now.Before(b.blocked) {
			b.blocked = now.Add(l.block)
			events = append(events, blocked{ip: b.ip, user: b.user, until: b.blocked})
		}
	}
	if len(l.hits) > 10000 {
		l.gcLocked(now)
	}
	l.mu.Unlock()
	if l.OnBlock != nil {
		for _, e := range events {
			l.OnBlock(family(protocol), e.ip, e.user, e.until)
		}
	}
}

// Success clears the per-user counter.
func (l *Limiter) Success(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, keys(ip, user)[1])
}

func (l *Limiter) gcLocked(now time.Time) {
	for k, b := range l.hits {
		if now.After(b.blocked) && (len(b.fails) == 0 || now.Sub(b.fails[len(b.fails)-1]) > l.window) {
			delete(l.hits, k)
		}
	}
}

// Block is an active block.
type Block struct {
	IP       string    `json:"ip"`
	User     string    `json:"user,omitempty"` // empty: every user name from this address
	Protocol string    `json:"protocol"`       // protocol of the last failure
	Failures int       `json:"failures"`
	Until    time.Time `json:"until"`
}

// List returns the active blocks, newest first.
func (l *Limiter) List() []Block {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	out := []Block{}
	for _, b := range l.hits {
		if now.Before(b.blocked) {
			out = append(out, Block{IP: b.ip, User: b.user, Protocol: b.protocol, Failures: len(b.fails), Until: b.blocked.UTC()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until.After(out[j].Until) })
	return out
}

// Unblock lifts a block. With an empty user it lifts the address-wide block
// and every user-name block from that address.
func (l *Limiter) Unblock(ip, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	found := false
	if user != "" {
		k := keys(ip, user)[1]
		_, found = l.hits[k]
		delete(l.hits, k)
		return found
	}
	for k, b := range l.hits {
		if b.ip == ip {
			delete(l.hits, k)
			found = true
		}
	}
	return found
}

// UnblockAll lifts every block.
func (l *Limiter) UnblockAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits = map[string]*bucket{}
}
