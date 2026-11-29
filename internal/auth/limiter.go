package auth

import (
	"strings"
	"sync"
	"time"
)

// Limiter blocks a client address (and a user name from that address)
// after repeated failures.
type Limiter struct {
	Max    int           // failures before blocking
	Window time.Duration // failures are counted over this period
	Block  time.Duration // how long a block lasts

	mu   sync.Mutex
	hits map[string]*bucket
}

type bucket struct {
	fails   []time.Time
	blocked time.Time
}

// NewLimiter returns a limiter with sensible defaults.
func NewLimiter() *Limiter {
	return &Limiter{Max: 8, Window: 10 * time.Minute, Block: 15 * time.Minute, hits: map[string]*bucket{}}
}

func keys(ip, user string) []string {
	return []string{"ip:" + ip, "u:" + ip + "|" + strings.ToLower(user)}
}

// Blocked reports whether ip/user may not try now.
func (l *Limiter) Blocked(ip, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for i, k := range keys(ip, user) {
		if b := l.hits[k]; b != nil && now.Before(b.blocked) {
			// The per-address block triggers at 3x the per-user limit.
			if i == 1 || len(b.fails) >= l.Max*3 {
				return true
			}
		}
	}
	return false
}

// Fail records a failure.
func (l *Limiter) Fail(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for i, k := range keys(ip, user) {
		b := l.hits[k]
		if b == nil {
			b = &bucket{}
			l.hits[k] = b
		}
		kept := b.fails[:0]
		for _, t := range b.fails {
			if now.Sub(t) < l.Window {
				kept = append(kept, t)
			}
		}
		b.fails = append(kept, now)
		limit := l.Max
		if i == 0 {
			limit = l.Max * 3
		}
		if len(b.fails) >= limit {
			b.blocked = now.Add(l.Block)
		}
	}
	if len(l.hits) > 10000 {
		l.gcLocked(now)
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
		if now.After(b.blocked) && (len(b.fails) == 0 || now.Sub(b.fails[len(b.fails)-1]) > l.Window) {
			delete(l.hits, k)
		}
	}
}
