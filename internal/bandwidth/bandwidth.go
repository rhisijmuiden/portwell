// Package bandwidth throttles file transfers: a total limit per protocol
// and a limit per user that is shared by all of that user's sessions.
package bandwidth

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// refresh is how long a user's effective limit is cached.
const refresh = 30 * time.Second

// Source tells where a user's effective limit comes from.
const (
	SourceNone  = "none"
	SourceUser  = "user"
	SourceGroup = "group"
)

// Effective computes a user's limit: the limit set on the user wins;
// otherwise the most generous limit of the user's groups that have one
// (per direction). Groups without a limit do not count.
func Effective(ctx context.Context, st *store.Store, userID string) (store.Bandwidth, string, error) {
	own, err := st.UserBandwidth(ctx, userID)
	if err != nil {
		return store.Bandwidth{}, SourceNone, err
	}
	if !own.IsZero() {
		return own, SourceUser, nil
	}
	gs, err := st.UserGroupBandwidths(ctx, userID)
	if err != nil || len(gs) == 0 {
		return store.Bandwidth{}, SourceNone, err
	}
	var out store.Bandwidth
	for _, g := range gs {
		out.UpKBps = max(out.UpKBps, g.UpKBps)
		out.DownKBps = max(out.DownKBps, g.DownKBps)
	}
	// A group that limits only one direction leaves the other unlimited.
	for _, g := range gs {
		if g.UpKBps == 0 {
			out.UpKBps = 0
		}
		if g.DownKBps == 0 {
			out.DownKBps = 0
		}
	}
	if out.IsZero() {
		return out, SourceNone, nil
	}
	return out, SourceGroup, nil
}

// pair is an upload and a download bucket.
type pair struct {
	up, down *rate.Limiter
}

func newPair(b store.Bandwidth) *pair {
	p := &pair{up: rate.NewLimiter(rate.Inf, 0), down: rate.NewLimiter(rate.Inf, 0)}
	p.set(b)
	return p
}

func setLimit(l *rate.Limiter, kbps int) {
	if kbps <= 0 {
		l.SetLimit(rate.Inf)
		return
	}
	bps := kbps * 1024
	l.SetBurst(max(bps, 32*1024)) // at least one typical I/O buffer
	l.SetLimit(rate.Limit(bps))
}

func (p *pair) set(b store.Bandwidth) {
	setLimit(p.up, b.UpKBps)
	setLimit(p.down, b.DownKBps)
}

type userEntry struct {
	*pair
	loaded time.Time
}

// Manager holds the token buckets. A nil Manager does not throttle.
type Manager struct {
	st *store.Store

	mu        sync.Mutex
	protocols map[string]*pair
	users     map[string]*userEntry
}

// New returns a manager without limits.
func New(st *store.Store) *Manager {
	return &Manager{st: st, protocols: map[string]*pair{}, users: map[string]*userEntry{}}
}

// SetProtocolLimits replaces the per-protocol totals.
func (m *Manager) SetProtocolLimits(limits map[string]store.Bandwidth) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, p := range m.protocols {
		if _, ok := limits[name]; !ok {
			p.set(store.Bandwidth{})
		}
	}
	for name, b := range limits {
		if p := m.protocols[name]; p != nil {
			p.set(b)
		} else {
			m.protocols[name] = newPair(b)
		}
	}
}

// Invalidate reloads a user's limit on the next transfer ("" = everyone).
func (m *Manager) Invalidate(userID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, e := range m.users {
		if userID == "" || id == userID {
			e.loaded = time.Time{}
		}
	}
}

func (m *Manager) userPair(userID string) *pair {
	m.mu.Lock()
	e := m.users[userID]
	stale := e == nil || time.Since(e.loaded) > refresh
	if e == nil {
		e = &userEntry{pair: newPair(store.Bandwidth{})}
		m.users[userID] = e
	}
	if stale {
		e.loaded = time.Now() // other goroutines keep the old limit meanwhile
	}
	m.mu.Unlock()
	if stale && m.st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		b, _, err := Effective(ctx, m.st, userID)
		cancel()
		if err == nil {
			e.set(b)
		}
	}
	return e.pair
}

func (m *Manager) protocolPair(name string) *pair {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.protocols[name]
}

func wait(l *rate.Limiter, n int) {
	if n <= 0 || l.Limit() == rate.Inf {
		return
	}
	for n > 0 {
		chunk := min(n, l.Burst())
		if chunk <= 0 {
			return
		}
		if err := l.WaitN(context.Background(), chunk); err != nil {
			return
		}
		n -= chunk
	}
}

// Throttle returns a function that blocks until in (uploaded) and out
// (downloaded) bytes fit the user's and the protocol's limits.
func (m *Manager) Throttle(userID, protocol string) func(in, out int) {
	if m == nil {
		return nil
	}
	return func(in, out int) {
		ps := []*pair{m.userPair(userID)}
		if p := m.protocolPair(protocol); p != nil {
			ps = append(ps, p)
		}
		for _, p := range ps {
			wait(p.up, in)
			wait(p.down, out)
		}
	}
}
